// Package chat une el backend de Matrix con la interfaz: sesión, salas y mensajes.
package chat

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/ssss"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/diag"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/database"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/jsoncmd"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/secret"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/store"
)

const fichero = "charla.db"

// Fases de la sesión.
const (
	FaseInicio    = "inicio"    // sin sesión
	FaseVerificar = "verificar" // con sesión, falta la clave de recuperación
	FaseLista     = "lista"     // en marcha
	FaseBloqueada = "bloqueada" // hay datos locales que no se pueden abrir
)

// Estado es lo que la interfaz necesita para saber qué pantalla mostrar.
type Estado struct {
	Fase     string `json:"fase"`
	Usuario  string `json:"usuario"`
	Conexion string `json:"conexion"` // "", "conectada", "esperando" o "error"
	// SinClaves: la cuenta no tiene clave de recuperación con la que verificar.
	SinClaves bool   `json:"sinClaves"`
	Aviso     string `json:"aviso"`
}

// Cambio avisa a la interfaz de que una sala tiene novedades.
type Cambio struct {
	Salas []id.RoomID `json:"salas"`
	// Tocados son mensajes anteriores que han cambiado: editados, borrados, con una reacción
	// distinta o recién descifrados.
	Tocados map[id.RoomID][]id.EventID `json:"tocados"`
}

// Client es la sesión. Todos sus métodos se pueden llamar a la vez.
type Client struct {
	dir    string
	claves secret.Store
	avisar func(nombre string, datos any)
	log    *diag.Log

	// sesion evita que se crucen iniciar, cerrar y borrar.
	sesion sync.Mutex

	mu       sync.Mutex
	h        *hicli.HiClient
	db       *dbutil.Database
	fase     string
	conexion string
	aviso    string
	parar    context.CancelFunc

	verificada   time.Time
	primeraCarga time.Duration

	cola      *cola
	viendo    id.RoomID // sala que se tiene delante
	pararCola context.CancelFunc
	avatares  avatares
	// imagenes hace que se preparen de una en una: cada foto ocupa decenas de MB al abrirla.
	imagenes    chan struct{}
	descargas   chan struct{}
	soltarLuego *time.Timer

	bandeja      bandeja
	reaccionando sync.Mutex
	historial    historial
	limite       int64 // lo que admite el servidor por archivo; 0 si no se sabe
}

// New crea el cliente. avisar recibe "estado" (Estado) y "cambio" (Cambio).
func New(dir string, claves secret.Store, log *diag.Log, avisar func(string, any)) *Client {
	return &Client{dir: dir, claves: claves, log: log, avisar: avisar, fase: FaseInicio, descargas: make(chan struct{}, 4), imagenes: make(chan struct{}, 1)}
}

func (c *Client) ruta() string { return filepath.Join(c.dir, fichero) }

// Estado devuelve la situación actual.
func (c *Client) Estado() Estado {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := Estado{Fase: c.fase, Conexion: c.conexion, Aviso: c.aviso}
	if c.h != nil && c.h.Account != nil {
		e.Usuario = c.h.Account.UserID.String()
		e.SinClaves = c.fase == FaseVerificar && c.h.VerificationState.StateChecked && !c.h.VerificationState.HasSSSS
	}
	return e
}

func (c *Client) cambiarFase(fase, aviso string) {
	c.mu.Lock()
	c.fase, c.aviso = fase, aviso
	c.mu.Unlock()
	c.avisar("estado", c.Estado())
}

func (c *Client) backend() (*hicli.HiClient, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.h == nil || c.h.Account == nil {
		return nil, errors.New("no hay ninguna sesión abierta")
	}
	return c.h, nil
}

