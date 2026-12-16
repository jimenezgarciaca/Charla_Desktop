package avisos

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
	"golang.org/x/image/draw"
)

const (
	ladoIcono = 64
	interfaz  = "org.freedesktop.Notifications"
	ruta      = "/org/freedesktop/Notifications"
)

// Sistema habla con el servicio de avisos del escritorio por D-Bus.
type Sistema struct {
	conn     *dbus.Conn
	servicio dbus.BusObject
	icono    *imagenDBus
	pulsado  func(sala string)

	mu    sync.Mutex
	salas map[string]uint32 // el aviso que hay de cada sala
}

// imagenDBus es el formato "image-data" de la especificación.
type imagenDBus struct {
	Ancho, Alto, Fila int32
	Alfa              bool
	Bits, Canales     int32
	Datos             []byte
}

// Abrir se conecta al servicio de avisos. pulsado recibe la sala del aviso elegido.
func Abrir(icono []byte, _ string, pulsado func(sala string)) (*Sistema, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, errors.New("sin bus de sesión")
	}
	s := &Sistema{conn: conn, servicio: conn.Object(interfaz, ruta), pulsado: pulsado, salas: map[string]uint32{}}
	var capacidades []string
	if err = s.servicio.Call(interfaz+".GetCapabilities", 0).Store(&capacidades); err != nil { // solo para saber si está
		_ = conn.Close()
		return nil, errors.New("sin servicio de avisos")
	}
	if img, err := png.Decode(bytes.NewReader(icono)); err == nil {
		n := image.NewNRGBA(image.Rect(0, 0, ladoIcono, ladoIcono))
		draw.BiLinear.Scale(n, n.Bounds(), img, img.Bounds(), draw.Src, nil)
		s.icono = &imagenDBus{ladoIcono, ladoIcono, int32(n.Stride), true, 8, 4, n.Pix}
	}
	if err = conn.AddMatchSignal(dbus.WithMatchObjectPath(ruta), dbus.WithMatchInterface(interfaz)); err != nil {
		_ = conn.Close()
		return nil, errors.New("sin respuesta de los avisos")
	}
	senales := make(chan *dbus.Signal, 16)
	conn.Signal(senales)
	go s.escuchar(senales)
	return s, nil
}

func (s *Sistema) escuchar(senales <-chan *dbus.Signal) {
	for senal := range senales { // se cierra con la conexión
		if len(senal.Body) < 2 {
			continue
		}
		id, _ := senal.Body[0].(uint32)
		s.mu.Lock()
		sala := ""
		for k, v := range s.salas {
			if v == id {
				sala = k
			}
		}
		if senal.Name == interfaz+".NotificationClosed" {
			delete(s.salas, sala)
		}
		s.mu.Unlock()
		if sala != "" && senal.Name == interfaz+".ActionInvoked" {
			s.pulsado(sala)
		}
	}
}

// Se escapa siempre: hay servicios que interpretan etiquetas sin anunciarlo. En uno que no
// las interprete, lo peor es que se lea "&lt;" en lugar de "<".
var escapar = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// Mostrar enseña un aviso. Si ya había uno de la misma sala, lo sustituye.
func (s *Sistema) Mostrar(a Aviso) error {
	texto := escapar.Replace(limpiar(a.Texto, maxTexto))
	pistas := map[string]dbus.Variant{
		"category": dbus.MakeVariant("im.received"),
		"urgency":  dbus.MakeVariant(byte(1)),
	}
	if a.Sonido {
		pistas["sound-name"] = dbus.MakeVariant("message-new-instant")
	} else {
		pistas["suppress-sound"] = dbus.MakeVariant(true)
	}
	if s.icono != nil {
		pistas["image-data"] = dbus.MakeVariant(*s.icono)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var id uint32
	err := s.servicio.Call(interfaz+".Notify", 0, Nombre, s.salas[a.Sala], "", limpiar(a.Titulo, maxTitulo), texto,
		[]string{"default", "Abrir"}, pistas, int32(-1)).Store(&id)
	if err != nil {
		return errors.New("el escritorio no ha mostrado el aviso")
	}
	s.salas[a.Sala] = id
	return nil
}

// Quitar retira el aviso de una sala, si lo hay.
func (s *Sistema) Quitar(sala string) {
	s.mu.Lock()
	id, ok := s.salas[sala]
	delete(s.salas, sala)
	s.mu.Unlock()
	if ok {
		s.servicio.Call(interfaz+".CloseNotification", 0, id)
	}
}

// Cerrar retira todos los avisos: con la app cerrada, pulsarlos no haría nada.
func (s *Sistema) Cerrar() {
	s.mu.Lock()
	salas := make([]string, 0, len(s.salas))
	for sala := range s.salas {
		salas = append(salas, sala)
	}
	s.mu.Unlock()
	for _, sala := range salas {
		s.Quitar(sala)
	}
	_ = s.conn.Close()
}
