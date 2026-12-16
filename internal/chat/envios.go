package chat

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/diag"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/database"
)

const (
	plazoEnvio     = 90 * time.Second
	primeraEspera  = 5 * time.Second
	maximaEspera   = time.Minute
	intentoAtasado = 5 * time.Second
)

// Estados de un mensaje propio.
const (
	EstadoEnviado   = "enviado"
	EstadoEnviando  = "enviando"
	EstadoPendiente = "pendiente" // sin conexión: saldrá solo
	EstadoError     = "error"     // rechazado: hay que decidir
)

// Envio avisa de que ha cambiado el estado de un mensaje.
type Envio struct {
	Txn    string    `json:"txn"`
	Sala   id.RoomID `json:"sala"`
	Estado string    `json:"estado"`
}

// cola envía los mensajes de uno en uno, en el orden en que se escribieron. Los que no
// salen por falta de conexión siguen en la base de datos y se vuelven a intentar, también
// después de cerrar la app.
type cola struct {
	aviso chan struct{}
	fin   chan struct{}

	mu          sync.Mutex
	nuevos      map[string]bool // aún no ha fallado ningún intento
	descartados map[string]bool
	actual      string // el que se está enviando
	desde       time.Time
	cancelar    context.CancelFunc
	hecho       chan struct{}
}

func nuevaCola() *cola {
	return &cola{aviso: make(chan struct{}, 1), fin: make(chan struct{}), nuevos: map[string]bool{}, descartados: map[string]bool{}}
}

// despertar hace que la cola mire si hay algo que enviar.
func (q *cola) despertar() {
	select {
	case q.aviso <- struct{}{}:
	default:
	}
}

// reconectar se llama al volver la conexión. Un intento que empezó antes puede seguir
// esperando una respuesta que no llegará: se corta para empezar de nuevo.
func (q *cola) reconectar() {
	q.mu.Lock()
	if q.actual != "" && time.Since(q.desde) > intentoAtasado {
		q.cancelar()
	}
	q.mu.Unlock()
	q.despertar()
}

func (q *cola) marcarNuevo(txn string, si bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if si {
		q.nuevos[txn] = true
	} else {
		delete(q.nuevos, txn)
	}
}

func (q *cola) esNuevo(txn string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.nuevos[txn]
}

// descartar impide que el mensaje se vuelva a intentar y, si se está enviando, corta el
// intento y espera a que acabe.
func (q *cola) descartar(txn string) {
	q.mu.Lock()
	q.descartados[txn] = true
	var hecho chan struct{}
	if q.actual == txn {
		q.cancelar()
		hecho = q.hecho
	}
	q.mu.Unlock()
	if hecho != nil {
		<-hecho
	}
}

// repartir atiende la cola hasta que se cancela ctx.
func (c *Client) repartir(ctx context.Context, h *hicli.HiClient, q *cola) {
	defer close(q.fin)
	var espera time.Duration
	reloj := time.NewTimer(0)
	<-reloj.C
	for {
		select {
		case <-ctx.Done():
			return
		case <-q.aviso:
		case <-reloj.C:
		}
		reloj.Stop()
		// Sin conexión no se intenta: avisa la sincronización cuando vuelve.
		for c.conectado() && ctx.Err() == nil {
			e, err := h.DB.Event.GetPending(ctx, hicli.SendErrorPending)
			if err != nil {
				if ctx.Err() == nil {
					c.log.Add("leer mensajes pendientes: " + err.Error())
					reloj.Reset(maximaEspera)
				}
				break
			} else if e == nil {
				espera = 0
				break
			}
			if !c.intentar(ctx, h, q, e) {
				espera = min(max(espera*2, primeraEspera), maximaEspera)
				reloj.Reset(espera)
				break
			}
			espera = 0
		}
	}
}