// Start abre la sesión guardada, si la hay.
func (c *Client) Start(ctx context.Context) {
	c.sesion.Lock()
	defer c.sesion.Unlock()
	c.vaciarAbiertos()
	if _, err := os.Stat(c.ruta()); errors.Is(err, os.ErrNotExist) {
		c.cambiarFase(FaseInicio, "")
		return
	}
	claves, err := c.claves.Load()
	if err != nil {
		c.log.Add("llavero: " + err.Error())
		c.cambiarFase(FaseBloqueada, err.Error())
		return
	}
	if err = c.abrir(ctx, claves); err != nil {
		c.log.Add("abrir datos: " + err.Error())
		c.cambiarFase(FaseBloqueada, "No se pueden abrir los datos guardados: "+err.Error())
		return
	}
	if c.h.Account == nil {
		// Un inicio de sesión que no llegó a terminar.
		c.borrar()
		c.cambiarFase(FaseInicio, "")
		return
	}
	// Solo se sincroniza después de verificar: si ya hay datos, estaba verificada.
	if c.h.Account.NextBatch != "" {
		c.cambiarFase(FaseLista, "")
	} else {
		c.cambiarFase(FaseVerificar, "")
	}
	run, parar := context.WithCancel(context.WithoutCancel(ctx))
	c.mu.Lock()
	c.parar = parar
	h := c.h
	c.mu.Unlock()
	go c.arrancar(run, h)
}

// arrancar conecta con el servidor y reintenta si no hay red.
func (c *Client) arrancar(ctx context.Context, h *hicli.HiClient) {
	espera := 2 * time.Second
	for {
		err := h.Start(h.Log.WithContext(ctx))
		if err == nil {
			if h.VerificationState.IsVerified {
				c.cambiarFase(FaseLista, "")
			} else {
				c.cambiarFase(FaseVerificar, "")
			}
			return
		}
		if ctx.Err() != nil {
			return
		}
		if sesionRevocada(err) {
			go c.revocada(h)
			return
		}
		c.log.Add("arranque: " + err.Error())
		c.ponerConexion("error")
		select {
		case <-ctx.Done():
			return
		case <-time.After(espera):
		}
		espera = min(espera*2, time.Minute)
	}
}

func sesionRevocada(err error) bool {
	return errors.Is(err, mautrix.MUnknownToken) || errors.Is(err, mautrix.ErrOAuthInvalidGrant)
}

// abrir deja c.h y c.db listos. Se llama con c.sesion tomado.
func (c *Client) abrir(ctx context.Context, claves secret.Keys) error {
	db, err := store.Open(c.ruta(), claves.Database)
	if err != nil {
		return err
	}
	// Los registros del backend se descartan salvo el texto fijo de avisos y errores.
	log := zerolog.New(io.Discard).Level(zerolog.WarnLevel).Hook(c.log)
	h := hicli.New(db, nil, log, claves.Pickle, c.recibir)
	h.InitialDeviceDisplayName = "Charla Desktop"
	h.LogoutFunc = func(context.Context) error {
		c.revocada(h)
		return nil
	}
	ctx = log.WithContext(ctx)
	usuario, err := h.DB.Account.GetFirstUserID(ctx)
	if err == nil {
		err = h.Load(ctx, usuario)
	}
	if err == nil {
		err = prepararAvatares(ctx, db)
	}
	if err == nil {
		err = prepararImagenes(ctx, db)
	}
	if err != nil {
		_ = db.Close()
		return err
	}
	c.avatares.olvidar()
	c.limpiarPendientes(ctx, h)
	c.mu.Lock()
	c.h, c.db, c.conexion = h, db, ""
	reparto, pararCola := context.WithCancel(context.WithoutCancel(ctx))
	c.cola, c.pararCola = nuevaCola(), pararCola
	c.cola.fin.Add(2)
	go c.repartir(reparto, h, c.cola, &c.cola.envio)
	go c.repartir(reparto, h, c.cola, &c.cola.subida)
	c.mu.Unlock()
	return nil
}

