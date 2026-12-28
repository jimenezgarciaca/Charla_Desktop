package main

import (
	"regexp"
	"testing"
)

// Un identificador repetido hace que app.js cambie el elemento que no es. Uno que falta la
// deja sin arrancar.
func TestIdentificadoresDeLaInterfaz(t *testing.T) {
	pagina, err := assets.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	codigo, err := assets.ReadFile("frontend/dist/app.js")
	if err != nil {
		t.Fatal(err)
	}
	hay := map[string]bool{}
	for _, m := range regexp.MustCompile(`\sid="([^"]+)"`).FindAllSubmatch(pagina, -1) {
		if hay[string(m[1])] {
			t.Errorf("identificador repetido: %s", m[1])
		}
		hay[string(m[1])] = true
	}
	for _, m := range regexp.MustCompile(`\$\("([^"]+)"\)`).FindAllSubmatch(codigo, -1) {
		if !hay[string(m[1])] {
			t.Errorf("app.js usa %s, que no está en la página", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`#i-[a-z]+`).FindAll(append(pagina, codigo...), -1) {
		if !hay[string(m[1:])] {
			t.Errorf("falta el icono %s", m)
		}
	}
}
