package chat

import (
	"context"
	"fmt"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/jsoncmd"
)

// Aviso es un aviso del sistema por los mensajes nuevos de una sala.
type Aviso struct {
	Sala   id.RoomID
	Titulo string
	Texto  string
	Sonido bool
}

// SinAviso indica que los mensajes de la sala ya se han leído.
type SinAviso struct{ Sala id.RoomID }

// Viendo indica la sala que el usuario tiene delante, o "" si la ventana no está activa.
func (c *Client) Viendo(sala id.RoomID) {
	c.mu.Lock()
	c.viendo = sala
	c.mu.Unlock()
	if sala != "" {
		c.avisar("sin-aviso", SinAviso{sala})
	}
}

// avisarDe avisa de lo que ha traído una sincronización: un aviso por sala. Qué mensajes
// avisan y cuáles suenan lo deciden las reglas de la cuenta, que aplica hicli. La primera
// sincronización después de abrir la app no avisa.
func (c *Client) avisarDe(h *hicli.HiClient, salas map[id.RoomID]*jsoncmd.SyncRoom) {
	ctx := h.Log.WithContext(context.Background())
	for sala, r := range salas {
		c.mu.Lock()
		viendo := c.viendo == sala
		c.mu.Unlock()
		if r.DismissNotifications {
			c.avisar("sin-aviso", SinAviso{sala})
		}
		if viendo {
			continue
		}
		a := Aviso{Sala: sala}
		n := 0
		for _, aviso := range r.Notifications {
			e := aviso.Event
			if e == nil || e.RelationType == event.RelReplace || e.Sender == h.Account.UserID {
				continue
			}
			txt, clase := texto(e)
			if clase == "" || clase == "eliminado" {
				continue
			} else if clase == "ilegible" {
				txt = "Mensaje nuevo"
			}
			n++
			a.Sonido = a.Sonido || aviso.Sound
			a.Titulo = autor(ctx, h, sala, e.Sender, map[id.UserID]persona{}).nombre
			a.Texto = txt
			if aviso.Room != nil && aviso.Room.Name != nil && *aviso.Room.Name != "" && (aviso.Room.DMUserID == nil || *aviso.Room.DMUserID == "") {
				a.Texto = a.Titulo + ": " + txt
				a.Titulo = *aviso.Room.Name
			}
		}
		if n == 0 {
			continue
		} else if n > 1 {
			a.Texto = fmt.Sprintf("%d mensajes nuevos. %s", n, a.Texto)
		}
		c.avisar("aviso", a)
	}
}
