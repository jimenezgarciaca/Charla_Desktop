package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/diag"
)

func TestCopiaEnWindows(t *testing.T) {
	dir := t.TempDir()
	ruta := filepath.Join(dir, carpetaAbiertos, "1", "año.pdf")
	if err := os.MkdirAll(filepath.Dir(ruta), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ruta, []byte("%PDF"), 0o600); err != nil {
		t.Fatal(err)
	}
	marcarDescargado(ruta)
	if b, err := os.ReadFile(ruta + ":Zone.Identifier"); err != nil || !strings.Contains(string(b), "ZoneId=3") {
		t.Error("sin marca de descargado:", err)
	}
	if b, _ := os.ReadFile(ruta); string(b) != "%PDF" {
		t.Error("la marca ha cambiado el contenido")
	}
	// Las copias son de solo lectura y aun así se borran.
	if err := os.Chmod(ruta, 0o400); err != nil {
		t.Fatal(err)
	}
	New(dir, nil, &diag.Log{}, nil).vaciarAbiertos()
	if _, err := os.Stat(filepath.Join(dir, carpetaAbiertos)); !os.IsNotExist(err) {
		t.Error("no se ha borrado la copia:", err)
	}
}
