package database_test

import (
	"crypto/rand"
	"path/filepath"
	"testing"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/database"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/store"
)

// Una clave que no estaba en la copia se vuelve a buscar, sin repetir la petición a
// otros dispositivos.
func TestReintentarCopiaDeClaves(t *testing.T) {
	k := make([]byte, store.KeySize)
	_, _ = rand.Read(k)
	raw, err := store.Open(filepath.Join(t.TempDir(), "x.db"), k)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	ctx := t.Context()
	raw.Owner, raw.IgnoreForeignTables = "hicli", true
	db := database.New(raw)
	if err = db.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	if err = db.Room.CreateRow(ctx, "!s:example.com"); err != nil {
		t.Fatal(err)
	}
	if err = db.SessionRequest.Put(ctx, &database.SessionRequest{
		RoomID: "!s:example.com", SessionID: "x", Sender: "@ana:example.com", BackupChecked: true, RequestSent: true,
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := db.SessionRequest.Next(ctx, 5); err != nil || len(n) != 0 {
		t.Fatal("no debería haber pendientes:", n, err)
	}
	if err = db.SessionRequest.RetryBackup(ctx); err != nil {
		t.Fatal(err)
	}
	n, err := db.SessionRequest.Next(ctx, 5)
	if err != nil || len(n) != 1 || n[0].BackupChecked || !n[0].RequestSent {
		t.Fatalf("pendientes: %+v %v", n, err)
	}
}
