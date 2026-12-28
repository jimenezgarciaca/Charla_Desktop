package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/database"
)

// Cita es el mensaje al que responde otro.
type Cita struct {
	ID     id.EventID `json:"id"`
	Autor  string     `json:"autor"`
	Propio bool       `json:"propio"`
	Texto  string     `json:"texto"`
	Falta  bool       `json:"falta"` // no está en el equipo: hay que pedirlo
}

const maxCita = 160

func extracto(s string, maximo int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= maximo {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:maximo-1])) + "…"
}

func contenidoOriginal(e *database.Event) json.RawMessage {
	if e.Decrypted != nil {
		return e.Decrypted
	}
	return e.Content
}

func (c *Client) cita(ctx context.Context, h *hicli.HiClient, e *database.Event, autores map[id.UserID]persona) *Cita {
	citado := e.GetReplyTo()
	// En un hilo, los clientes ponen una respuesta que nadie ha escrito.
	if citado == "" || gjson.GetBytes(contenidoOriginal(e), `m\.relates_to.is_falling_back`).Bool() {
		return nil
	}
	o, err := h.DB.Event.GetByID(ctx, e.RoomID, citado)
	if err != nil || o == nil {
		return &Cita{ID: citado, Falta: true}
	}
	return resumir(ctx, h, o, autores)
}

func resumir(ctx context.Context, h *hicli.HiClient, o *database.Event, autores map[id.UserID]persona) *Cita {
	conEdicion(ctx, h, o)
	txt, clase := texto(o)
	if clase == "" {
		txt = "Mensaje no disponible"
	}
	return &Cita{ID: o.ID, Autor: autor(ctx, h, o.RoomID, o.Sender, autores).nombre, Propio: o.Sender == h.Account.UserID, Texto: extracto(txt, maxCita)}
}

// Cita pide al servidor un mensaje citado que no está en el equipo.
func (c *Client) Cita(ctx context.Context, sala id.RoomID, evento id.EventID) (*Cita, error) {
	h, err := c.backend()
	if err != nil {
		return nil, err
	}
	ctx = h.Log.WithContext(ctx)
	e, err := h.GetEvent(ctx, sala, evento)
	if err != nil {
		return nil, traducir(err)
	} else if e.RoomID != sala {
		return nil, errors.New("el mensaje es de otra sala")
	}
	return resumir(ctx, h, e, map[id.UserID]persona{}), nil
}

// contenidoTexto prepara lo escrito, con su formato y sus menciones.
func contenidoTexto(txt string, menciones []Mencion) (event.MessageEventContent, error) {
	txt = strings.TrimSpace(strings.ReplaceAll(txt, "\r\n", "\n"))
	if txt == "" {
		return event.MessageEventContent{}, errors.New("el mensaje está vacío")
	}
	s := prepararSaliente(txt, menciones)
	if len(s.cuerpo)+len(s.html) > maxTexto {
		return event.MessageEventContent{}, fmt.Errorf("el mensaje es demasiado largo (%d caracteres)", utf8.RuneCountInString(txt))
	}
	m := event.MessageEventContent{MsgType: event.MsgText, Body: s.cuerpo, Mentions: &event.Mentions{UserIDs: s.mencionados}}
	if s.html != "" {
		m.Format, m.FormattedBody = event.FormatHTML, s.html
	}
	return m, nil
}

// Enviar manda un texto, en respuesta a otro mensaje si respondeA no está vacío. No
// interpreta órdenes. En una sala cifrada va siempre cifrado.
func (c *Client) Enviar(ctx context.Context, sala id.RoomID, txt string, respondeA id.EventID, menciones []Mencion) (*Mensaje, error) {
	h, err := c.backend()
	if err != nil {
		return nil, err
	}
	ctx = h.Log.WithContext(ctx)
	m, err := contenidoTexto(txt, menciones)
	if err != nil {
		return nil, err
	}
	if respondeA != "" {
		o, err := eventoEnviado(ctx, h, sala, respondeA)
		if err != nil {
			return nil, err
		}
		m.RelatesTo = (&event.RelatesTo{}).SetReplyTo(respondeA)
		if o.Sender != h.Account.UserID { // para que le avise
			m.Mentions.Add(o.Sender)
		}
	}
	q := c.laCola()
	e, err := h.SendMessage(ctx, sala, m, func(txn string) { q.marcarNuevo(txn, true) })
	if err != nil {
		c.log.Add("envío: " + err.Error())
		return nil, traducir(err)
	}
	r, _ := c.mensaje(ctx, h, e, map[id.UserID]persona{})
	q.despertar()
	return &r, nil
}

