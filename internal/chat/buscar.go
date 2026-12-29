package chat

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/database"
)

// Resultado es un mensaje encontrado. El fragmento va partido para marcar la coincidencia.
type Resultado struct {
	Sala    id.RoomID  `json:"sala"`
	Evento  id.EventID `json:"evento"`
	Nombre  string     `json:"nombre"` // de la sala
	Autor   string     `json:"autor"`
	Hora    int64      `json:"hora"`
	Antes   string     `json:"antes"`
	Marca   string     `json:"marca"`
	Despues string     `json:"despues"`
}

const (
	maxResultados = 200
	anchoTrozo    = 90
)

// Se recorren los mensajes en vez de usar el índice de hicli, que busca palabras enteras
// con las reglas del inglés. Así encuentra lo mismo que Charla, con el texto ya editado y
// sin los mensajes borrados.
const buscarQuery = `
	SELECT e.room_id, e.event_id, e.sender, e.timestamp,
	       COALESCE(e.decrypted, e.content)->>'$.msgtype',
	       COALESCE(e.decrypted, e.content)->>'$.body',
	       COALESCE(e.decrypted, e.content)->>'$.filename',
	       COALESCE(e.decrypted, e.content)->>'$."m.relates_to"."m.in_reply_to".event_id',
	       COALESCE(ed.decrypted, ed.content)->>'$."m.new_content".body'
	FROM event e LEFT JOIN event ed ON ed.rowid = e.last_edit_rowid
	WHERE COALESCE(e.decrypted_type, e.type) = 'm.room.message' AND e.state_key IS NULL
	  AND e.redacted_by IS NULL AND (e.relation_type IS NULL OR e.relation_type <> 'm.replace')
	  AND e.event_id < '~'
`

func palabras(consulta string) []string {
	var r []string
	for _, p := range strings.Fields(plegar(consulta)) {
		if !slices.Contains(r, p) && len(r) < 5 {
			r = append(r, p)
		}
	}
	return r
}

// Buscar devuelve los mensajes que contienen todas las palabras, sin distinguir tildes ni
// mayúsculas, del más reciente al más antiguo. Con sala vacía busca en todas.
func (c *Client) Buscar(ctx context.Context, consulta string, sala id.RoomID) ([]Resultado, error) {
	r := []Resultado{}
	buscadas := palabras(consulta)
	if !slices.ContainsFunc(buscadas, func(p string) bool { return utf8.RuneCountInString(p) > 1 }) {
		return r, nil
	}
	h, err := c.backend()
	if err != nil {
		return nil, err
	}
	ctx = h.Log.WithContext(ctx)
	salas, err := h.DB.Room.GetBySortTS(ctx, time.Now().Add(time.Hour), 1000)
	if err != nil {
		return nil, errors.New("no se puede leer la lista de salas")
	}
	nombres := map[id.RoomID]string{}
	for _, s := range salas {
		if s.GetType() == event.RoomTypeSpace || s.Tombstone != nil {
			continue
		}
		nombres[s.ID] = "Sala sin nombre"
		if s.Name != nil && *s.Name != "" {
			nombres[s.ID] = *s.Name
		}
	}
	consultaSQL, args := buscarQuery, []any{}
	if sala != "" {
		consultaSQL += " AND e.room_id = ?"
		args = append(args, sala)
	}
	filas, err := h.DB.Query(ctx, consultaSQL+" ORDER BY e.timestamp DESC", args...)
	if err != nil {
		c.log.Add("búsqueda: " + err.Error())
		return nil, errors.New("no se ha podido buscar")
	}
	type hallado struct {
		sala   id.RoomID
		autor  id.UserID
		indice int
	}
	var hallados []hallado
	for filas.Next() && len(r) < maxResultados {
		var x Resultado
		var quien id.UserID
		var tipo, cuerpo, fichero, cita, editado sql.NullString
		if err = filas.Scan(&x.Sala, &x.Evento, &quien, &x.Hora, &tipo, &cuerpo, &fichero, &cita, &editado); err != nil {
			break
		}
		nombre, ok := nombres[x.Sala]
		if !ok || tipo.String == string(event.MsgImage) {
			continue
		}
		txt := cuerpo.String
		switch {
		case editado.Valid:
			txt = editado.String
		case fichero.String != "" && (tipo.String == string(event.MsgFile) || tipo.String == string(event.MsgVideo) || tipo.String == string(event.MsgAudio)):
			txt = fichero.String
		case cita.String != "":
			txt = event.TrimReplyFallbackText(txt)
		}
		if x.Antes, x.Marca, x.Despues, ok = fragmento(txt, buscadas); !ok {
			continue
		}
		x.Nombre = nombre
		hallados = append(hallados, hallado{x.Sala, quien, len(r)})
		r = append(r, x)
	}
	// Se cierra antes de pedir los nombres: con la consulta abierta se ocuparía otra conexión.
	if err = errors.Join(err, filas.Err(), filas.Close()); err != nil {
		if ctx.Err() == nil {
			c.log.Add("búsqueda: " + err.Error())
		}
		return nil, errors.New("no se ha podido buscar")
	}
	vistos := map[id.RoomID]map[id.UserID]persona{}
	for _, x := range hallados {
		if x.autor == h.Account.UserID {
			r[x.indice].Autor = "Tú"
			continue
		}
		if vistos[x.sala] == nil {
			vistos[x.sala] = map[id.UserID]persona{}
		}
		r[x.indice].Autor = autor(ctx, h, x.sala, x.autor, vistos[x.sala]).nombre
	}
	return r, nil
}