// intentar envía un mensaje. Devuelve false si hay que volver a intentarlo más tarde.
func (c *Client) intentar(ctx context.Context, h *hicli.HiClient, q *cola, e *database.Event) bool {
	txn := e.TransactionID
	intento, cancelar := context.WithTimeout(ctx, plazoEnvio)
	defer cancelar()
	hecho := make(chan struct{})
	q.mu.Lock()
	if q.descartados[txn] { // se está borrando
		q.mu.Unlock()
		return false
	}
	q.actual, q.desde, q.cancelar, q.hecho = txn, time.Now(), cancelar, hecho
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		q.actual = ""
		q.mu.Unlock()
		close(hecho)
	}()
	// Un solo intento por petición: de repetir se encarga la cola.
	err := h.SendPending(mautrix.WithMaxRetries(h.Log.WithContext(intento), 0), e)
	q.marcarNuevo(txn, false)
	envio := Envio{Txn: txn, Sala: e.RoomID, Estado: EstadoEnviado}
	if err != nil {
		c.log.Add("envío: " + err.Error())
		envio.Estado = EstadoPendiente
		if !temporal(err) {
			envio.Estado = EstadoError
			if err = h.DB.Event.UpdateSendError(ctx, e.RowID, "rejected: "+diag.Clean(err.Error())); err != nil {
				c.log.Add("anotar envío rechazado: " + err.Error())
				envio.Estado = EstadoPendiente
			}
		}
	}
	if ctx.Err() == nil {
		c.avisar("envio", envio)
	}
	return envio.Estado != EstadoPendiente
}

// temporal indica si un envío ha fallado por la conexión o porque el servidor no está
// disponible. Lo demás lo ha rechazado el servidor o es un fallo propio, y repetirlo
// sin más no lo arregla.
func temporal(err error) bool {
	var h mautrix.HTTPError
	if errors.As(err, &h) {
		if h.Response == nil {
			return true
		}
		n := h.Response.StatusCode
		// Menos de 400 es una respuesta que no es de Matrix o que ha llegado cortada.
		return n < 400 || n >= 500 || n == http.StatusTooManyRequests || n == http.StatusRequestTimeout || sesionRevocada(err)
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (c *Client) conectado() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conexion == "conectada"
}

// estadoEnvio devuelve la situación de un mensaje propio.
func (c *Client) estadoEnvio(e *database.Event) string {
	if !strings.HasPrefix(e.ID.String(), "~") {
		return EstadoEnviado
	} else if e.SendError != hicli.SendErrorPending {
		return EstadoError
	}
	c.mu.Lock()
	q, sinRed := c.cola, c.conexion == "error"
	c.mu.Unlock()
	if q != nil && !sinRed && q.esNuevo(e.TransactionID) {
		return EstadoEnviando
	}
	return EstadoPendiente
}

// Reintentar vuelve a poner en la cola un mensaje rechazado.
func (c *Client) Reintentar(ctx context.Context, txn string) error {
	h, err := c.backend()
	if err != nil {
		return err
	}
	e, err := h.DB.Event.GetByTransactionID(ctx, txn)
	if err != nil || e == nil {
		return errors.New("no se encuentra el mensaje")
	} else if c.estadoEnvio(e) != EstadoError {
		return nil
	}
	r, err := h.DB.Room.Get(ctx, e.RoomID)
	if err == nil && r != nil && r.EncryptionEvent != nil && e.Decrypted == nil {
		return traducir(hicli.ErrRoomNowEncrypted)
	}
	q := c.laCola()
	q.marcarNuevo(txn, true)
	if err = h.DB.Event.UpdateSendError(ctx, e.RowID, hicli.SendErrorPending); err != nil {
		q.marcarNuevo(txn, false)
		return errors.New("no se ha podido reintentar")
	}
	q.despertar()
	return nil
}

// Descartar borra un mensaje que no ha llegado al servidor.
func (c *Client) Descartar(ctx context.Context, txn string) error {
	h, err := c.backend()
	if err != nil {
		return err
	}
	q := c.laCola()
	q.descartar(txn)
	defer q.despertar()
	if err = h.DB.Event.DeleteUnsent(ctx, txn); err != nil {
		q.mu.Lock()
		delete(q.descartados, txn)
		q.mu.Unlock()
		return errors.New("no se pudo descartar el mensaje")
	}
	if e, err := h.DB.Event.GetByTransactionID(ctx, txn); err == nil && e != nil {
		return errors.New("el mensaje ya se ha enviado")
	}
	return nil
}

func (c *Client) laCola() *cola {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cola == nil {
		return nuevaCola() // sesión a medio cerrar: nadie la atiende
	}
	return c.cola
}
