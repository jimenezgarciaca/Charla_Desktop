package store

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const marca = "texto-reconocible-de-prueba"

func clave(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, KeySize)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	return k
}

// Nada de lo guardado, incluido el índice de búsqueda, aparece en claro en disco.
func TestCifradoEnDisco(t *testing.T) {
	ruta := filepath.Join(t.TempDir(), "con espacio #1 ñ", "charla.db")
	k := clave(t)
	db, err := Open(ruta, k)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, q := range []string{
		"CREATE TABLE m (cuerpo TEXT)",
		"CREATE VIRTUAL TABLE f USING fts5 (cuerpo, tokenize='unicode61 remove_diacritics 2')",
		"INSERT INTO m VALUES ('" + marca + "')",
		"INSERT INTO f VALUES ('canción " + marca + "')",
	} {
		if _, err = db.Exec(ctx, q); err != nil {
			t.Fatal(q, err)
		}
	}
	var n int
	if err = db.QueryRow(ctx, "SELECT count(*) FROM f WHERE f MATCH 'cancion'").Scan(&n); err != nil || n != 1 {
		t.Fatal("búsqueda sin tildes:", n, err)
	}
	// Con la base abierta: también se mira el WAL.
	comprobar(t, filepath.Dir(ruta))
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	comprobar(t, filepath.Dir(ruta))

	if db, err = Open(ruta, k); err != nil {
		t.Fatal("reabrir:", err)
	}
	defer db.Close()
	var s string
	if err = db.QueryRow(ctx, "SELECT cuerpo FROM m").Scan(&s); err != nil || s != marca {
		t.Fatal(s, err)
	}
}

func comprobar(t *testing.T, dir string) {
	t.Helper()
	entradas, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, e := range entradas {
		datos, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			// En Windows el fichero -shm está bloqueado mientras la base está abierta.
			if filepath.Ext(e.Name()) == ".db-shm" {
				continue
			}
			t.Fatal(err)
		}
		total += len(datos)
		for _, s := range []string{"SQLite format 3", marca, "canción", "CREATE TABLE"} {
			if bytes.Contains(datos, []byte(s)) {
				t.Errorf("%s contiene %q en claro", e.Name(), s)
			}
		}
	}
	if total == 0 {
		t.Error("no hay datos en disco que comprobar")
	}
}

func TestClaveIncorrecta(t *testing.T) {
	ruta := filepath.Join(t.TempDir(), "charla.db")
	db, err := Open(ruta, clave(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(t.Context(), "CREATE TABLE m (cuerpo TEXT)"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if _, err = Open(ruta, clave(t)); !errors.Is(err, ErrWrongKey) {
		t.Fatal("con otra clave se esperaba ErrWrongKey:", err)
	}
	if _, err = Open(ruta, []byte("corta")); err == nil {
		t.Fatal("aceptó una clave corta")
	}
}
