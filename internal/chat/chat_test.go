package chat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"maunium.net/go/mautrix"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/diag"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli"
)

func TestNormalizarServidor(t *testing.T) {
	for entrada, quiere := range map[string]string{
		"example.com":                      "https://example.com",
		" https://matrix.example.com/ ":    "https://matrix.example.com",
		"https://matrix.example.com:8448/": "https://matrix.example.com:8448",
		"@ana:example.com":                 "https://example.com",
		"https://u:c@example.com/ruta?x=1": "https://example.com",
		"http://example.com":               "",
		"ftp://example.com":                "",
		"":                                 "",
		"dos palabras":                     "",
	} {
		if tiene, err := normalizarServidor(entrada); tiene != quiere || (err == nil) != (quiere != "") {
			t.Errorf("%q: %q, %v", entrada, tiene, err)
		}
	}
}

// Con datos guardados y sin clave, la app se bloquea y no borra nada por su cuenta.
func TestSinClaveEnElLlavero(t *testing.T) {
	dir := t.TempDir()
	ruta := filepath.Join(dir, fichero)
	if err := os.WriteFile(ruta, []byte("datos"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := New(dir, &memoria{}, &diag.Log{}, func(string, any) {})
	c.Start(t.Context())
	if f := c.Estado().Fase; f != FaseBloqueada {
		t.Fatal("fase:", f)
	}
	if err := c.Login(t.Context(), "example.com", "ana", "x"); err == nil {
		t.Fatal("permitió iniciar sesión encima de datos bloqueados")
	}
	if _, err := os.Stat(ruta); err != nil {
		t.Fatal("borró los datos:", err)
	}
	c.BorrarDatos()
	if _, err := os.Stat(ruta); !os.IsNotExist(err) {
		t.Fatal("no borró los datos al pedirlo")
	}
	if f := c.Estado().Fase; f != FaseInicio {
		t.Fatal("fase tras borrar:", f)
	}
}

// Una página vacía con historial pendiente no corta la carga.
func TestSaltarPaginasVacias(t *testing.T) {
	m := []Mensaje{{Texto: "hola"}}
	for nombre, caso := range map[string]struct {
		paginas  []Pagina
		llamadas int
		mensajes int
		hayMas   bool
	}{
		"con mensajes":          {[]Pagina{{Mensajes: m, Siguiente: -5, HayMas: true}}, 1, 1, true},
		"vacía y luego llena":   {[]Pagina{{HayMas: true}, {Siguiente: -3, HayMas: true}, {Mensajes: m, Siguiente: -9, HayMas: true}}, 3, 1, true},
		"vacía y final de sala": {[]Pagina{{HayMas: true}, {HayMas: false}}, 2, 0, false},
		"siempre vacía":         {make([]Pagina, 0), maxPaginas, 0, true},
	} {
		n, posiciones := 0, []int64{}
		p, err := saltarVacias(7, func(antes int64) (*Pagina, error) {
			posiciones = append(posiciones, antes)
			n++
			if n > len(caso.paginas) {
				return &Pagina{HayMas: true, Siguiente: antes}, nil
			}
			r := caso.paginas[n-1]
			if r.Siguiente == 0 {
				r.Siguiente = antes
			}
			return &r, nil
		})
		if err != nil || n != caso.llamadas || len(p.Mensajes) != caso.mensajes || p.HayMas != caso.hayMas {
			t.Errorf("%s: %d llamadas, %+v, %v", nombre, n, p, err)
		}
		if nombre == "vacía y luego llena" && (posiciones[1] != 7 || posiciones[2] != -3) {
			t.Errorf("posiciones: %v", posiciones)
		}
	}
}

func TestEnlaceSeguro(t *testing.T) {
	for _, bueno := range []string{"https://example.com/carta?x=1#y", "https://example.com:8443/a", "mailto:ana@example.com"} {
		if s, err := EnlaceSeguro(bueno); err != nil || s != bueno {
			t.Errorf("%s: %s %v", bueno, s, err)
		}
	}
	for _, malo := range []string{"http://example.com", "file:///etc/passwd", "javascript:alert(1)", "https://", "https:///x",
		"https://banco.example@otro.example/", "ms-settings:", "https://example.com\x00", "",
		"mailto:", "mailto:ana@example.com,bea@example.com", "mailto:ana@example.com bea"} {
		if s, err := EnlaceSeguro(malo); err == nil {
			t.Errorf("aceptó %q como %q", malo, s)
		}
	}
}

// Un enlace de correo no puede traer el asunto, el texto ni un adjunto puestos.
func TestEnlaceDeCorreoSinAnadidos(t *testing.T) {
	if s, err := EnlaceSeguro("mailto:ana@example.com?attach=/etc/passwd&body=x"); err != nil || s != "mailto:ana@example.com" {
		t.Errorf("%q %v", s, err)
	}
}

func TestNormalizarAvatar(t *testing.T) {
	// Foto apaisada: izquierda roja, centro verde, derecha roja. Queda el centro.
	orig := image.NewRGBA(image.Rect(0, 0, 600, 200))
	for y := range 200 {
		for x := range 600 {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 200 && x < 400 {
				c = color.RGBA{0, 255, 0, 255}
			}
			orig.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, orig, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	datos, err := normalizarAvatar(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	res, err := png.Decode(bytes.NewReader(datos))
	if err != nil || res.Bounds().Dx() != ladoAvatar || res.Bounds().Dy() != ladoAvatar {
		t.Fatal(err, res.Bounds())
	}
	if r, g, _, _ := res.At(48, 48).RGBA(); r>>8 > 30 || g>>8 < 220 {
		t.Error("no conserva el centro de la foto")
	}
	gigante := image.NewGray(image.Rect(0, 0, 8000, 3000))
	b.Reset()
	if err = png.Encode(&b, gigante); err != nil {
		t.Fatal(err)
	}
	for nombre, malo := range map[string][]byte{
		"svg":     []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>1</script></svg>`),
		"vacía":   nil,
		"cortada": datos[:40],
		"gigante": b.Bytes(),
	} {
		if _, err = normalizarAvatar(malo); err == nil {
			t.Error("aceptó una foto", nombre)
		}
	}
}

// La ventana solo puede pedir fotos por esta vía.
func TestServirAvatares(t *testing.T) {
	c := New(t.TempDir(), &memoria{}, &diag.Log{}, func(string, any) {})
	for _, ruta := range []string{"/", "/avatar/", "/avatar/example.com", "/avatar/example.com/a/b", "/avatar//x", "/charla.db", "/avatar/../charla.db"} {
		for _, metodo := range []string{http.MethodGet, http.MethodPost} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(metodo, "/", nil)
			r.URL.Path = ruta
			c.ServeHTTP(w, r)
			if w.Code != http.StatusNotFound {
				t.Errorf("%s %s: %d", metodo, ruta, w.Code)
			}
		}
	}
}

func TestTemporal(t *testing.T) {
	respuesta := func(n int) error {
		return fmt.Errorf("failed to send event: %w", mautrix.HTTPError{Response: &http.Response{StatusCode: n}})
	}
	for _, v := range []struct {
		err error
		si  bool
	}{
		{fmt.Errorf("failed to encrypt: %w", mautrix.HTTPError{WrappedError: io.EOF}), true},
		{context.DeadlineExceeded, true},
		{respuesta(200), true},
		{respuesta(429), true},
		{respuesta(502), true},
		{respuesta(403), false},
		{respuesta(413), false},
		{hicli.ErrRoomNowEncrypted, false},
		{errors.New("otro"), false},
	} {
		if temporal(v.err) != v.si {
			t.Errorf("%v: %v", v.err, !v.si)
		}
	}
}
