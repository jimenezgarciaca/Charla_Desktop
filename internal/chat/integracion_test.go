package chat

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/diag"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/secret"
)

// Prueba contra un Synapse de usar y tirar y la criptografía de Element. Se lanza
// con prueba/synapse.sh; sin él se omite.

type memoria struct{ k *secret.Keys }

func (m *memoria) Load() (secret.Keys, error) {
	if m.k == nil {
		return secret.Keys{}, secret.ErrMissing
	}
	return *m.k, nil
}

func (m *memoria) Create() (secret.Keys, error) {
	raw := make([]byte, 64)
	_, _ = rand.Read(raw)
	m.k = &secret.Keys{Database: raw[:32], Pickle: raw[32:]}
	return *m.k, nil
}

func (m *memoria) Delete() error { m.k = nil; return nil }

type element struct {
	t   *testing.T
	in  io.Writer
	out *bufio.Reader
}

type respuesta struct {
	OK           bool
	Error        string
	Usuario      string
	Recuperacion string
	Sala         id.RoomID
	Tipo         string
	Cifrado      bool
	Escudo       int
	Verificado   bool
	Nombres      []string
	Evento       id.EventID
	Texto, HTML  string
	Cita         id.EventID
	Editado      bool
	Menciones    []id.UserID
	Reacciones   map[string]int
	Datos, Mini  []byte
}

func nuevoElement(t *testing.T) *element {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "node", "element.mjs")
	cmd.Dir = filepath.Join("..", "..", "prueba")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
	return &element{t, in, bufio.NewReaderSize(out, 1<<20)}
}

func (e *element) orden(nombre string, args map[string]any) respuesta {
	e.t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	args["orden"] = nombre
	datos, _ := json.Marshal(args)
	if _, err := fmt.Fprintln(e.in, string(datos)); err != nil {
		e.t.Fatal(err)
	}
	linea, err := e.out.ReadBytes('\n')
	if err != nil {
		e.t.Fatal(nombre, err)
	}
	var r respuesta
	if err = json.Unmarshal(linea, &r); err != nil || !r.OK {
		e.t.Fatalf("%s: %v %s", nombre, err, linea)
	}
	// Con otro tipo, Element lo recibe y lo descifra, pero no lo muestra.
	if nombre == "recibir" && r.Tipo != "m.room.message" {
		e.t.Errorf("%v recibe %q con tipo %s", args["usuario"], args["texto"], r.Tipo)
	}
	return r
}

