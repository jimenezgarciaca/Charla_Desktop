package diag

import (
	"io"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func TestInformeSinDatosPersonales(t *testing.T) {
	var l Log
	z := zerolog.New(io.Discard).Hook(&l)
	z.Error().Str("room_id", "!secreta:example.com").Str("body", "hola").Msg("Failed to decrypt event")
	z.Error().Msg("Post https://matrix.example.com:8448/x: dial 192.0.2.7:443 for @ana:example.com in !abc:example.com $evento123 chat.example.com")
	z.Info().Msg("no debe salir")
	s := l.Report("Charla Desktop dev", [][2]string{{"Salas", "3"}})
	for _, malo := range []string{"example", "secreta", "hola", "192.0.2", "ana", "evento123", "no debe salir"} {
		if strings.Contains(s, malo) {
			t.Errorf("el informe contiene %q:\n%s", malo, s)
		}
	}
	for _, bueno := range []string{"Failed to decrypt event", "Salas: 3", "×1"} {
		if !strings.Contains(s, bueno) {
			t.Errorf("falta %q:\n%s", bueno, s)
		}
	}
}