// Editar sustituye el texto de un mensaje propio.
func (c *Client) Editar(ctx context.Context, sala id.RoomID, evento id.EventID, txt string, menciones []Mencion) (*Mensaje, error) {
	h, err := c.backend()
	if err != nil {
		return nil, err
	}
	ctx = h.Log.WithContext(ctx)
	o, err := eventoEnviado(ctx, h, sala, evento)
	if err != nil {
		return nil, err
	}
	if _, clase := texto(o); o.Sender != h.Account.UserID || clase != "texto" {
		return nil, errors.New("solo se pueden editar los mensajes de texto propios")
	}
	nuevo, err := contenidoTexto(txt, menciones)
	if err != nil {
		return nil, err
	}
	// Fuera de new_content solo van las menciones que se añaden: a los demás ya se les avisó.
	var antes []id.UserID
	if m, ok := o.GetMautrixContent().Parsed.(*event.MessageEventContent); ok && m.Mentions != nil {
		antes = m.Mentions.UserIDs
	}
	anadidas := slices.DeleteFunc(slices.Clone(nuevo.Mentions.UserIDs), func(u id.UserID) bool { return slices.Contains(antes, u) })
	m := event.MessageEventContent{
		// Texto para clientes que no entienden las ediciones (lo pide la especificación).
		MsgType: nuevo.MsgType, Body: "* " + nuevo.Body,
		Mentions:   &event.Mentions{UserIDs: anadidas},
		NewContent: &nuevo,
		RelatesTo:  (&event.RelatesTo{}).SetReplace(evento),
	}
	if nuevo.FormattedBody != "" {
		m.Format, m.FormattedBody = nuevo.Format, "* "+nuevo.FormattedBody
	}
	q := c.laCola()
	e, err := h.SendMessage(ctx, sala, m, func(txn string) { q.marcarNuevo(txn, true) })
	if err != nil {
		c.log.Add("edición: " + err.Error())
		return nil, traducir(err)
	}
	// La base de datos se queda con la edición más reciente según la hora. La de este equipo
	// puede ir atrasada respecto a la del servidor.
	if err = h.DB.Event.SetLastEdit(ctx, o.RowID, e.RowID); err != nil {
		c.log.Add("anotar edición: " + err.Error())
	}
	q.despertar()
	return c.releerUno(ctx, sala, evento)
}

// Releer devuelve los mensajes dados tal como están ahora.
func (c *Client) Releer(ctx context.Context, sala id.RoomID, eventos []id.EventID) ([]Mensaje, error) {
	h, err := c.backend()
	if err != nil {
		return nil, err
	}
	ctx = h.Log.WithContext(ctx)
	var lista []*database.Event
	for _, id := range eventos[:min(len(eventos), 500)] {
		e, err := h.DB.Event.GetByID(ctx, sala, id)
		if err != nil {
			return nil, errors.New("no se pueden leer los mensajes")
		} else if e == nil {
			continue
		}
		conEdicion(ctx, h, e)
		lista = append(lista, e)
	}
	r := c.mensajes(ctx, h, sala, lista)
	for i := range r {
		r[i].Fila = 0 // esta consulta no la da
	}
	return r, nil
}

func (c *Client) releerUno(ctx context.Context, sala id.RoomID, evento id.EventID) (*Mensaje, error) {
	r, err := c.Releer(ctx, sala, []id.EventID{evento})
	if err != nil {
		return nil, err
	} else if len(r) == 0 {
		return nil, errors.New("no se encuentra el mensaje")
	}
	return &r[0], nil
}

// Reaccion es una reacción agrupada.
type Reaccion struct {
	Clave   string   `json:"clave"` // tal como la envió el primero
	Texto   string   `json:"texto"` // recortada, para mostrarla
	Cuenta  int      `json:"cuenta"`
	Mia     bool     `json:"mia"`
	Quienes []string `json:"quienes"`

	mias []id.EventID
}