// fragmento parte el texto alrededor de la primera coincidencia. Devuelve false si falta
// alguna palabra.
func fragmento(txt string, buscadas []string) (antes, marca, despues string, ok bool) {
	doblado := plegar(txt)
	for _, p := range buscadas {
		if !strings.Contains(doblado, p) {
			return "", "", "", false
		}
	}
	plano := []rune(norm.NFC.String(strings.Join(strings.Fields(txt), " ")))
	doblado = plegar(string(plano))
	pos, largo := -1, 0
	for _, p := range buscadas {
		if i := strings.Index(doblado, p); i >= 0 {
			if i = utf8.RuneCountInString(doblado[:i]); pos < 0 || i < pos {
				pos, largo = i, utf8.RuneCountInString(p)
			}
		}
	}
	if pos < 0 || pos+largo > len(plano) {
		return extracto(txt, anchoTrozo), "", "", true
	}
	ini, fin := 0, len(plano)
	if fin > anchoTrozo {
		ini = min(max(pos-anchoTrozo/3, 0), fin-anchoTrozo)
		fin = min(max(ini+anchoTrozo, pos+largo), fin)
	}
	antes, marca, despues = string(plano[ini:pos]), string(plano[pos:pos+largo]), string(plano[pos+largo:fin])
	if ini > 0 {
		antes = "…" + antes
	}
	if fin < len(plano) {
		despues += "…"
	}
	return antes, marca, despues, true
}

// Cobertura dice qué parte del historial de una sala está en el equipo.
type Cobertura struct {
	Sala     id.RoomID `json:"sala"`
	Desde    int64     `json:"desde"` // 0 si no hay mensajes
	Completa bool      `json:"completa"`
	Activa   bool      `json:"activa"` // se está descargando
	Mensajes int       `json:"mensajes"`
	Error    string    `json:"error"`
}

// historial lleva las descargas del historial completo, una por sala.
type historial struct {
	mu   sync.Mutex
	fin  sync.WaitGroup
	hay  map[id.RoomID]context.CancelFunc
	nums map[id.RoomID]int
}

func (d *historial) parar(sala id.RoomID) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if parar := d.hay[sala]; parar != nil {
		parar()
	}
}

func (d *historial) pararTodo() {
	d.mu.Lock()
	for _, parar := range d.hay {
		parar()
	}
	d.mu.Unlock()
	d.fin.Wait()
}

// Cobertura devuelve desde cuándo hay mensajes guardados de una sala.
func (c *Client) Cobertura(ctx context.Context, sala id.RoomID) (Cobertura, error) {
	h, err := c.backend()
	if err != nil {
		return Cobertura{}, err
	}
	r, err := h.DB.Room.Get(ctx, sala)
	if err != nil || r == nil {
		return Cobertura{}, errors.New("no se encuentra la sala")
	}
	k := Cobertura{Sala: sala, Completa: r.PrevBatch == database.PrevBatchPaginationComplete}
	_ = h.DB.QueryRow(ctx, `
		SELECT COALESCE(MIN(e.timestamp), 0) FROM timeline t JOIN event e ON e.rowid = t.event_rowid
		WHERE t.room_id = $1 AND COALESCE(e.decrypted_type, e.type) IN ('m.room.message', 'm.room.encrypted')`, sala).Scan(&k.Desde)
	c.historial.mu.Lock()
	_, k.Activa = c.historial.hay[sala]
	k.Mensajes = c.historial.nums[sala]
	c.historial.mu.Unlock()
	return k, nil
}

// DescargarHistorial trae todo lo anterior de una sala para poder buscar en ello. Avisa del
// avance con "historial" (Cobertura).
func (c *Client) DescargarHistorial(sala id.RoomID) error {
	h, err := c.backend()
	if err != nil {
		return err
	}
	d := &c.historial
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hay == nil {
		d.hay, d.nums = map[id.RoomID]context.CancelFunc{}, map[id.RoomID]int{}
	}
	if d.hay[sala] != nil {
		return nil
	}
	ctx, parar := context.WithCancel(h.Log.WithContext(context.Background()))
	d.hay[sala], d.nums[sala] = parar, 0
	d.fin.Add(1)
	go func() {
		defer d.fin.Done()
		err := c.traerTodo(ctx, h, sala)
		parado := ctx.Err() != nil
		parar()
		d.mu.Lock()
		delete(d.hay, sala)
		d.mu.Unlock()
		if k, errK := c.Cobertura(context.Background(), sala); errK == nil {
			if err != nil && !parado {
				c.log.Add("descargar historial: " + err.Error())
				k.Error = traducir(err).Error()
			}
			c.avisar("historial", k)
		}
	}()
	return nil
}

func (c *Client) traerTodo(ctx context.Context, h *hicli.HiClient, sala id.RoomID) error {
	for {
		resp, err := h.PaginateServer(ctx, sala, 200, false)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, hicli.ErrPaginationAlreadyInProgress) || errors.Is(err, context.Canceled) {
			// Se está leyendo hacia arriba, o ha llegado un tramo nuevo: se sigue después.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
			continue
		} else if err != nil {
			return err
		}
		n := 0
		for _, e := range resp.Events {
			if e != nil && e.StateKey == nil && e.Type != event.EventReaction.Type && e.Type != event.EventRedaction.Type {
				n++
			}
		}
		c.historial.mu.Lock()
		c.historial.nums[sala] += n
		c.historial.mu.Unlock()
		if !resp.HasMore {
			return nil
		}
		if k, err := c.Cobertura(ctx, sala); err == nil {
			c.avisar("historial", k)
		}
	}
}

// DetenerHistorial para la descarga. Lo ya traído se queda.
func (c *Client) DetenerHistorial(sala id.RoomID) { c.historial.parar(sala) }
