//go:build !windows

package chat

import (
	"errors"
	"os/exec"
	"time"
)

func marcarDescargado(string) {}

// AbrirFichero abre un fichero con la aplicación predeterminada.
func AbrirFichero(ruta string) error {
	cmd := exec.Command("xdg-open", ruta)
	fallo := errors.New("no hay ninguna aplicación para abrirlo: guárdalo")
	if cmd.Start() != nil {
		return fallo
	}
	fin := make(chan error, 1)
	go func() { fin <- cmd.Wait() }()
	// xdg-open puede quedarse esperando a la aplicación: si en un rato no ha fallado, va bien.
	select {
	case err := <-fin:
		if err != nil {
			return fallo
		}
	case <-time.After(3 * time.Second):
	}
	return nil
}