const (
	maxPastillas = 12
	maxClave     = 24
	maxQuienes   = 20
)

// recortarClave limpia el texto de una reacción: puede ser cualquiera, no solo un emoji.
func recortarClave(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		// Los caracteres que cambian el sentido del texto desordenarían lo que va al lado.
		if unicode.IsControl(r) || r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 {
			return -1
		}
		return r
	}, s))
	if utf8.RuneCountInString(s) > maxClave {
		s = string([]rune(s)[:maxClave]) + "…"
	}
	return s
}

// mismaClave junta las reacciones iguales a la vista: unos clientes añaden el selector de
// emoji (U+FE0F) y otros no.
func mismaClave(s string) string { return strings.ReplaceAll(recortarClave(s), "\uFE0F", "") }

type reaccionSuelta struct {
	clave   string
	usuario id.UserID
	evento  id.EventID
}

// agruparReacciones cuenta una por persona. Van primero las más repetidas y, a igualdad,
// por orden de llegada, como en Element.
func agruparReacciones(lista []reaccionSuelta, yo id.UserID, nombre func(id.UserID) string) []Reaccion {
	var r []Reaccion
	donde := map[string]int{}
	vistos := map[string]bool{}
	for _, s := range lista {
		k := mismaClave(s.clave)
		if k == "" {
			continue
		}
		i, ok := donde[k]
		if !ok {
			i = len(r)
			donde[k] = i
			r = append(r, Reaccion{Clave: s.clave, Texto: recortarClave(s.clave)})
		}
		if s.usuario == yo {
			r[i].Mia = true
			r[i].mias = append(r[i].mias, s.evento)
		}
		if quien := k + "\x00" + s.usuario.String(); vistos[quien] {
			continue
		} else {
			vistos[quien] = true
		}
		r[i].Cuenta++
		if s.usuario == yo {
			r[i].Quienes = append([]string{"Tú"}, r[i].Quienes...)
		} else if len(r[i].Quienes) < maxQuienes {
			r[i].Quienes = append(r[i].Quienes, nombre(s.usuario))
		}
	}
	slices.SortStableFunc(r, func(a, b Reaccion) int { return b.Cuenta - a.Cuenta })
	return r[:min(len(r), maxPastillas)]
}

// Cuenta también lo que está en la cola: la reacción propia sin enviar aparece y la que se
// está retirando desaparece.
const reaccionesQuery = `
	SELECT relates_to, COALESCE(content->>'$."m.relates_to".key', ''), sender, event_id
	FROM event INDEXED BY event_relates_to_idx
	WHERE room_id = ? AND relates_to IN (%s)
	  AND type = 'm.reaction' AND relation_type = 'm.annotation' AND redacted_by IS NULL
	  AND event_id NOT IN (
		SELECT content->>'$.redacts' FROM event
		WHERE event_id >= '~' AND type = 'm.room.redaction' AND content->>'$.redacts' IS NOT NULL
	  )
	ORDER BY timestamp, rowid
`

func (c *Client) reacciones(ctx context.Context, h *hicli.HiClient, sala id.RoomID, eventos []id.EventID, autores map[id.UserID]persona) (map[id.EventID][]Reaccion, error) {
	r := map[id.EventID][]Reaccion{}
	if len(eventos) == 0 {
		return r, nil
	}
	args := []any{sala}
	for _, e := range eventos {
		args = append(args, e)
	}
	filas, err := h.DB.Query(ctx, fmt.Sprintf(reaccionesQuery, strings.TrimSuffix(strings.Repeat("?,", len(eventos)), ",")), args...)
	if err != nil {
		return nil, err
	}
	sueltas := map[id.EventID][]reaccionSuelta{}
	for filas.Next() {
		var a id.EventID
		var s reaccionSuelta
		if err = filas.Scan(&a, &s.clave, &s.usuario, &s.evento); err != nil {
			break
		}
		sueltas[a] = append(sueltas[a], s)
	}
	err = errors.Join(err, filas.Err(), filas.Close())
	for a, lista := range sueltas {
		r[a] = agruparReacciones(lista, h.Account.UserID, func(u id.UserID) string { return autor(ctx, h, sala, u, autores).nombre })
	}
	return r, err
}

