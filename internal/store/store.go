// Package store abre la base de datos cifrada de Charla.
package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/mattn/go-sqlite3"
	"go.mau.fi/util/dbutil"
)

// KeySize es el tamaño de la clave de la base de datos, en bytes.
const KeySize = 32

// ErrNotEncrypted indica que el binario se ha enlazado con un SQLite sin cifrado.
var ErrNotEncrypted = errors.New("la base de datos no se puede cifrar con este binario")

// ErrWrongKey indica que la clave no es la de esa base de datos, o que está dañada.
var ErrWrongKey = errors.New("la clave no abre la base de datos")

// Open abre (o crea) la base de datos con la clave dada. La clave se aplica en
// cada conexión antes de tocar el fichero. Si el SQLite enlazado no cifra, falla
// en lugar de escribir en claro.
func Open(path string, key []byte) (*dbutil.Database, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("clave de %d bytes, se esperaban %d", len(key), KeySize)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// Se crea antes para que nazca con permisos solo para el usuario.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	_ = f.Close()

	conn, err := newConnector(path, key)
	if err != nil {
		return nil, err
	}
	raw := sql.OpenDB(conn)
	raw.SetMaxOpenConns(5)
	raw.SetMaxIdleConns(2)
	if err = raw.Ping(); err != nil {
		_ = raw.Close()
		return nil, err
	}
	db, err := dbutil.NewWithDB(raw, "sqlite3")
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	return db, nil
}

// connector crea cada conexión con la clave. Va en la dirección de apertura y no
// en un PRAGMA posterior porque go-sqlite3 ejecuta instrucciones propias que ya leen
// el fichero. No se registra un controlador global para que esa dirección no quede a
// la vista, y sus errores no se envuelven.
type connector struct {
	dsn string
}

func newConnector(path string, key []byte) (*connector, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/… pasa a file:///C:/…
	}
	q := url.Values{
		"_txlock": {"immediate"},
		"cipher":  {"chacha20"},
		// "raw:" usa la clave tal cual: es aleatoria, no necesita derivación.
		"key": {"raw:" + hex.EncodeToString(key)},
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: q.Encode()}
	return &connector{dsn: u.String()}, nil
}

func (c *connector) Driver() driver.Driver { return &sqlite3.SQLiteDriver{} }

func (c *connector) Connect(context.Context) (driver.Conn, error) {
	conn, err := (&sqlite3.SQLiteDriver{ConnectHook: setup}).Open(c.dsn)
	var sqliteErr sqlite3.Error
	if errors.Is(err, ErrNotEncrypted) {
		return nil, ErrNotEncrypted
	} else if errors.As(err, &sqliteErr) {
		if sqliteErr.Code == sqlite3.ErrNotADB {
			return nil, ErrWrongKey
		}
		return nil, sqliteErr.Code
	} else if err != nil {
		return nil, errors.New("no se pudo abrir la base de datos")
	}
	return conn, nil
}

func setup(conn *sqlite3.SQLiteConn) error {
	// Un SQLite normal no conoce "PRAGMA cipher" y no devuelve nada.
	if cipher, err := pragma(conn, "PRAGMA cipher"); err != nil {
		return err
	} else if cipher != "chacha20" {
		return ErrNotEncrypted
	}
	for _, stmt := range []string{
		"PRAGMA busy_timeout = 5000",
		"PRAGMA journal_mode = WAL",
		"PRAGMA foreign_keys = ON",
		"PRAGMA synchronous = NORMAL",
	} {
		if _, err := conn.Exec(stmt, nil); err != nil {
			return err
		}
	}
	return nil
}

func pragma(conn *sqlite3.SQLiteConn, query string) (string, error) {
	rows, err := conn.Query(query, nil)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	if len(rows.Columns()) == 0 {
		return "", nil
	}
	dest := make([]driver.Value, len(rows.Columns()))
	if err = rows.Next(dest); errors.Is(err, io.EOF) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	switch v := dest[0].(type) {
	case string:
		return v, nil
	case []byte:
		return string(v), nil
	}
	return fmt.Sprint(dest[0]), nil
}
