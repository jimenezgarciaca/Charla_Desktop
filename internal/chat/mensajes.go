package chat

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"strings"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/database"
)

// maxTexto deja margen bajo el límite de 65 536 bytes por evento de Matrix, que se
// aplica después de cifrar.
const maxTexto = 40_000

// Sala es una entrada de la lista.
type Sala struct {
	ID       id.RoomID `json:"id"`
	Nombre   string    `json:"nombre"`
	Avatar   string    `json:"avatar"` // dirección local de la foto, o vacío
	Color    int       `json:"color"`  // color de la inicial si no hay foto
	Miembros int       `json:"miembros"`
	Cifrada  bool      `json:"cifrada"`
	NoLeidos int       `json:"noLeidos"`
	Hora     int64     `json:"hora"`
	Vista    string    `json:"vista"`
}

// Mensaje es lo que se pinta en una burbuja. Texto nunca lleva formato: va en Formato.
type Mensaje struct {
	ID      id.EventID `json:"id"`
	Fila    int64      `json:"fila"` // posición en el historial; 0 si aún no ha vuelto del servidor
	Txn     string     `json:"txn"`
	Autor   string     `json:"autor"`
	AutorID id.UserID  `json:"autorID"`
	Avatar  string     `json:"avatar"`
	Color   int        `json:"color"`
	Propio  bool       `json:"propio"`
	Hora    int64      `json:"hora"`
	Texto   string     `json:"texto"`
	Clase   string     `json:"clase"` // texto, imagen, archivo, adjunto (sin nada que descargar), eliminado o ilegible
	Editado bool       `json:"editado"`
	Adjunto *Adjunto   `json:"adjunto"` // en imagen y archivo; Texto es el pie
	// Estado de los propios: enviado, enviando, pendiente o error.
	Estado string `json:"estado"`
	// EdicionTxn identifica la última edición si no ha llegado al servidor; Estado es el suyo.
	EdicionTxn string     `json:"edicionTxn"`
	Formato    []Nodo     `json:"formato"`
	Cita       *Cita      `json:"cita"`
	Reacciones []Reaccion `json:"reacciones"`
}

// Pagina es un tramo del historial, del más antiguo al más reciente.
type Pagina struct {
	Mensajes  []Mensaje `json:"mensajes"`
	Siguiente int64     `json:"siguiente"` // para pedir lo anterior
	HayMas    bool      `json:"hayMas"`
	// Leido es la posición hasta la que han leído todos los demás, o 0.
	Leido int64 `json:"leido"`
}

// Salas devuelve las conversaciones, la más reciente primero.
func (c *Client) Salas(ctx context.Context) ([]Sala, error) {
	h, err := c.backend()
	if err != nil {
		return nil, err
	}
	filas, err := h.DB.Room.GetBySortTS(ctx, time.Now().Add(time.Hour), 1000)
	if err != nil {
		return nil, errors.New("no se puede leer la lista de salas")
	}
	salas := make([]Sala, 0, len(filas))
	ctx = h.Log.WithContext(ctx)
	for _, r := range filas {
		if r.GetType() == event.RoomTypeSpace || r.Tombstone != nil {
			continue
		}
		s := Sala{
			ID:       r.ID,
			Nombre:   "Sala sin nombre",
			Cifrada:  r.EncryptionEvent != nil,
			NoLeidos: r.UnreadMessages,
			Hora:     r.SortingTimestamp.UnixMilli(),
			Avatar:   direccionAvatar(r.Avatar),
			Color:    indiceColor(r.ID.String()),
		}
		if r.LazyLoadSummary != nil && r.LazyLoadSummary.JoinedMemberCount != nil {
			s.Miembros = *r.LazyLoadSummary.JoinedMemberCount
		}
		if r.Name != nil && *r.Name != "" {
			s.Nombre = *r.Name
		}
		if r.PreviewEventRowID != 0 {
			if evt, err := h.DB.Event.GetByRowID(ctx, r.PreviewEventRowID); err == nil && evt != nil {
				if evt.LastEditRowID != 0 {
					evt.LastEditRef, _ = h.DB.Event.GetByRowID(ctx, evt.LastEditRowID)
				}
				s.Vista, _ = texto(evt)
				directa := r.DMUserID != nil && *r.DMUserID != ""
				if evt.Sender == h.Account.UserID {
					s.Vista = "Tú: " + s.Vista
				} else if !directa {
					s.Vista = autor(ctx, h, r.ID, evt.Sender, map[id.UserID]persona{}).nombre + ": " + s.Vista
				}
			}
		}
		salas = append(salas, s)
	}
	return salas, nil
}

