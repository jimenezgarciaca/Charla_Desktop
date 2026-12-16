package chat

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// marcarDescargado hace que Windows trate el fichero como llegado de internet: avisa
// antes de ejecutarlo y Office lo abre en vista protegida.
func marcarDescargado(ruta string) {
	_ = os.WriteFile(ruta+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o600)
}

// AbrirFichero abre un fichero con la aplicación predeterminada.
func AbrirFichero(ruta string) error {
	verbo, _ := windows.UTF16PtrFromString("open")
	p, err := windows.UTF16PtrFromString(ruta)
	if err == nil {
		err = windows.ShellExecute(0, verbo, p, nil, nil, windows.SW_SHOWNORMAL)
	}
	if err != nil {
		return errors.New("no hay ninguna aplicación para abrirlo: guárdalo")
	}
	return nil
}
