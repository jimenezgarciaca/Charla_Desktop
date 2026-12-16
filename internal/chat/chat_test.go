package chat

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/diag"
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