// maxPaginas limita cuántas páginas seguidas sin mensajes se recorren de una vez.
const maxPaginas = 10

// Mensajes devuelve hasta limite mensajes anteriores a la posición dada (0 = los
// últimos). Si no quedan en local, los pide al servidor.
func (c *Client) Mensajes(ctx context.Context, sala id.RoomID, antes int64, limite int) (*Pagina, error) {
	return saltarVacias(antes, func(antes int64) (*Pagina, error) {
		return c.pagina(ctx, sala, antes, limite)
	})
}

// saltarVacias sigue pidiendo hasta encontrar algún mensaje o el principio de la sala.
// Una página sin mensajes no es el final: puede traer solo cambios de la sala, y el
// servidor puede devolverla vacía aunque quede historial anterior.
func saltarVacias(antes int64, pedir func(antes int64) (*Pagina, error)) (*Pagina, error) {
	for i := 1; ; i++ {
		p, err := pedir(antes)
		if err != nil || len(p.Mensajes) > 0 || !p.HayMas || i == maxPaginas {
			return p, err
		}
		antes = p.Siguiente
	}
}

func (c *Client) pagina(ctx context.Context, sala id.RoomID, antes int64, limite int) (*Pagina, error) {
	h, err := c.backend()
	if err != nil {
		return nil, err
	}
	limite = min(max(limite, 1), 200)
	ctx = h.Log.WithContext(ctx)
	resp, err := h.Paginate(ctx, sala, database.TimelineRowID(antes), limite, false)
	// La descarga del historial completo pide al servidor lo mismo: se espera a que acabe.
	for fin := time.Now().Add(20 * time.Second); errors.Is(err, hicli.ErrPaginationAlreadyInProgress) && time.Now().Before(fin); {
		select {
		case <-ctx.Done():
			return nil, traducir(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
		resp, err = h.Paginate(ctx, sala, database.TimelineRowID(antes), limite, false)
	}
	if err != nil {
		c.log.Add("historial: " + err.Error())
		return nil, traducir(err)
	}
	ediciones := map[database.EventRowID]*database.Event{}
	for _, lista := range [][]*database.Event{resp.RelatedEvents, resp.Events} {
		for _, e := range lista {
			ediciones[e.RowID] = e
		}
	}
	p := &Pagina{Siguiente: antes, HayMas: resp.HasMore, Leido: c.leidoHasta(ctx, h, sala)}
	lista := make([]*database.Event, 0, len(resp.Events))
	for i := len(resp.Events) - 1; i >= 0; i-- {
		e := resp.Events[i]
		if fila := int64(e.TimelineRowID); fila != 0 && (p.Siguiente == 0 || fila < p.Siguiente) {
			p.Siguiente = fila
		}
		if e.LastEditRowID != 0 {
			e.LastEditRef = ediciones[e.LastEditRowID]
		}
		lista = append(lista, e)
	}
	if antes == 0 {
		// Los que no han llegado al servidor no están en el historial: van al final.
		pendientes, err := h.DB.Event.GetUnsent(ctx, sala)
		if err != nil {
			c.log.Add("mensajes sin enviar: " + err.Error())
		}
		lista = append(lista, pendientes...)
	}
	p.Mensajes = c.mensajes(ctx, h, sala, lista)
	return p, nil
}

// mensajes convierte los eventos que se muestran y les añade las reacciones.
func (c *Client) mensajes(ctx context.Context, h *hicli.HiClient, sala id.RoomID, lista []*database.Event) []Mensaje {
	r := make([]Mensaje, 0, len(lista))
	autores := map[id.UserID]persona{}
	var ids []id.EventID
	for _, e := range lista {
		if m, ok := c.mensaje(ctx, h, e, autores); ok {
			r = append(r, m)
			ids = append(ids, m.ID)
		}
	}
	reacciones, err := c.reacciones(ctx, h, sala, ids, autores)
	if err != nil {
		c.log.Add("reacciones: " + err.Error())
	}
	for i := range r {
		if r[i].Clase != "eliminado" {
			r[i].Reacciones = reacciones[r[i].ID]
		}
	}
	return r
}

func (c *Client) mensaje(ctx context.Context, h *hicli.HiClient, e *database.Event, autores map[id.UserID]persona) (Mensaje, bool) {
	if e.StateKey != nil || e.RelationType == event.RelReplace {
		return Mensaje{}, false
	}
	txt, clase := texto(e)
	if clase == "" {
		return Mensaje{}, false
	}
	var adj *Adjunto
	if clase == "adjunto" {
		if a, claseAdj, pie := adjunto(e); a != nil {
			adj, clase, txt = a, claseAdj, pie
		}
	}
	quien := autor(ctx, h, e.RoomID, e.Sender, autores)
	m := Mensaje{
		ID:      e.ID,
		Fila:    int64(e.TimelineRowID),
		Txn:     e.TransactionID,
		Autor:   quien.nombre,
		AutorID: e.Sender,
		Avatar:  quien.avatar,
		Color:   indiceColor(e.Sender.String()),
		Propio:  e.Sender == h.Account.UserID,
		Hora:    e.Timestamp.UnixMilli(),
		Texto:   txt,
		Clase:   clase,
		Editado: e.LastEditRef != nil,
		Adjunto: adj,
	}
	if strings.HasPrefix(e.ID.String(), "~") {
		m.Fila = 0
	}
	if clase == "texto" {
		if cont, ok := e.GetMautrixContent().Parsed.(*event.MessageEventContent); ok && cont.Format == event.FormatHTML {
			m.Formato = formatoRecibido(cont.FormattedBody, h.Account.UserID)
		}
	}
	if clase != "eliminado" && clase != "ilegible" {
		m.Cita = c.cita(ctx, h, e, autores)
	}
	if m.Propio {
		m.Estado = c.estadoEnvio(e)
		if ed := e.LastEditRef; ed != nil && sinEnviar(ed) {
			m.Estado, m.EdicionTxn = c.estadoEnvio(ed), ed.TransactionID
		}
	}
	return m, true
}

// texto devuelve lo que se muestra de un evento y su clase ("" si no se muestra).
func texto(e *database.Event) (string, string) {
	tipo := e.GetType()
	// Primero el tipo: una reacción retirada también es un evento borrado.
	if e.RedactedBy != "" && (esMensaje(tipo) || tipo.Type == event.EventEncrypted.Type) {
		return "Mensaje eliminado", "eliminado"
	}
	if tipo.Type == event.EventEncrypted.Type {
		return "No se puede descifrar este mensaje", "ilegible"
	}
	if tipo != event.EventMessage && tipo != event.EventSticker {
		return "", ""
	}
	contenido, ok := e.GetMautrixContent().Parsed.(*event.MessageEventContent)
	if !ok {
		return "", ""
	}
	contenido.RemoveReplyFallback()
	nombre := contenido.Body
	if contenido.FileName != "" {
		nombre = contenido.FileName
	}
	switch {
	case tipo == event.EventSticker:
		return "Pegatina: " + contenido.Body, "adjunto"
	case contenido.MsgType == event.MsgImage:
		return "Imagen: " + nombre, "adjunto"
	case contenido.MsgType == event.MsgFile, contenido.MsgType == event.MsgVideo, contenido.MsgType == event.MsgAudio:
		return "Archivo: " + nombre, "adjunto"
	}
	if e.GetReplyTo() != "" { // cita que ponen al principio los clientes antiguos
		return event.TrimReplyFallbackText(contenido.Body), "texto"
	}
	return contenido.Body, "texto"
}

type persona struct{ nombre, avatar string }

func autor(ctx context.Context, h *hicli.HiClient, sala id.RoomID, usuario id.UserID, vistos map[id.UserID]persona) persona {
	if p, ok := vistos[usuario]; ok {
		return p
	}
	p := persona{nombre: usuario.Localpart()}
	if e, err := h.DB.CurrentState.Get(ctx, sala, event.StateMember, usuario.String()); err == nil && e != nil {
		if m, ok := e.GetMautrixContent().Parsed.(*event.MemberEventContent); ok {
			if n := strings.TrimSpace(m.Displayname); n != "" {
				p.nombre = n
			}
			if uri, err := m.AvatarURL.Parse(); err == nil {
				p.avatar = direccionAvatar(&uri)
			}
		}
	}
	vistos[usuario] = p
	return p
}

// indiceColor reparte las iniciales entre los seis colores de la interfaz, siempre el mismo
// para la misma sala o persona.
func indiceColor(s string) int {
	f := fnv.New32a()
	_, _ = f.Write([]byte(s))
	return int(f.Sum32() % 6)
}

// MarcarLeido envía la confirmación de lectura hasta el mensaje dado.
func (c *Client) MarcarLeido(ctx context.Context, sala id.RoomID, evento id.EventID) error {
	h, err := c.backend()
	if err != nil {
		return err
	}
	if !strings.HasPrefix(evento.String(), "$") {
		return nil // aún no está en el servidor
	}
	if err = h.MarkRead(h.Log.WithContext(ctx), sala, evento, event.ReceiptTypeRead, ""); err != nil {
		c.log.Add("marca de leído: " + err.Error())
	}
	return traducir(err)
}

// Diagnostico devuelve los datos del informe. Ninguno identifica al usuario.
func (c *Client) Diagnostico(ctx context.Context) [][2]string {
	e := c.Estado()
	datos := [][2]string{{"Fase", e.Fase}, {"Conexión", e.Conexion}}
	h, err := c.backend()
	if err != nil {
		return datos
	}
	contar := func(q string) string {
		var n int
		if h.DB.QueryRow(ctx, q).Scan(&n) != nil {
			return "?"
		}
		return fmt.Sprint(n)
	}
	var tam int64
	for _, s := range []string{"", "-wal"} {
		if st, err := os.Stat(c.ruta() + s); err == nil {
			tam += st.Size()
		}
	}
	c.mu.Lock()
	carga := c.primeraCarga
	c.mu.Unlock()
	datos = append(datos,
		[2]string{"Sesión verificada", fmt.Sprint(h.VerificationState.IsVerified)},
		[2]string{"Copia de claves", fmt.Sprint(h.KeyBackupKey != nil && h.KeyBackupVersion != "")},
		[2]string{"Salas", contar("SELECT count(*) FROM room")},
		[2]string{"Salas cifradas", contar("SELECT count(*) FROM room WHERE encryption_event IS NOT NULL")},
		[2]string{"Mensajes guardados", contar("SELECT count(*) FROM event WHERE coalesce(decrypted_type, type) = 'm.room.message'")},
		[2]string{"Mensajes sin descifrar", contar("SELECT count(*) FROM event WHERE type = 'm.room.encrypted' AND decrypted IS NULL AND redacted_by IS NULL")},
		[2]string{"Base de datos cifrada", fmt.Sprintf("sí, %d KiB", tam/1024)},
	)
	if carga > 0 {
		datos = append(datos, [2]string{"Primera sincronización", carga.Round(10 * time.Millisecond).String()})
	}
	return datos
}
