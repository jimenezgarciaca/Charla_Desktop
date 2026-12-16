package avisos

import (
	"strings"
	"testing"
)

func TestLimpiar(t *testing.T) {
	for entra, sale := range map[string]string{
		"hola\n\tmundo  ":             "hola mundo",
		"ñandú 👩‍🚀":                   "ñandú 👩‍🚀",
		"a\u202eb\x00c\x1b[31m\ufeff": "abc[31m",
		strings.Repeat("ñ", 30):       strings.Repeat("ñ", 19) + "…",
		"":                            "",
	} {
		if r := limpiar(entra, 20); r != sale {
			t.Errorf("%q: %q, se esperaba %q", entra, r, sale)
		}
	}
}
