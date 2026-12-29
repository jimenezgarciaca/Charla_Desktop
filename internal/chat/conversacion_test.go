package chat

import (
	"slices"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// probarConversacion comprueba respuestas, ediciones, menciones, formato, reacciones y
// marcas de leído en los dos sentidos, con y sin red.
func probarConversacion(t *testing.T, c *Client, el *element, corte *red, sala id.RoomID, ana, bea string) {
	t.Helper()
	ctx := t.Context()
	h, _ := c.backend()
	r, _ := h.DB.Room.Get(ctx, sala)
	cifrada := r.EncryptionEvent != nil
	buscar := func(evento id.EventID) *Mensaje {
		for _, m := range ultimos(t, c, sala) {
			if m.ID == evento {
				return &m
			}
		}
		return nil
	}
	esperarMensaje := func(que string, evento id.EventID, f func(*Mensaje) bool) Mensaje {
		t.Helper()
		var m *Mensaje
		esperar(t, que, func() bool { m = buscar(evento); return m != nil && f(m) })
		return *m
	}
	// enviar devuelve el mensaje cuando ya está en el servidor.
	enviar := func(txt string, respondeA id.EventID, menciones ...Mencion) Mensaje {
		t.Helper()
		m, err := c.Enviar(ctx, sala, txt, respondeA, menciones)
		if err != nil {
			t.Fatal(err)
		}
		var v *Mensaje
		esperar(t, "envío de "+txt, func() bool {
			ms := ultimos(t, c, sala)
			i := slices.IndexFunc(ms, func(x Mensaje) bool { return x.Txn == m.Txn })
			if i >= 0 {
				v = &ms[i]
			}
			return v != nil && v.Estado == EstadoEnviado
		})
		return *v
	}
	ver := func(usuario string, args map[string]any) respuesta {
		t.Helper()
		args["usuario"], args["sala"] = usuario, sala
		return el.orden("ver", args)
	}
	deBea := func(contenido map[string]any) id.EventID {
		t.Helper()
		return el.orden("contenido", map[string]any{"usuario": "bea", "sala": sala, "contenido": contenido}).Evento
	}

	// Responder, con formato y una mención.
	c.PrepararSala(sala)
	if s, err := c.Sugerir(ctx, sala, "garc"); err != nil || len(s) != 1 || s[0].Usuario.String() != bea || s[0].Nombre != "Bea García" {
		t.Fatal("sugerencias:", s, err)
	}
	pregunta := deBea(map[string]any{"msgtype": "m.text", "body": "¿Traéis\n el postre?"})
	esperarMensaje("pregunta", pregunta, func(*Mensaje) bool { return true })
	resp := enviar("**Sí**, Bea García, lo llevo yo", pregunta, Mencion{"Bea García", id.UserID(bea)})
	if resp.Cita == nil || resp.Cita.ID != pregunta || resp.Cita.Texto != "¿Traéis el postre?" || resp.Cita.Autor != "Bea García" || resp.Cita.Propio || resp.Cita.Falta {
		t.Errorf("cita: %+v", resp.Cita)
	}
	if len(resp.Formato) != 4 || resp.Formato[0].T != "negrita" || resp.Formato[2].T != "mencion" || resp.Formato[2].M {
		t.Errorf("formato propio: %+v", resp.Formato)
	}
	v := ver("bea", map[string]any{"evento": resp.ID, "texto": "**Sí**, Bea García, lo llevo yo"})
	if v.Cita != pregunta || !slices.Equal(v.Menciones, []id.UserID{id.UserID(bea)}) || v.HTML != `<strong>Sí</strong>, <a href="https://matrix.to/#/`+bea+`">Bea García</a>, lo llevo yo` {
		t.Errorf("respuesta vista por bea: %+v", v)
	}
	if _, err := c.Enviar(ctx, sala, "x", "$no-existe", nil); err == nil {
		t.Error("ha respondido a un mensaje que no existe")
	}

	// Recibir una respuesta que me menciona, con HTML que no debe pasar.
	conMencion := deBea(map[string]any{
		"msgtype": "m.text", "body": "> <" + ana + "> lo llevo yo\n\nGracias, ana", "format": "org.matrix.custom.html",
		"formatted_body": `<mx-reply>x</mx-reply>Gracias, <a href="https://matrix.to/#/` + ana + `">ana</a><script>alert(1)</script>`,
		"m.relates_to":   map[string]any{"m.in_reply_to": map[string]any{"event_id": resp.ID}}, "m.mentions": map[string]any{"user_ids": []string{ana}},
	})
	m := esperarMensaje("respuesta de bea", conMencion, func(m *Mensaje) bool { return m.Cita != nil })
	if !m.Cita.Propio || m.Texto != "Gracias, ana" || len(m.Formato) != 2 || !m.Formato[1].M || m.Formato[1].N[0].X != "ana" {
		t.Errorf("respuesta recibida: %+v %+v", m, m.Cita)
	}
	// Responder a un mensaje que no está en el equipo: se pide al servidor.
	if _, err := h.DB.Exec(ctx, "DELETE FROM event WHERE event_id = $1", pregunta); err != nil {
		t.Fatal(err)
	}
	if m = *buscar(resp.ID); m.Cita == nil || !m.Cita.Falta {
		t.Errorf("cita que falta: %+v", m.Cita)
	}
	if q, err := c.Cita(ctx, sala, pregunta); err != nil || q.Texto != "¿Traéis el postre?" || q.Autor != "Bea García" {
		t.Error("cita pedida al servidor:", q, err)
	}

	// Editar.
	editar := func(txt string, menciones ...Mencion) Mensaje {
		t.Helper()
		m, err := c.Editar(ctx, sala, resp.ID, txt, menciones)
		if err != nil || m.Texto != txt || !m.Editado {
			t.Fatal("editar:", m, err)
		}
		return *m
	}
	estado := func(quiere, txt string) Mensaje {
		t.Helper()
		return esperarMensaje(txt+": "+quiere, resp.ID, func(m *Mensaje) bool { return m.Estado == quiere && m.Texto == txt })
	}
	editar("*No*, lo lleva Bea García", Mencion{"Bea García", id.UserID(bea)})
	for _, u := range []string{"ana", "bea"} {
		v = ver(u, map[string]any{"evento": resp.ID, "texto": "*No*, lo lleva Bea García"})
		if !v.Editado || !strings.HasPrefix(v.HTML, "<em>No</em>") || !slices.Equal(v.Menciones, []id.UserID{id.UserID(bea)}) {
			t.Errorf("edición vista por %s: %+v", u, v)
		}
	}
	if m = estado(EstadoEnviado, "*No*, lo lleva Bea García"); m.Cita == nil || m.EdicionTxn != "" {
		t.Errorf("tras editar: %+v", m)
	}
	// Sin red queda pendiente y se puede descartar: vuelve el texto anterior.
	corte.poner("cortada")
	editar("Esto no llega")
	m = estado(EstadoPendiente, "Esto no llega")
	if err := c.Descartar(ctx, m.EdicionTxn); err != nil {
		t.Error("descartar una edición:", err)
	}
	estado(EstadoEnviado, "*No*, lo lleva Bea García")
	editar("Esto sí llega")
	estado(EstadoPendiente, "Esto sí llega")
	corte.poner("")
	estado(EstadoEnviado, "Esto sí llega")
	ver("bea", map[string]any{"evento": resp.ID, "texto": "Esto sí llega"})
	// Una edición hecha desde otra sesión, y otra de otra persona sobre un mensaje mío, que no vale.
	sustituir := func(usuario, txt string) {
		el.orden("contenido", map[string]any{"usuario": usuario, "sala": sala, "contenido": map[string]any{
			"msgtype": "m.text", "body": "* " + txt, "m.new_content": map[string]any{"msgtype": "m.text", "body": txt},
			"m.relates_to": map[string]any{"rel_type": "m.replace", "event_id": resp.ID},
		}})
	}
	sustituir("bea", "Suplantado")
	sustituir("ana", "Desde Element")
	estado(EstadoEnviado, "Desde Element")
	if _, err := c.Editar(ctx, sala, conMencion, "ajeno", nil); err == nil {
		t.Error("ha editado un mensaje de otra persona")
	}

	// Reaccionar: poner, sumarse a la de otro y retirar.
	reaccionar := func(clave string) *Mensaje {
		t.Helper()
		m, err := c.Reaccionar(ctx, sala, conMencion, clave)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	resumen := func(m *Mensaje) (s string) {
		for _, r := range m.Reacciones {
			s += r.Texto + strings.Repeat("+", r.Cuenta)
			if r.Mia {
				s += "yo"
			}
		}
		return s
	}
	hay := func(quiere string) {
		t.Helper()
		var tiene string
		for range 100 {
			if m := buscar(conMencion); m != nil {
				if tiene = resumen(m); tiene == quiere {
					return
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("reacciones: %q, se esperaba %q", tiene, quiere)
	}
	if m := reaccionar("👍"); resumen(m) != "👍+yo" { // aparece sin esperar al servidor
		t.Error("al reaccionar:", resumen(m))
	}
	ver("bea", map[string]any{"evento": conMencion, "reacciones": map[string]int{"👍": 1}})
	el.orden("reaccionar", map[string]any{"usuario": "bea", "sala": sala, "evento": conMencion, "clave": "👍"})
	suya := el.orden("reaccionar", map[string]any{"usuario": "bea", "sala": sala, "evento": conMencion, "clave": "❤️"}).Evento
	hay("👍++yo❤️+")
	if q := buscar(conMencion).Reacciones[0].Quienes; !slices.Equal(q, []string{"Tú", "Bea García"}) {
		t.Error("quiénes:", q)
	}
	if m := reaccionar("👍\uFE0F"); resumen(m) != "👍+❤️+" { // es la misma aunque lleve el selector
		t.Error("al retirar:", resumen(m))
	}
	ver("bea", map[string]any{"evento": conMencion, "reacciones": map[string]int{"👍": 1, "❤️": 1}})
	el.orden("borrar", map[string]any{"usuario": "bea", "sala": sala, "evento": suya})
	hay("👍+")
	if slices.ContainsFunc(ultimos(t, c, sala), func(m Mensaje) bool { return m.Clase == "eliminado" }) {
		t.Error("retirar una reacción deja un mensaje eliminado")
	}
	// Sin red: poner y quitar se anulan; lo que queda sale al volver.
	corte.poner("cortada")
	reaccionar("🎉")
	if m := reaccionar("🎉"); resumen(m) != "👍+" {
		t.Error("poner y quitar sin red:", resumen(m))
	}
	reaccionar("😂")
	hay("👍+😂+yo")
	corte.poner("")
	ver("bea", map[string]any{"evento": conMencion, "reacciones": map[string]int{"👍": 1, "😂": 1}})
	ver("ana", map[string]any{"evento": conMencion, "reacciones": map[string]int{"👍": 1, "😂": 1}})
	esperar(t, "reacción fuera de la cola", func() bool { e, _ := h.DB.Event.GetAllUnsent(ctx); return len(e) == 0 })
	corte.poner("cortada")
	reaccionar("😂")
	hay("👍+")
	if m := reaccionar("😂"); resumen(m) != "👍+😂+yo" { // se arrepiente antes de que salga
		t.Error("anular una retirada:", resumen(m))
	}
	corte.poner("")
	// Las reacciones nunca van cifradas; los mensajes de esta sala, sí.
	var claras int
	_ = h.DB.QueryRow(ctx, "SELECT COUNT(*) FROM event WHERE room_id = $1 AND type = 'm.reaction'", sala).Scan(&claras)
	if claras == 0 {
		t.Error("las reacciones se han enviado con otro tipo")
	}
	// Una que rechaza el servidor desaparece y no se queda en la cola.
	if _, err := h.SendEvent(ctx, sala, event.EventReaction, &event.ReactionEventContent{RelatesTo: *(&event.RelatesTo{}).SetAnnotation(conMencion, "😂")}, nil); err != nil {
		t.Fatal(err)
	}
	c.laCola().despertar()
	esperar(t, "reacción rechazada fuera de la cola", func() bool { e, _ := h.DB.Event.GetAllUnsent(ctx); return len(e) == 0 })
	hay("👍+😂+yo")

	// Marcas de leído: solo cuando los demás han llegado hasta ahí.
	leido := func(m Mensaje) bool {
		p, err := c.Mensajes(ctx, sala, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(p.Mensajes, func(x Mensaje) bool { return x.ID == m.ID })
		return p.Leido != 0 && i >= 0 && p.Mensajes[i].Fila <= p.Leido
	}
	uno, dos := enviar("Marca uno", ""), enviar("Marca dos", "")
	if leido(uno) {
		t.Error("leído antes de tiempo")
	}
	el.orden("leer", map[string]any{"usuario": "bea", "sala": sala, "evento": uno.ID})
	esperar(t, "leído por bea", func() bool { return leido(uno) })
	if leido(dos) {
		t.Error("el siguiente no lo ha leído")
	}
	if r := el.orden("recibir", map[string]any{"usuario": "bea", "sala": sala, "texto": "Marca dos"}); r.Cifrado != cifrada {
		t.Error("cifrado:", r.Cifrado)
	}
}

func probarBusqueda(t *testing.T, c *Client, el *element, sala, abierta id.RoomID) {
	t.Helper()
	ctx := t.Context()
	buscar := func(consulta string, donde id.RoomID) []Resultado {
		t.Helper()
		r, err := c.Buscar(ctx, consulta, donde)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := buscar("ANTIGUO camion nandu", sala); len(r) != maxResultados || r[0].Marca != "antiguo" || r[0].Autor != "Bea García" || r[0].Nombre != "Sala cifrada" {
		t.Errorf("búsqueda sin tildes: %d %+v", len(r), r[:min(len(r), 1)])
	}
	if r := buscar("tiguo 249", ""); len(r) != 1 || r[0].Sala != sala {
		t.Errorf("trozo de palabra: %+v", r)
	}
	// El texto editado sustituye al original, y cada edición cuenta una sola vez.
	if r := buscar("desde element", ""); len(r) != 2 {
		t.Errorf("editados: %+v", r)
	}
	for _, s := range []string{"sí llega", "Suplantado", "a"} {
		if r := buscar(s, ""); len(r) != 0 {
			t.Errorf("%q encuentra %+v", s, r)
		}
	}
	if r := buscar("marca uno", abierta); len(r) != 1 || r[0].Autor != "Tú" {
		t.Errorf("en una sala: %+v", r)
	}
	// Un mensaje borrado deja de encontrarse.
	e := el.orden("contenido", map[string]any{"usuario": "bea", "sala": sala, "contenido": map[string]any{"msgtype": "m.text", "body": "Secreto pasajero"}}).Evento
	esperar(t, "mensaje que borrar", func() bool { return len(buscar("pasajero", "")) == 1 })
	el.orden("borrar", map[string]any{"usuario": "bea", "sala": sala, "evento": e})
	esperar(t, "borrado", func() bool { return len(buscar("pasajero", "")) == 0 })

	// Descargar el historial completo desde cero.
	h, _ := c.backend()
	if _, err := h.DB.Exec(ctx, "DELETE FROM timeline WHERE room_id = $1", sala); err != nil {
		t.Fatal(err)
	}
	if _, err := h.DB.Exec(ctx, "UPDATE room SET prev_batch = '' WHERE room_id = $1", sala); err != nil {
		t.Fatal(err)
	}
	if k, _ := c.Cobertura(ctx, sala); k.Completa || k.Desde != 0 {
		t.Errorf("cobertura vacía: %+v", k)
	}
	if err := c.DescargarHistorial(sala); err != nil {
		t.Fatal(err)
	}
	esperar(t, "historial completo", func() bool {
		k, _ := c.Cobertura(ctx, sala)
		return k.Completa && !k.Activa && k.Mensajes >= 250 && k.Desde > 0
	})
	if ms := todos(t, c, sala); contiene(ms, "Mensaje antiguo 0: ñandú, camión, 👩‍🚀") == nil {
		t.Error("falta historial")
	}
}
