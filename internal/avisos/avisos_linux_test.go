package avisos

import (
	"bufio"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// servicio hace de escritorio en un bus privado.
type servicio struct {
	conn    *dbus.Conn
	avisos  chan recibido
	cierres chan uint32
	id      uint32
}

type recibido struct {
	app, titulo, texto string
	id, sustituye      uint32
	pistas             map[string]dbus.Variant
}

func (s *servicio) GetCapabilities() ([]string, *dbus.Error) {
	return []string{"body", "actions"}, nil
}

func (s *servicio) Notify(app string, sustituye uint32, _, titulo, texto string, _ []string, pistas map[string]dbus.Variant, _ int32) (uint32, *dbus.Error) {
	id := sustituye
	if id == 0 {
		s.id++
		id = s.id
	}
	s.avisos <- recibido{app, titulo, texto, id, sustituye, pistas}
	return id, nil
}

func (s *servicio) CloseNotification(id uint32) *dbus.Error {
	s.cierres <- id
	return nil
}

func escritorio(t *testing.T) *servicio {
	t.Helper()
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Skip("sin dbus-daemon")
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	dir, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(dir))
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	s := &servicio{conn: conn, avisos: make(chan recibido, 9), cierres: make(chan uint32, 9)}
	if err = conn.Export(s, ruta, interfaz); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.RequestName(interfaz, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	return s
}

func esperar[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("no llega")
		panic("")
	}
}

func TestAvisos(t *testing.T) {
	e := escritorio(t)
	pulsadas := make(chan string, 9)
	s, err := Abrir(nil, "", func(sala string) { pulsadas <- sala })
	if err != nil {
		t.Fatal(err)
	}
	mostrar := func(a Aviso) recibido {
		t.Helper()
		if err := s.Mostrar(a); err != nil {
			t.Fatal(err)
		}
		return esperar(t, e.avisos)
	}
	uno := mostrar(Aviso{Sala: "!una", Titulo: "Bea", Texto: "<a href=\"https://example.com\">A & B</a>\nfin", Sonido: true})
	if uno.app != Nombre || uno.titulo != "Bea" || uno.texto != "&lt;a href=\"https://example.com\"&gt;A &amp; B&lt;/a&gt; fin" {
		t.Errorf("%+v", uno)
	}
	otra := mostrar(Aviso{Sala: "!otra", Titulo: "Familia", Texto: "hola"})
	if uno.pistas["sound-name"].Value() == nil || otra.pistas["sound-name"].Value() != nil {
		t.Error("sonido")
	}
	if r := mostrar(Aviso{Sala: "!una", Titulo: "Bea", Texto: "dos"}); r.sustituye != uno.id {
		t.Errorf("no sustituye al anterior: %+v", r)
	}
	_ = e.conn.Emit(ruta, interfaz+".ActionInvoked", uint32(999), "default")
	_ = e.conn.Emit(ruta, interfaz+".ActionInvoked", otra.id, "default")
	if sala := esperar(t, pulsadas); sala != "!otra" {
		t.Error("sala pulsada:", sala)
	}
	_ = e.conn.Emit(ruta, interfaz+".NotificationClosed", otra.id, uint32(2))
	time.Sleep(100 * time.Millisecond)
	s.Quitar("!otra") // ya cerrada: no pide nada
	s.Cerrar()
	if id := esperar(t, e.cierres); id != uno.id {
		t.Error("cierra otro aviso:", id)
	}
}