// cerrar para la sincronización y cierra la base de datos.
func (c *Client) cerrar() {
	c.mu.Lock()
	h, db, parar, q, pararCola := c.h, c.db, c.parar, c.cola, c.pararCola
	c.h, c.db, c.parar, c.conexion, c.cola, c.limite = nil, nil, nil, "", nil, 0
	c.mu.Unlock()
	if q != nil {
		pararCola()
		q.fin.Wait()
	}
	c.historial.pararTodo()
	c.VaciarBandeja()
	if parar != nil {
		parar()
	}
	if h != nil {
		h.Stop()
	}
	if db != nil {
		_ = db.Close()
	}
	c.vaciarAbiertos()
}

// borrar elimina los datos locales y sus claves.
func (c *Client) borrar() {
	c.cerrar()
	if err := os.RemoveAll(filepath.Join(c.dir, carpetaPendientes)); err != nil {
		c.log.Add("no se pudo borrar un fichero de datos")
	}
	for _, sufijo := range []string{"", "-wal", "-shm", "-journal"} {
		if err := os.Remove(c.ruta() + sufijo); err != nil && !errors.Is(err, os.ErrNotExist) {
			c.log.Add("no se pudo borrar un fichero de datos")
		}
	}
	if err := c.claves.Delete(); err != nil {
		c.log.Add(err.Error())
	}
}

// Login inicia sesión con contraseña. La contraseña no se guarda.
func (c *Client) Login(ctx context.Context, servidor, usuario, clave string) error {
	c.sesion.Lock()
	defer c.sesion.Unlock()
	if f := c.Estado().Fase; f != FaseInicio {
		return errors.New("ya hay una sesión abierta")
	}
	base, err := descubrir(ctx, servidor)
	if err != nil {
		return err
	}
	c.borrar()
	claves, err := c.claves.Create()
	if err != nil {
		c.log.Add(err.Error())
		return err
	}
	if err = c.abrir(ctx, claves); err != nil {
		c.borrar()
		return err
	}
	h := c.h
	if err = h.LoginPassword(h.Log.WithContext(ctx), base, usuario, clave); err != nil {
		c.log.Add("inicio de sesión: " + err.Error())
		c.borrar()
		return traducir(err)
	}
	h.Initialized.Set()
	if h.VerificationState.IsVerified {
		c.cambiarFase(FaseLista, "")
		go h.Sync()
	} else {
		c.cambiarFase(FaseVerificar, "")
	}
	return nil
}

// Verificar usa la clave o la frase de recuperación para verificar esta sesión.
func (c *Client) Verificar(ctx context.Context, clave string) error {
	c.sesion.Lock()
	defer c.sesion.Unlock()
	h, err := c.backend()
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.verificada, c.primeraCarga = time.Now(), 0
	c.mu.Unlock()
	if err = h.Verify(h.Log.WithContext(ctx), clave); err != nil {
		c.log.Add("verificación: " + err.Error())
		return traducir(err)
	}
	c.cambiarFase(FaseLista, "")
	return nil
}

// Logout cierra la sesión en el servidor y borra los datos locales. Si el servidor
// no responde no borra nada, para no dejar la sesión abierta sin saberlo.
func (c *Client) Logout(ctx context.Context) error {
	c.sesion.Lock()
	defer c.sesion.Unlock()
	h, err := c.backend()
	if err != nil {
		return err
	}
	if _, err = h.Client.Logout(h.Log.WithContext(ctx)); err != nil && !sesionRevocada(err) {
		return traducir(err)
	}
	c.borrar()
	c.cambiarFase(FaseInicio, "")
	return nil
}

// BorrarDatos elimina los datos locales sin avisar al servidor.
func (c *Client) BorrarDatos() {
	c.sesion.Lock()
	defer c.sesion.Unlock()
	c.borrar()
	c.cambiarFase(FaseInicio, "La sesión sigue abierta en el servidor: ciérrala desde otro dispositivo.")
}

// revocada borra los datos cuando el servidor rechaza la sesión h. Si entre tanto se
// ha cerrado o se ha abierto otra, no hace nada.
func (c *Client) revocada(h *hicli.HiClient) {
	c.sesion.Lock()
	defer c.sesion.Unlock()
	if actual, err := c.backend(); err != nil || actual != h {
		return
	}
	c.borrar()
	c.cambiarFase(FaseInicio, "La sesión se cerró desde otro dispositivo. Se han borrado los datos locales.")
}

