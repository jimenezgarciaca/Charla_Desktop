// Package secret guarda en el llavero del sistema la clave que protege los datos
// locales: Secret Service en Linux y Administrador de credenciales en Windows.
package secret

import (
	"crypto/rand"
	"encoding/base64"
	"errors"

	"github.com/zalando/go-keyring"
)

const (
	service = "io.github.jimenezgarciaca.charla-desktop"
	account = "datos-locales"
	size    = 32
)

// ErrMissing indica que el llavero funciona pero no tiene la clave.
var ErrMissing = errors.New("la clave de los datos locales no está en el llavero")

// Keys son las dos claves, independientes y aleatorias.
type Keys struct {
	Database []byte // cifra la base de datos completa
	Pickle   []byte // cifra además las claves de Matrix dentro de ella
}

// Store es el sitio donde se guardan. En las pruebas se sustituye.
type Store interface {
	Load() (Keys, error)
	Create() (Keys, error)
	Delete() error
}

// Keyring es el llavero del sistema.
type Keyring struct{}

// Load lee las claves. Devuelve ErrMissing si no están.
func (Keyring) Load() (Keys, error) {
	s, err := keyring.Get(service, account)
	if errors.Is(err, keyring.ErrNotFound) {
		return Keys{}, ErrMissing
	} else if err != nil {
		return Keys{}, errors.New("el llavero del sistema no responde")
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(raw) != 2*size {
		return Keys{}, ErrMissing
	}
	return Keys{Database: raw[:size], Pickle: raw[size:]}, nil
}

// Create genera claves nuevas y las guarda. Las relee para no dejar datos cifrados
// con una clave que el llavero no ha guardado.
func (k Keyring) Create() (Keys, error) {
	raw := make([]byte, 2*size)
	if _, err := rand.Read(raw); err != nil {
		return Keys{}, err
	}
	if err := keyring.Set(service, account, base64.StdEncoding.EncodeToString(raw)); err != nil {
		return Keys{}, errors.New("el llavero del sistema no permite guardar la clave")
	}
	return k.Load()
}

// Delete borra las claves. No es un error que no estuvieran.
func (Keyring) Delete() error {
	if err := keyring.Delete(service, account); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return errors.New("no se pudo borrar la clave del llavero")
	}
	return nil
}
