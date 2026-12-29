package chat

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/database"
)

// Miembro es una persona de la sala a la que se puede mencionar.
type Miembro struct {
	Usuario id.UserID `json:"usuario"`
	Nombre  string    `json:"nombre"`
	Avatar  string    `json:"avatar"`
	Color   int       `json:"color"`
}

const maxSugerencias = 5

// PrepararSala pide la lista de miembros si solo se conoce una parte. Sin ella no se puede
// proponer a todos ni saber si todos han leído.
func (c *Client) PrepararSala(sala id.RoomID) {
	h, err := c.backend()
	if err != nil {
		return
	}
	ctx, fin := context.WithTimeout(h.Log.WithContext(context.Background()), 30*time.Second)
	defer fin()
	if nuevos, err := h.LoadMembers(ctx, sala); err != nil {
		c.log.Add("miembros: " + err.Error())
	} else if nuevos {
		c.avisar("cambio", Cambio{Salas: []id.RoomID{sala}})
	}
}

// Sugerir devuelve hasta cinco miembros que encajan con lo escrito detrás de la arroba.
func (c *Client) Sugerir(ctx context.Context, sala id.RoomID, consulta string) ([]Miembro, error) {
	h, err := c.backend()
	if err != nil {
		return nil, err
	}
	ctx = h.Log.WithContext(ctx)
	usuarios, err := h.ClientStore.GetRoomJoinedMembers(ctx, sala)
	if err != nil {
		return nil, errors.New("no se puede leer la lista de miembros")
	}
	r := []Miembro{}
	vistos := map[id.UserID]persona{}
	for _, u := range usuarios {
		if u == h.Account.UserID {
			continue
		}
		p := autor(ctx, h, sala, u, vistos)
		if coincideMiembro(p.nombre, u, consulta) {
			r = append(r, Miembro{Usuario: u, Nombre: p.nombre, Avatar: p.avatar, Color: indiceColor(u.String())})
		}
	}
	slices.SortFunc(r, func(a, b Miembro) int {
		return cmp.Or(strings.Compare(plegar(a.Nombre), plegar(b.Nombre)), strings.Compare(a.Usuario.String(), b.Usuario.String()))
	})
	return r[:min(len(r), maxSugerencias)], nil
}

func coincideMiembro(nombre string, usuario id.UserID, consulta string) bool {
	q, n := plegar(consulta), plegar(nombre)
	return strings.HasPrefix(n, q) || strings.Contains(n, " "+q) || strings.HasPrefix(strings.ToLower(strings.TrimPrefix(usuario.String(), "@")), q)
}

// plegar quita tildes y mayúsculas, letra a letra: el resultado tiene tantas como s.
func plegar(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0x80 {
			for _, base := range norm.NFD.String(string(r)) {
				r = base
				break
			}
		}
		return unicode.ToLower(r)
	}, norm.NFC.String(s))
}

const lectoresQuery = `
	SELECT cs.state_key, COALESCE(MAX(t.rowid), 0), MAX(t.rowid) IS NOT NULL
	FROM current_state cs
	LEFT JOIN receipt r ON r.room_id = cs.room_id AND r.user_id = cs.state_key
		AND r.receipt_type = 'm.read' AND r.thread_id IN ('', 'main')
	LEFT JOIN event e ON e.event_id = r.event_id
	LEFT JOIN timeline t ON t.event_rowid = e.rowid
	WHERE cs.room_id = $1 AND cs.event_type = 'm.room.member' AND cs.membership = 'join' AND cs.state_key <> $2
	GROUP BY cs.state_key
`

// leidoHasta devuelve la posición del historial hasta la que han leído todos los demás, o
// 0 si no se sabe, si alguno se quedó antes de lo cargado o si no hay nadie más.
func (c *Client) leidoHasta(ctx context.Context, h *hicli.HiClient, sala id.RoomID) int64 {
	r, err := h.DB.Room.Get(ctx, sala)
	if err != nil || r == nil {
		return 0
	}
	filas, err := h.DB.Query(ctx, lectoresQuery, sala, h.Account.UserID)
	if err != nil {
		c.log.Add("lecturas: " + err.Error())
		return 0
	}
	defer filas.Close()
	var posiciones []int64
	for filas.Next() {
		var usuario string
		var fila int64
		var hay bool
		if err = filas.Scan(&usuario, &fila, &hay); err != nil || !hay {
			return 0
		}
		posiciones = append(posiciones, fila)
	}
	if filas.Err() != nil || len(posiciones) == 0 {
		return 0
	}
	// Con la lista a medias, puede faltar alguien que no lo haya leído.
	if !r.HasMemberList && !(r.LazyLoadSummary != nil && r.LazyLoadSummary.JoinedMemberCount != nil && len(posiciones)+1 >= *r.LazyLoadSummary.JoinedMemberCount) {
		return 0
	}
	return slices.Min(posiciones)
}

// eventoEnviado busca un mensaje que ya está en el servidor.
func eventoEnviado(ctx context.Context, h *hicli.HiClient, sala id.RoomID, evento id.EventID) (*database.Event, error) {
	if !strings.HasPrefix(evento.String(), "$") {
		return nil, errors.New("el mensaje todavía no se ha enviado")
	}
	e, err := h.DB.Event.GetByID(ctx, sala, evento)
	if err != nil || e == nil {
		return nil, errors.New("no se encuentra el mensaje")
	} else if e.RedactedBy != "" {
		return nil, errors.New("el mensaje se ha eliminado")
	}
	conEdicion(ctx, h, e)
	return e, nil
}

func conEdicion(ctx context.Context, h *hicli.HiClient, e *database.Event) {
	if e.LastEditRowID != 0 && e.LastEditRef == nil {
		e.LastEditRef, _ = h.DB.Event.GetByRowID(ctx, e.LastEditRowID)
	}
}

func esMensaje(t event.Type) bool { return t == event.EventMessage || t == event.EventSticker }