// Reaccionar pone la reacción o, si ya está la propia, la retira.
func (c *Client) Reaccionar(ctx context.Context, sala id.RoomID, evento id.EventID, clave string) (*Mensaje, error) {
	h, err := c.backend()
	if err != nil {
		return nil, err
	}
	c.reaccionando.Lock() // dos clics seguidos no envían dos veces lo mismo
	defer c.reaccionando.Unlock()
	ctx = h.Log.WithContext(ctx)
	if _, err = eventoEnviado(ctx, h, sala, evento); err != nil {
		return nil, err
	}
	k := mismaClave(clave)
	if k == "" || len(clave) > 200 {
		return nil, errors.New("la reacción no es válida")
	}
	todas, err := c.reacciones(ctx, h, sala, []id.EventID{evento}, map[id.UserID]persona{})
	if err != nil {
		return nil, errors.New("no se pueden leer las reacciones")
	}
	q := c.laCola()
	defer q.despertar()
	nuevo := func(txn string) { q.marcarNuevo(txn, true) }
	i := slices.IndexFunc(todas[evento], func(r Reaccion) bool { return mismaClave(r.Clave) == k })
	if i >= 0 && todas[evento][i].Mia {
		for _, mia := range todas[evento][i].mias {
			if txn, ok := strings.CutPrefix(mia.String(), "~"); ok {
				if c.Descartar(ctx, txn) == nil {
					continue
				}
				// Ha salido entre tanto: se retira ya con su identificador definitivo.
				e, err := h.DB.Event.GetByTransactionID(ctx, txn)
				if err != nil || e == nil {
					continue
				}
				mia = e.ID
			}
			if _, err = h.SendEvent(ctx, sala, event.EventRedaction, &event.RedactionEventContent{Redacts: mia}, nuevo); err != nil {
				c.log.Add("retirar reacción: " + err.Error())
				return nil, traducir(err)
			}
		}
		return c.releerUno(ctx, sala, evento)
	}
	if !c.anularRetirada(ctx, h, sala, evento, k) {
		if i >= 0 {
			clave = todas[evento][i].Clave // la misma que los demás, para que se sumen
		}
		rel := (&event.RelatesTo{}).SetAnnotation(evento, clave)
		if _, err = h.SendEvent(ctx, sala, event.EventReaction, &event.ReactionEventContent{RelatesTo: *rel}, nuevo); err != nil {
			c.log.Add("reacción: " + err.Error())
			return nil, traducir(err)
		}
	}
	return c.releerUno(ctx, sala, evento)
}

// anularRetirada descarta la retirada de una reacción que aún no ha salido.
func (c *Client) anularRetirada(ctx context.Context, h *hicli.HiClient, sala id.RoomID, evento id.EventID, k string) bool {
	pendientes, err := h.DB.Event.GetAllUnsent(ctx)
	if err != nil {
		return false
	}
	for _, p := range pendientes {
		if p.RoomID != sala || p.Type != event.EventRedaction.Type {
			continue
		}
		e, err := h.DB.Event.GetByID(ctx, sala, redactado(p))
		if err == nil && e != nil && e.RelatesTo == evento && e.RedactedBy == "" && mismaClave(gjson.GetBytes(e.Content, `m\.relates_to.key`).Str) == k {
			return c.Descartar(ctx, p.TransactionID) == nil
		}
	}
	return false
}

func redactado(e *database.Event) id.EventID {
	return id.EventID(gjson.GetBytes(e.Content, "redacts").Str)
}

// destino devuelve el mensaje al que afecta un evento de la cola que no es un mensaje: una
// edición, una reacción o su retirada.
func destino(ctx context.Context, h *hicli.HiClient, e *database.Event) id.EventID {
	switch {
	case e.Type == event.EventRedaction.Type:
		if r, err := h.DB.Event.GetByID(ctx, e.RoomID, redactado(e)); err == nil && r != nil {
			return r.RelatesTo
		}
	case e.Type == event.EventReaction.Type, e.RelationType == event.RelReplace:
		return e.RelatesTo
	}
	return ""
}
