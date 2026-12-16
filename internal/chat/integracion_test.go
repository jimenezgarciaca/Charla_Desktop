package chat

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
	Cifrado      bool
	Escudo       int
	Verificado   bool
	Nombres      []string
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
		if !p.HayMas || p.Siguiente == antes {
			return r
		}
		antes = p.Siguiente
	}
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
	el := nuevoElement(t)
	ana := el.orden("entrar", map[string]any{"usuario": "ana", "principal": true})
	bea := el.orden("entrar", map[string]any{"usuario": "bea"})
	sala := el.orden("crearSala", map[string]any{"usuario": "ana", "invitar": bea.Usuario, "nombre": "Sala cifrada", "cifrada": true}).Sala
	abierta := el.orden("crearSala", map[string]any{"usuario": "ana", "invitar": bea.Usuario, "nombre": "Sala abierta"}).Sala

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
	nuevo := func() *Client { return New(dir, claves, &log, func(string, any) {}) }
	c := nuevo()
	c.Start(ctx)
	if f := c.Estado().Fase; f != FaseInicio {
		t.Fatal("fase inicial:", f)
	}
	if err := c.Login(ctx, servidor, "ana", "otra"); err == nil || !strings.Contains(err.Error(), "incorrectos") {
		t.Fatal("contraseña incorrecta:", err)
	}
	if _, err := os.Stat(filepath.Join(dir, fichero)); !os.IsNotExist(err) {
		t.Fatal("quedan datos tras un inicio fallido")
	}
	if err := c.Login(ctx, servidor, "ana", "clave-ana"); err != nil {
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

	// Enviar: lo leen nuestra otra sesión y la otra persona, y va cifrado.
	enviar := func(sala id.RoomID, texto string) respuesta {
		t.Helper()
		m, err := c.Enviar(ctx, sala, texto)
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
	if _, err := c.Enviar(ctx, sala, " \n "); err == nil {
		t.Error("aceptó un mensaje vacío")
	}

	el.orden("enviar", map[string]any{"usuario": "bea", "sala": sala, "textos": []string{"Respuesta de bea"}})
	esperar(t, "mensaje de bea", func() bool { return contiene(todos(t, c, sala), "Respuesta de bea") != nil })

	// Cerrar y volver a abrir: la sesión sigue y llega lo enviado entre tanto.
	c.Stop()
	el.orden("enviar", map[string]any{"usuario": "bea", "sala": sala, "textos": []string{"Con la app cerrada"}})
	c = nuevo()
	c.Start(ctx)
	if e := c.Estado(); e.Fase != FaseLista || e.Usuario != ana.Usuario {
		t.Fatalf("al volver a abrir: %+v", e)
	}
	esperar(t, "mensaje recibido con la app cerrada", func() bool { return contiene(todos(t, c, sala), "Con la app cerrada") != nil })
	enviar(sala, "Después de reabrir")

	informe := log.Report("prueba", c.Diagnostico(ctx))
	t.Log("\n" + informe)
	for _, privado := range []string{"ana", "bea", "localhost", "cifrada Sala", sala.String(), "Hola"} {
		if strings.Contains(informe, privado) {
			t.Errorf("el informe contiene %q", privado)
		}
	}
	sinClaro(t, dir, "Mensaje antiguo", "ñandú", ana.Usuario, servidor, "syt_")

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
	entradas, err := os.ReadDir(dir)
	if err != nil || len(entradas) == 0 {
		t.Fatal("sin ficheros que comprobar:", err)
	}
	for _, e := range entradas {
		datos, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range textos {
			if strings.Contains(string(datos), s) {
				t.Errorf("%s contiene %q en claro", e.Name(), s)
			}
		}
	}
}