func esperar(t *testing.T, que string, f func() bool) {
	t.Helper()
	for fin := time.Now().Add(60 * time.Second); time.Now().Before(fin); time.Sleep(100 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatal("tiempo agotado: " + que)
}

func todos(t *testing.T, c *Client, sala id.RoomID) []Mensaje {
	t.Helper()
	var r []Mensaje
	var antes int64
	for {
		p, err := c.Mensajes(t.Context(), sala, antes, 100)
		if err != nil {
			t.Fatal(err)
		}
		r = append(slices.Clone(p.Mensajes), r...)
		if !p.HayMas {
			return r
		}
		antes = p.Siguiente
	}
}

// ultimos devuelve lo que la ventana pide al abrir la sala, sin contactar con el servidor.
func ultimos(t *testing.T, c *Client, sala id.RoomID) []Mensaje {
	t.Helper()
	p, err := c.Mensajes(t.Context(), sala, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	return p.Mensajes
}

func contiene(ms []Mensaje, texto string) *Mensaje {
	for i := range ms {
		if ms[i].Texto == texto {
			return &ms[i]
		}
	}
	return nil
}

func TestContraElement(t *testing.T) {
	servidor := os.Getenv("CHARLA_PRUEBA_SERVIDOR")
	if servidor == "" {
		t.Skip("sin servidor de prueba")
	}
	ctx := context.Background()
	corte := nuevaRed(t, servidor)
	el := nuevoElement(t)
	ana := el.orden("entrar", map[string]any{"usuario": "ana", "principal": true})
	bea := el.orden("entrar", map[string]any{"usuario": "bea"})
	sala := el.orden("crearSala", map[string]any{"usuario": "ana", "invitar": bea.Usuario, "nombre": "Sala cifrada", "cifrada": true}).Sala
	abierta := el.orden("crearSala", map[string]any{"usuario": "ana", "invitar": bea.Usuario, "nombre": "Sala abierta"}).Sala

	// Bea pone foto y nombre.
	foto := image.NewRGBA(image.Rect(0, 0, 200, 200))
	draw.Draw(foto, foto.Bounds(), image.NewUniform(color.RGBA{20, 120, 220, 255}), image.Point{}, draw.Src)
	var pngFoto bytes.Buffer
	if err := png.Encode(&pngFoto, foto); err != nil {
		t.Fatal(err)
	}
	el.orden("foto", map[string]any{"usuario": "bea", "nombre": "Bea García", "png": pngFoto.Bytes()})

	// Historial anterior a nuestra sesión: solo se lee con la copia de claves.
	var antiguos []string
	for i := range 250 {
		antiguos = append(antiguos, fmt.Sprintf("Mensaje antiguo %d: ñandú, camión, 👩‍🚀", i))
	}
	el.orden("enviar", map[string]any{"usuario": "bea", "sala": sala, "textos": antiguos})
	el.orden("recibir", map[string]any{"usuario": "ana", "sala": sala, "texto": antiguos[249]})
	// La clave de sala cambia cada 100 mensajes: son tres.
	el.orden("copiaLista", map[string]any{"usuario": "ana", "claves": 3})

	dir := filepath.Join(t.TempDir(), "datos")
	claves := &memoria{}
	var log diag.Log
	avisos := make(chan any, 100)
	nuevo := func() *Client {
		return New(dir, claves, &log, func(_ string, d any) {
			switch d.(type) {
			case Aviso, SinAviso:
				avisos <- d
			}
		})
	}
	// aviso devuelve los avisos que llegan hasta el de la sala dada.
	aviso := func(sala id.RoomID) Aviso {
		t.Helper()
		for plazo := time.After(30 * time.Second); ; {
			select {
			case d := <-avisos:
				if a, ok := d.(Aviso); ok && a.Sala == sala {
					return a
				}
			case <-plazo:
				t.Fatal("sin aviso")
			}
		}
	}
	vaciar := func() (n int) {
		for time.Sleep(time.Second); ; n++ {
			select {
			case d := <-avisos:
				if _, ok := d.(Aviso); !ok {
					n--
				}
			default:
				return n
			}
		}
	}
	c := nuevo()
	c.Start(ctx)
	if f := c.Estado().Fase; f != FaseInicio {
		t.Fatal("fase inicial:", f)
	}
	if err := c.Login(ctx, corte.direccion(), "ana", "otra"); err == nil || !strings.Contains(err.Error(), "incorrectos") {
		t.Fatal("contraseña incorrecta:", err)
	}
	if _, err := os.Stat(filepath.Join(dir, fichero)); !os.IsNotExist(err) {
		t.Fatal("quedan datos tras un inicio fallido")
	}
	if err := c.Login(ctx, corte.direccion(), "ana", "clave-ana"); err != nil {
		t.Fatal(err)
	}
	if f := c.Estado().Fase; f != FaseVerificar {
		t.Fatal("fase tras iniciar sesión:", f)
	}
	if err := c.Verificar(ctx, "EsTU LZfb 2XU6"); err == nil {
		t.Fatal("aceptó una clave de recuperación incorrecta")
	}
	if err := c.Verificar(ctx, ana.Recuperacion); err != nil {
		t.Fatal(err)
	}
	el.orden("dispositivoVerificado", map[string]any{"usuario": "ana", "nombre": "Charla Desktop"})

	esperar(t, "lista de salas", func() bool {
		s, err := c.Salas(ctx)
		return err == nil && len(s) == 2
	})
	salas, _ := c.Salas(ctx)
	for _, s := range salas {
		if s.Cifrada != (s.ID == sala) {
			t.Errorf("%s cifrada=%v", s.Nombre, s.Cifrada)
		}
	}
	defer func() {
		if t.Failed() {
			t.Log("\n" + log.Report("prueba", c.Diagnostico(ctx)))
		}
	}()
	esperar(t, "historial descifrado", func() bool {
		ms := todos(t, c, sala)
		return len(ms) == len(antiguos) && !slices.ContainsFunc(ms, func(m Mensaje) bool { return m.Clase == "ilegible" })
	})
	ms := todos(t, c, sala)
	var textos []string
	for _, m := range ms {
		textos = append(textos, m.Texto)
	}
	if !slices.Equal(textos, antiguos) {
		t.Errorf("historial incompleto o desordenado: %d mensajes, se esperaban %d", len(textos), len(antiguos))
	}

	// Nombre, foto, miembros y último mensaje.
	esperar(t, "datos de la sala", func() bool {
		salas, _ = c.Salas(ctx)
		i := slices.IndexFunc(salas, func(s Sala) bool { return s.ID == sala })
		return i >= 0 && salas[i].Miembros == 2 && salas[i].Vista == "Bea García: "+antiguos[249]
	})
	ultimo := ms[len(ms)-1]
	if ultimo.Autor != "Bea García" || ultimo.Avatar == "" {
		t.Errorf("autor: %+v", ultimo)
	}
	for range 2 { // la segunda sale de la base de datos
		w := httptest.NewRecorder()
		c.ServeHTTP(w, httptest.NewRequest(http.MethodGet, ultimo.Avatar, nil))
		img, err := png.Decode(w.Body)
		if err != nil || w.Code != http.StatusOK || img.Bounds().Dx() != ladoAvatar {
			t.Fatal("foto de bea:", w.Code, err)
		}
		if r, g, b, _ := img.At(48, 48).RGBA(); b>>8 < 200 || r>>8 > 50 || g>>8 > 150 {
			t.Error("la foto no es la de bea")
		}
	}
	// Marcar como leído: baja el contador y lo ve la otra persona.
	noLeidos := func(n int) func() bool {
		return func() bool {
			salas, _ = c.Salas(ctx)
			i := slices.IndexFunc(salas, func(s Sala) bool { return s.ID == sala })
			return salas[i].NoLeidos == n
		}
	}
	if err := c.MarcarLeido(ctx, sala, ultimo.ID); err != nil {
		t.Fatal(err)
	}
	el.orden("leidoPor", map[string]any{"usuario": "bea", "lector": ana.Usuario, "sala": sala, "texto": antiguos[249]})
	el.orden("enviar", map[string]any{"usuario": "bea", "sala": sala, "textos": []string{"Sin leer 1", "Sin leer 2"}})
	esperar(t, "dos sin leer", noLeidos(2))
	sinLeer := contiene(todos(t, c, sala), "Sin leer 2")
	if err := c.MarcarLeido(ctx, sala, sinLeer.ID); err != nil {
		t.Fatal(err)
	}
	esperar(t, "contador a cero", noLeidos(0))
	el.orden("leidoPor", map[string]any{"usuario": "bea", "lector": ana.Usuario, "sala": sala, "texto": "Sin leer 2"})

	estado := func(sala id.RoomID, texto, quiere string) Mensaje {
		t.Helper()
		var m *Mensaje
		esperar(t, texto+": "+quiere, func() bool {
			m = contiene(ultimos(t, c, sala), texto)
			return m != nil && m.Estado == quiere
		})
		return *m
	}
	// Tienen que leerlo las otras dos sesiones: no basta con que la nuestra lo dé por enviado.
	leido := func(sala id.RoomID, texto string, cifrado bool) {
		t.Helper()
		for _, u := range []string{"ana", "bea"} {
			if r := el.orden("recibir", map[string]any{"usuario": u, "sala": sala, "texto": texto}); r.Cifrado != cifrado {
				t.Errorf("%s: cifrado=%v", texto, r.Cifrado)
			}
		}
		estado(sala, texto, EstadoEnviado)
	}
	mandar := func(sala id.RoomID, textos ...string) {
		t.Helper()
		for _, s := range textos {
			if _, err := c.Enviar(ctx, sala, s, "", nil); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Primer envío en una sala cifrada y sin red: falla antes de cifrar, porque todavía no
	// se ha podido repartir la clave de sala. Al volver la red sale solo y en orden.
	corte.poner("cortada")
	mandar(sala, "Sin clave 1", "Sin clave 2", "Sin clave 3")
	estado(sala, "Sin clave 1", EstadoPendiente)
	corte.poner("")
	for _, s := range []string{"Sin clave 1", "Sin clave 2", "Sin clave 3"} {
		leido(sala, s, true)
	}
	if o := el.orden("orden", map[string]any{"usuario": "bea", "sala": sala, "empieza": "Sin clave"}).Nombres; !slices.Equal(o, []string{"Sin clave 1", "Sin clave 2", "Sin clave 3"}) {
		t.Error("desordenados:", o)
	}
	// Con la clave ya repartida falla después de cifrar.
	corte.poner("cortada")
	mandar(sala, "Con clave de sala")
	estado(sala, "Con clave de sala", EstadoPendiente)
	corte.poner("")
	leido(sala, "Con clave de sala", true)

	// Corte en el que el servidor deja de contestar, con las conexiones abiertas: se puede
	// descartar un mensaje en pleno envío, y el siguiente sale al volver la red.
	corte.poner("muda")
	mandar(sala, "Descartado en pleno envío", "Después del descartado")
	time.Sleep(time.Second)
	antes := time.Now()
	if err := c.Descartar(ctx, estado(sala, "Descartado en pleno envío", EstadoEnviando).Txn); err != nil || time.Since(antes) > 2*time.Second {
		t.Error("descartar:", err, time.Since(antes))
	}
	time.Sleep(time.Second)
	corte.poner("")
	leido(sala, "Después del descartado", true)

	// Un mensaje que el servidor rechaza no se repite solo.
	h, _ := c.backend()
	grande := strings.Repeat("x", 70_000)
	e, err := h.SendMessage(h.Log.WithContext(ctx), abierta, event.MessageEventContent{MsgType: event.MsgText, Body: grande}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.laCola().despertar()
	estado(abierta, grande, EstadoError)
	mandar(abierta, "Después del rechazado") // no bloquea a los siguientes
	leido(abierta, "Después del rechazado", false)
	if err = c.Reintentar(ctx, e.TransactionID); err != nil {
		t.Error(err)
	}
	time.Sleep(time.Second)
	estado(abierta, grande, EstadoError)
	if err = c.Descartar(ctx, e.TransactionID); err != nil || contiene(ultimos(t, c, abierta), grande) != nil {
		t.Error("no se descartó:", err)
	}

	// Enviar: lo leen nuestra otra sesión y la otra persona, y va cifrado.
	enviar := func(sala id.RoomID, texto string) respuesta {
		t.Helper()
		m, err := c.Enviar(ctx, sala, texto, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		el.orden("recibir", map[string]any{"usuario": "ana", "sala": sala, "texto": texto})
		r := el.orden("recibir", map[string]any{"usuario": "bea", "sala": sala, "texto": texto})
		esperar(t, "confirmación del envío", func() bool {
			v := contiene(todos(t, c, sala), texto)
			return v != nil && v.Estado == "enviado" && v.Txn == m.Txn && v.Propio
		})
		return r
	}
	if r := enviar(sala, "Hola desde el escritorio\ncon dos líneas, ¿vale? 🎉"); !r.Cifrado || r.Escudo != 0 {
		t.Errorf("mensaje recibido sin cifrar o con aviso: %+v", r)
	}
	// Lo que en gomuks era una orden para enviar sin cifrar aquí es texto normal.
	if r := enviar(sala, "/unencrypted esto va cifrado"); !r.Cifrado {
		t.Error("la orden /unencrypted ha enviado sin cifrar")
	}
	if r := enviar(sala, "/me saluda <b>sin formato</b>"); !r.Cifrado {
		t.Error("sin cifrar")
	}
	if r := enviar(abierta, "Hola a todos"); r.Cifrado {
		t.Error("cifrado en una sala sin cifrar")
	}
	if _, err := c.Enviar(ctx, sala, " \n ", "", nil); err == nil {
		t.Error("aceptó un mensaje vacío")
	}

	el.orden("enviar", map[string]any{"usuario": "bea", "sala": sala, "textos": []string{"Respuesta de bea"}})
	esperar(t, "mensaje de bea", func() bool { return contiene(todos(t, c, sala), "Respuesta de bea") != nil })

	// Avisos: uno por sala, con el último texto; no avisa de la sala que se está viendo ni
	// de lo que se envía desde otra sesión propia.
	vaciar()
	mandaBea := func(sala id.RoomID, textos ...string) {
		el.orden("enviar", map[string]any{"usuario": "bea", "sala": sala, "textos": textos})
		esperar(t, "mensaje de bea", func() bool { return contiene(ultimos(t, c, sala), textos[len(textos)-1]) != nil })
	}
	mandaBea(sala, "¿Me <b>avisas</b>?")
	if a := aviso(sala); a.Titulo != "Sala cifrada" || a.Texto != "Bea García: ¿Me <b>avisas</b>?" || !a.Sonido {
		t.Errorf("aviso: %+v", a)
	}
	if err := c.MarcarLeido(ctx, sala, contiene(ultimos(t, c, sala), "¿Me <b>avisas</b>?").ID); err != nil {
		t.Fatal(err)
	}
	esperar(t, "aviso retirado", func() bool {
		d, _ := (<-avisos).(SinAviso)
		return d.Sala == sala
	})
	c.Viendo(sala)
	mandaBea(sala, "Delante")
	el.orden("enviar", map[string]any{"usuario": "ana", "sala": abierta, "textos": []string{"Desde otra sesión mía"}})
	if n := vaciar(); n != 0 {
		t.Error("avisos de más:", n)
	}
	c.Viendo("")
	// Los mensajes de bots cuentan como no leídos, pero solo avisan si lo dice la cuenta.
	bot := func(texto string) {
		el.orden("enviarBot", map[string]any{"usuario": "bea", "sala": sala, "texto": texto})
		esperar(t, "mensaje del bot", func() bool { return contiene(ultimos(t, c, sala), texto) != nil })
	}
	bot("Estado: bien")
	salas, _ = c.Salas(ctx)
	if n, i := vaciar(), slices.IndexFunc(salas, func(s Sala) bool { return s.ID == sala }); n != 0 || salas[i].NoLeidos == 0 {
		t.Error("bot sin la regla:", n, salas[i].NoLeidos)
	}
	el.orden("avisarDeBots", map[string]any{"usuario": "ana", "si": true})
	time.Sleep(2 * time.Second)
	bot("Estado: regular")
	if a := aviso(sala); a.Texto != "Bea García: Estado: regular" {
		t.Errorf("aviso del bot: %+v", a)
	}
	vaciar()

	// Tras un corte llegan juntos.
	corte.poner("cortada")
	el.orden("enviar", map[string]any{"usuario": "bea", "sala": sala, "textos": []string{"Junto 1", "Junto 2", "Junto 3"}})
	corte.poner("")
	if a := aviso(sala); a.Texto != "3 mensajes nuevos. Bea García: Junto 3" {
		t.Errorf("aviso tras el corte: %+v", a)
	}

	probarConversacion(t, c, el, corte, sala, ana.Usuario, bea.Usuario)
	probarConversacion(t, c, el, corte, abierta, ana.Usuario, bea.Usuario)
	probarBusqueda(t, c, el, sala, abierta)

	probarAdjuntos(t, c, el, sala)
	probarAdjuntos(t, c, el, abierta)

	// Enviar adjuntos: los descargan y descifran las otras dos sesiones.
	carpeta := t.TempDir()
	fichero := func(nombre string, datos []byte) string {
		ruta := filepath.Join(carpeta, nombre)
		if err := os.WriteFile(ruta, datos, 0o600); err != nil {
			t.Fatal(err)
		}
		return ruta
	}
	adjuntar := func(sala id.RoomID, rutas ...string) []Mensaje {
		t.Helper()
		c.Adjuntar(ctx, rutas)
		m, err := c.EnviarAdjuntos(ctx, sala)
		if err != nil || len(m) != len(rutas) {
			t.Fatal("adjuntar:", err, m)
		}
		return m
	}
	copias := func() int {
		f, _ := os.ReadDir(filepath.Join(dir, carpetaPendientes))
		return len(f)
	}
	fotoEnviada := jpegGirado(t, 3000, 2000, 6)
	recibido := func(sala id.RoomID, nombre, tipo string, cifrado bool) respuesta {
		t.Helper()
		var r respuesta
		for _, u := range []string{"ana", "bea"} {
			r = el.orden("archivo", map[string]any{"usuario": u, "sala": sala, "nombre": nombre})
			if r.Tipo != tipo || r.Cifrado != cifrado {
				t.Errorf("%s recibe %s: tipo %s, cifrado %v", u, nombre, r.Tipo, r.Cifrado)
			}
		}
		return r
	}
	adjuntoPropio := func(sala id.RoomID, txn, quiere string) Mensaje {
		t.Helper()
		var m Mensaje
		esperar(t, "adjunto "+quiere, func() bool {
			ms := ultimos(t, c, sala)
			i := slices.IndexFunc(ms, func(m Mensaje) bool { return m.Txn == txn })
			if i >= 0 {
				m = ms[i]
			}
			return i >= 0 && m.Estado == quiere && m.Adjunto != nil
		})
		return m
	}
	for i, sala := range []id.RoomID{sala, abierta} {
		cifrada := i == 0
		nombre := fmt.Sprintf("recibo %d.txt", i)
		contenido := []byte("contenido del recibo")
		ms := adjuntar(sala, fichero(fmt.Sprintf("foto %d.jpg", i), fotoEnviada), fichero(nombre, contenido))
		mandar(sala, fmt.Sprintf("Detrás %d", i))
		leido(sala, fmt.Sprintf("Detrás %d", i), cifrada)
		if r := recibido(sala, nombre, "m.file", cifrada); !bytes.Equal(r.Datos, contenido) {
			t.Errorf("el archivo no es igual: %q", r.Datos)
		}
		r := recibido(sala, fmt.Sprintf("foto %d.jpg", i), "m.image", cifrada)
		for _, b := range [][]byte{r.Datos, r.Mini} {
			img, _, err := image.Decode(bytes.NewReader(b))
			if err != nil || bytes.Contains(b, []byte("Exif")) {
				t.Fatal("foto enviada:", err)
			}
			comprobarGiro(t, img)
		}
		m := adjuntoPropio(sala, ms[0].Txn, EstadoEnviado)
		var guardadas int
		h, _ := c.backend()
		if err := h.DB.QueryRow(ctx, "SELECT COUNT(*) FROM charla_imagen WHERE evento = $1", m.ID).Scan(&guardadas); err != nil || guardadas != 1 {
			t.Error("no conserva la miniatura:", guardadas, err)
		}
		if b, err := c.Imagen(ctx, sala, m.ID, true); err != nil || len(b) == 0 {
			t.Error("imagen propia enviada:", err)
		}
		if o := el.orden("orden", map[string]any{"usuario": "bea", "sala": sala, "empieza": ""}).Nombres; !slices.Equal(o[len(o)-3:], []string{fmt.Sprintf("foto %d.jpg", i), nombre, fmt.Sprintf("Detrás %d", i)}) {
			t.Error("orden:", o[len(o)-3:])
		}
	}
	if copias() != 0 {
		t.Error("quedan copias de lo enviado:", copias())
	}
	if l := c.limiteSubida(ctx); l != 50<<20 {
		t.Error("límite del servidor:", l)
	}

	// Descartar en plena subida, con el servidor sin contestar.
	corte.poner("muda")
	pesado := adjuntar(sala, fichero("pesado.bin", bytes.Repeat([]byte("0123456789abcdef"), 1<<18)))[0]
	time.Sleep(time.Second)
	antes = time.Now()
	if err := c.Descartar(ctx, pesado.Txn); err != nil || time.Since(antes) > 2*time.Second || copias() != 0 {
		t.Error("descartar una subida:", err, time.Since(antes), copias())
	}
	corte.poner("")

	// Mientras se sube un archivo esperan los mensajes de su sala, no los de las demás.
	corte.poner("cortada")
	c.mu.Lock()
	c.conexion = "error"
	c.mu.Unlock()
	lento := adjuntar(sala, fichero("lento.txt", []byte("lento")))[0]
	mandar(sala, "Espera al archivo")
	mandar(abierta, "No espera")
	h, _ = c.backend()
	if e, err := c.siguiente(ctx, h, false); err != nil || e == nil || e.RoomID != abierta {
		t.Error("siguiente por enviar:", e, err)
	}
	if e, err := c.siguiente(ctx, h, true); err != nil || e == nil || e.TransactionID != lento.Txn {
		t.Error("siguiente por subir:", e, err)
	}
	if m := adjuntoPropio(sala, lento.Txn, EstadoPendiente); m.Clase != "archivo" || m.Adjunto.Nombre != "lento.txt" {
		t.Errorf("adjunto pendiente: %+v", m)
	}
	corte.poner("")
	leido(sala, "Espera al archivo", true)
	recibido(sala, "lento.txt", "m.file", true)

	// Sin red: los mensajes quedan pendientes y salen al volver a abrir.
	corte.poner("cortada")
	imagenPendiente := adjuntar(sala, fichero("pendiente.png", pngDe(t, 900, 300, color.RGBA{0, 90, 0, 255})))[0]
	mandar(sala, "Se queda cifrado")
	mandar(abierta, "Se descarta", "Se queda")
	if err := os.WriteFile(filepath.Join(dir, carpetaPendientes, "HUERFANA"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	estado(sala, "Se queda cifrado", EstadoPendiente)
	descartado := contiene(ultimos(t, c, abierta), "Se descarta").Txn
	if err := c.Descartar(ctx, descartado); err != nil || contiene(ultimos(t, c, abierta), "Se descarta") != nil {
		t.Error("no se descartó:", err)
	}

	// Cerrar y volver a abrir, aún sin red: la sesión sigue y llega lo enviado entre tanto.
	if copias, _ := os.ReadDir(filepath.Join(dir, carpetaAbiertos)); len(copias) == 0 {
		t.Error("no hay copias abiertas: la comprobación siguiente no sirve")
	}
	c.Stop()
	vaciar()
	if _, err := os.Stat(filepath.Join(dir, carpetaAbiertos)); !os.IsNotExist(err) {
		t.Error("quedan copias sin cifrar al cerrar la app")
	}
	el.orden("enviar", map[string]any{"usuario": "bea", "sala": sala, "textos": []string{"Con la app cerrada"}})
	c = nuevo()
	c.Start(ctx)
	estado(sala, "Se queda cifrado", EstadoPendiente)
	if m := adjuntoPropio(sala, imagenPendiente.Txn, EstadoPendiente); m.Clase != "imagen" {
		t.Errorf("imagen pendiente: %+v", m)
	} else if b, err := c.Imagen(ctx, sala, m.ID, true); err != nil || len(b) == 0 {
		t.Error("ver una imagen sin enviar:", err)
	}
	if copias() != 2 {
		t.Error("copias al reabrir:", copias())
	}
	corte.poner("")
	if e := c.Estado(); e.Fase != FaseLista || e.Usuario != ana.Usuario {
		t.Fatalf("al volver a abrir: %+v", e)
	}
	esperar(t, "mensaje recibido con la app cerrada", func() bool { return contiene(todos(t, c, sala), "Con la app cerrada") != nil })
	if n := vaciar(); n != 0 {
		t.Error("avisa al abrir la app de lo que ya estaba:", n)
	}
	enviar(sala, "Después de reabrir")
	leido(sala, "Se queda cifrado", true)
	recibido(sala, "pendiente.png", "m.image", true)
	leido(abierta, "Se queda", false)
	if contiene(todos(t, c, sala), "Descartado en pleno envío") != nil || contiene(todos(t, c, abierta), "Se descarta") != nil {
		t.Error("se ha enviado un mensaje descartado")
	}
	// Un mensaje enviado no se puede descartar.
	if err := c.Descartar(ctx, estado(abierta, "Se queda", EstadoEnviado).Txn); err == nil || contiene(todos(t, c, abierta), "Se queda") == nil {
		t.Error("descartó un mensaje enviado:", err)
	}

	// Lo escrito antes de cifrar la sala no sale después en claro.
	c.mu.Lock()
	c.conexion = "error" // la cola no intenta nada hasta la siguiente sincronización
	c.mu.Unlock()
	mandar(abierta, "Escrito en claro")
	adjuntoClaro := adjuntar(abierta, fichero("claro.txt", []byte("adjuntado antes de cifrar")))[0]
	el.orden("cifrarSala", map[string]any{"usuario": "ana", "sala": abierta})
	esperar(t, "sala cifrada", func() bool {
		salas, _ = c.Salas(ctx)
		return !slices.ContainsFunc(salas, func(s Sala) bool { return !s.Cifrada })
	})
	estado(abierta, "Escrito en claro", EstadoPendiente)
	c.ponerConexion("conectada")
	claro := estado(abierta, "Escrito en claro", EstadoError)
	if err := c.Reintentar(ctx, claro.Txn); err == nil || !strings.Contains(err.Error(), "se ha cifrado") {
		t.Error("reenvío en claro en una sala cifrada:", err)
	}
	adjuntoPropio(abierta, adjuntoClaro.Txn, EstadoError)
	if copias() != 1 {
		t.Error("ha subido en claro un archivo a una sala cifrada")
	}
	if err := c.Descartar(ctx, adjuntoClaro.Txn); err != nil || copias() != 0 {
		t.Error("descartar un adjunto rechazado:", err, copias())
	}
	enviar(abierta, "Ahora cifrado")
	estado(abierta, "Escrito en claro", EstadoError)

	informe := log.Report("prueba", c.Diagnostico(ctx))
	t.Log("\n" + informe)
	for _, privado := range []string{"ana", "bea", "localhost", "cifrada Sala", sala.String(), "Hola"} {
		if strings.Contains(informe, privado) {
			t.Errorf("el informe contiene %q", privado)
		}
	}
	// Textos largos: tres o cuatro letras salen por azar en un megabyte cifrado.
	h, _ = c.backend()
	c.Adjuntar(ctx, []string{fichero("bandeja.txt", []byte("sin enviar, en la bandeja"))})
	sinClaro(t, dir, "Mensaje antiguo", "contenido del recibo", "en la bandeja", "Bea García", "\x89PNG\r\n\x1a\n", ana.Usuario, servidor, h.Account.AccessToken)

	if err := c.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if e := c.Estado(); e.Fase != FaseInicio || e.Aviso != "" {
		t.Errorf("tras cerrar sesión: %+v", e)
	}
	if restos, _ := os.ReadDir(dir); len(restos) != 0 || claves.k != nil {
		t.Errorf("quedan datos tras cerrar sesión: %v", restos)
	}
	if n := el.orden("dispositivos", map[string]any{"usuario": "ana"}).Nombres; slices.Contains(n, "Charla Desktop") {
		t.Error("el dispositivo sigue en la cuenta")
	}
}

// sinClaro comprueba que ningún fichero de la app contiene los textos dados.
func sinClaro(t *testing.T, dir string, textos ...string) {
	t.Helper()
	n := 0
	err := filepath.WalkDir(dir, func(ruta string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		n++
		datos, err := os.ReadFile(ruta)
		for _, s := range textos {
			if strings.Contains(string(datos), s) {
				t.Errorf("%s contiene %q en claro", e.Name(), s)
			}
		}
		return err
	})
	if err != nil || n < 2 {
		t.Fatal("ficheros que comprobar:", n, err)
	}
}

// probarAdjuntos comprueba imágenes y archivos enviados por otra persona.
func probarAdjuntos(t *testing.T, c *Client, el *element, sala id.RoomID) {
	t.Helper()
	ctx := t.Context()
	recibir := func(args map[string]any) Mensaje {
		t.Helper()
		args["usuario"], args["sala"] = "bea", sala
		el.orden("adjuntar", args)
		var r Mensaje
		esperar(t, fmt.Sprint("adjunto ", args["nombre"]), func() bool {
			ms := todos(t, c, sala)
			r = ms[len(ms)-1]
			return r.Adjunto != nil && r.Adjunto.Tam == int64(len(args["datos"].([]byte)))
		})
		return r
	}
	pedir := func(m Mensaje, grande string) (*httptest.ResponseRecorder, image.Image) {
		w := httptest.NewRecorder()
		q := url.Values{"sala": {sala.String()}, "evento": {m.ID.String()}, "grande": {grande}}
		c.ServeHTTP(w, httptest.NewRequest(http.MethodGet, RutaImagen+"?"+q.Encode(), nil))
		img, _, _ := image.Decode(w.Body)
		return w, img
	}

	// Foto apaisada que la cámara marcó para girar: roja arriba, azul abajo.
	foto := jpegGirado(t, 1600, 1200, 6)
	m := recibir(map[string]any{
		"tipo": "m.image", "nombre": "foto.jpg", "pie": "En la playa", "mime": "image/jpeg", "datos": foto,
		"info": map[string]any{"w": 1200, "h": 1600},
	})
	if m.Clase != "imagen" || m.Texto != "En la playa" || m.Adjunto.Nombre != "foto.jpg" || m.Adjunto.Ancho != 1200 || m.Adjunto.Alto != 1600 {
		t.Errorf("imagen: %+v %+v", m, m.Adjunto)
	}
	for _, v := range []struct {
		grande      string
		ancho, alto int
	}{{"0", 540, 720}, {"0", 540, 720}, {"1", 1200, 1600}} {
		w, img := pedir(m, v.grande)
		if img == nil || w.Header().Get("Content-Type") != "image/jpeg" || img.Bounds().Dx() != v.ancho || img.Bounds().Dy() != v.alto {
			t.Fatalf("imagen %+v: %d %v", v, w.Code, w.Header())
		}
		comprobarGiro(t, img)
	}
	// Lo que no es una imagen no llega a la ventana, diga lo que diga el mensaje.
	m = recibir(map[string]any{"tipo": "m.image", "nombre": "dibujo.png", "mime": "image/png", "datos": []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")})
	if w, _ := pedir(m, "0"); w.Code != http.StatusUnsupportedMediaType {
		t.Error("SVG disfrazado:", w.Code)
	}

	// Un mensaje borrado deja de dar la imagen, aunque la miniatura ya estuviera guardada.
	m = recibir(map[string]any{"tipo": "m.image", "nombre": "borrada.jpg", "mime": "image/jpeg", "datos": jpegGirado(t, 400, 300, 1)})
	if w, _ := pedir(m, "0"); w.Code != http.StatusOK {
		t.Error("imagen antes de borrarla:", w.Code)
	}
	el.orden("borrarUltimo", map[string]any{"usuario": "bea", "sala": sala})
	esperar(t, "mensaje borrado", func() bool {
		ms := todos(t, c, sala)
		return ms[len(ms)-1].Clase == "eliminado" && ms[len(ms)-1].Adjunto == nil
	})
	if w, _ := pedir(m, "0"); w.Code == http.StatusOK {
		t.Error("la imagen borrada sigue disponible")
	}

	pdf := bytes.Repeat([]byte("%PDF inventado\n"), 200_000)
	m = recibir(map[string]any{"tipo": "m.file", "nombre": "../../recibo: enero.pdf", "mime": "application/pdf", "datos": pdf})
	if m.Clase != "archivo" || m.Texto != "" || m.Adjunto.Nombre != "recibo_ enero.pdf" || !m.Adjunto.Abrible {
		t.Errorf("archivo: %+v %+v", m, m.Adjunto)
	}
	destino := filepath.Join(t.TempDir(), "guardado.pdf")
	if err := c.GuardarAdjunto(ctx, sala, m.ID, destino); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(destino); !bytes.Equal(b, pdf) {
		t.Error("el archivo guardado no es igual")
	}
	ruta, err := c.CopiaParaAbrir(ctx, sala, m.ID)
	if err != nil || filepath.Base(ruta) != "recibo_ enero.pdf" {
		t.Fatal("copia para abrir:", ruta, err)
	}
	if b, _ := os.ReadFile(ruta); !bytes.Equal(b, pdf) {
		t.Error("la copia no es igual")
	}

	m = recibir(map[string]any{"tipo": "m.file", "nombre": "factura.pdf\u202e.exe", "mime": "application/pdf", "datos": []byte("MZ")})
	if m.Adjunto.Nombre != "factura.pdf.exe" || m.Adjunto.Abrible {
		t.Errorf("programa: %+v", m.Adjunto)
	}
	if _, err = c.CopiaParaAbrir(ctx, sala, m.ID); err == nil {
		t.Error("ha abierto un programa")
	}

	// Un archivo cifrado que no cuadra con su huella no se guarda.
	if el.orden("recibir", map[string]any{"usuario": "ana", "sala": sala, "texto": "En la playa"}).Cifrado {
		m = recibir(map[string]any{"tipo": "m.file", "nombre": "roto.txt", "mime": "text/plain", "datos": []byte("uno dos tres"), "romper": true})
		dir := t.TempDir()
		if err = c.GuardarAdjunto(ctx, sala, m.ID, filepath.Join(dir, "roto.txt")); err == nil {
			t.Error("ha guardado un archivo alterado")
		}
		if restos, _ := os.ReadDir(dir); len(restos) != 0 {
			t.Error("quedan restos de un archivo alterado")
		}
	}
}