// Stop cierra todo al salir de la app.
func (c *Client) Stop() {
	c.sesion.Lock()
	defer c.sesion.Unlock()
	c.cerrar()
}

func (c *Client) ponerConexion(s string) {
	c.mu.Lock()
	igual := c.conexion == s
	c.conexion = s
	c.mu.Unlock()
	if !igual {
		c.avisar("estado", c.Estado())
		if s == "conectada" {
			c.laCola().reconectar()
		}
	}
}

// recibir atiende los sucesos del backend.
func (c *Client) recibir(evt any) {
	switch evt := evt.(type) {
	case *jsoncmd.SyncStatus:
		switch evt.Type {
		case jsoncmd.SyncStatusOK:
			c.ponerConexion("conectada")
		case jsoncmd.SyncStatusWaiting:
			c.ponerConexion("esperando")
		default:
			c.log.Add("sincronización: " + evt.Error)
			c.ponerConexion("error")
		}
	case *jsoncmd.SyncComplete:
		c.mu.Lock()
		if c.primeraCarga == 0 && !c.verificada.IsZero() {
			c.primeraCarga = time.Since(c.verificada)
		}
		c.mu.Unlock()
		cambio := Cambio{Salas: make([]id.RoomID, 0, len(evt.Rooms)), Tocados: map[id.RoomID][]id.EventID{}}
		for sala, r := range evt.Rooms {
			cambio.Salas = append(cambio.Salas, sala)
			nuevos := make(map[database.EventRowID]bool, len(r.Timeline))
			for _, t := range r.Timeline {
				nuevos[t.Event] = true
			}
			for _, e := range r.Events {
				if e.StateKey == nil && !nuevos[e.RowID] {
					cambio.Tocados[sala] = append(cambio.Tocados[sala], e.ID)
				}
			}
		}
		if len(cambio.Salas)+len(evt.LeftRooms) > 0 {
			c.avisar("cambio", cambio)
		}
		if h, err := c.backend(); err == nil {
			go c.avisarDe(h, evt.Rooms)
		}
	case *jsoncmd.EventsDecrypted:
		var ids []id.EventID
		for _, e := range evt.Events {
			ids = append(ids, e.ID)
			if e.RelationType == event.RelReplace {
				ids = append(ids, e.RelatesTo)
			}
		}
		c.avisar("cambio", Cambio{Salas: []id.RoomID{evt.RoomID}, Tocados: map[id.RoomID][]id.EventID{evt.RoomID: ids}})
	}
}

// traducir pasa a un texto comprensible los errores habituales.
func traducir(err error) error {
	var red net.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ssss.ErrInvalidRecoveryKey), errors.Is(err, ssss.ErrIncorrectSSSSKey):
		return errors.New("la clave de recuperación no es correcta")
	case errors.Is(err, ssss.ErrNoDefaultKeyAccountDataEvent):
		return errors.New("la cuenta no tiene clave de recuperación")
	case errors.Is(err, mautrix.MForbidden):
		return errors.New("usuario o contraseña incorrectos, o sin permiso")
	case errors.Is(err, mautrix.MLimitExceeded):
		return errors.New("demasiados intentos: espera un momento")
	case sesionRevocada(err):
		return errors.New("la sesión ya no es válida")
	case errors.Is(err, hicli.ErrRoomNowEncrypted):
		return errors.New("la sala se ha cifrado después de escribirlo: descártalo y escríbelo de nuevo")
	case errors.Is(err, hicli.ErrOutdatedServer):
		return errors.New("el servidor es demasiado antiguo")
	case errors.As(err, &red), errors.Is(err, context.DeadlineExceeded), errors.Is(err, hicli.ErrFailedToCheckServerVersions):
		return errors.New("el servidor no responde")
	}
	return errors.New("error del servidor: " + diag.Clean(err.Error()))
}
