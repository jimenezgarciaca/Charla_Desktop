// Package avisos muestra avisos del sistema y dice cuál se ha pulsado.
//
// Los títulos y los textos los eligen otras personas: aquí se limpian y cada sistema los
// escapa, para que un mensaje no pueda añadir formato, enlaces ni botones al aviso.
package avisos

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Nombre es como aparece la app en los avisos.
const Nombre = "Charla Desktop"

const (
	maxTitulo = 80
	maxTexto  = 240
)

// Aviso es lo que se muestra de una sala.
type Aviso struct {
	Sala   string // se devuelve al pulsar
	Titulo string
	Texto  string
	Sonido bool
}

// limpiar deja un texto en una línea, sin caracteres de control ni de los que cambian el
// sentido de la escritura, y de n caracteres como mucho.
func limpiar(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case r == '\u200d': // une emojis
			return r
		case r == utf8.RuneError, unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > n {
		s = strings.TrimRight(string([]rune(s)[:n-1]), " \u200d") + "…"
	}
	return s
}
