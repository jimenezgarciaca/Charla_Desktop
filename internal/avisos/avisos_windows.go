package avisos

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"git.sr.ht/~jackmordaunt/go-toast/v2/wintoast"
	"golang.org/x/sys/windows/registry"
)

const (
	aplicacion = "io.github.jimenezgarciaca.charla-desktop"
	// activador identifica ante Windows a quien atiende las pulsaciones. Es fijo.
	activador = "{7BA62DC2-EADC-416B-85C4-428B726884C6}"
)

// Sistema muestra los avisos por la API de Windows.
type Sistema struct{ pedidos chan pedido }

type pedido struct {
	xml   string
	error chan error
}

// Abrir registra la app para el usuario actual, que es lo que pide Windows a un programa
// sin instalador. pulsado recibe la sala del aviso elegido.
func Abrir(icono []byte, dir string, pulsado func(sala string)) (*Sistema, error) {
	if err := registrar(icono, dir); err != nil {
		return nil, fmt.Errorf("registrar los avisos: %w", err)
	}
	// Los valores ya están escritos; esto fija el activador.
	if err := wintoast.SetAppData(wintoast.AppData{AppID: aplicacion, GUID: activador}); err != nil {
		return nil, err
	}
	wintoast.SetActivationCallback(func(_, sala string, _ []wintoast.UserData) {
		if sala != "" {
			go pulsado(sala)
		}
	})
	s := &Sistema{pedidos: make(chan pedido)}
	go s.atender()
	return s, nil
}

func registrar(icono []byte, dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	imagen := filepath.Join(dir, "icono.png")
	if err := os.WriteFile(imagen, icono, 0o600); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// Se escriben siempre: el programa puede haber cambiado de carpeta.
	for _, v := range [][3]string{
		{`Software\Classes\AppUserModelId\` + aplicacion, "DisplayName", Nombre},
		{`Software\Classes\AppUserModelId\` + aplicacion, "IconUri", imagen},
		{`Software\Classes\AppUserModelId\` + aplicacion, "CustomActivator", activador},
		// Lo que abre Windows al pulsar un aviso con la app cerrada.
		{`Software\Classes\CLSID\` + activador + `\LocalServer32`, "", `"` + exe + `"`},
	} {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, v[0], registry.SET_VALUE)
		if err != nil {
			return err
		}
		err = k.SetStringValue(v[1], v[2])
		_ = k.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// atender muestra los avisos desde un único hilo, el que inicializa la API.
func (s *Sistema) atender() {
	runtime.LockOSThread()
	for p := range s.pedidos {
		p.error <- wintoast.Push(aplicacion, p.xml)
	}
}

// documento construye el aviso. No se usa la plantilla de go-toast porque mete el texto en
// una sección CDATA sin tratarlo: un mensaje con "]]>" podría añadir enlaces y botones.
//
// El resultado es solo ASCII: go-ole calcula la longitud en caracteres y no en unidades
// UTF-16, así que cada emoji le haría cortar el final y Windows rechazaría el documento.
func documento(a Aviso) string {
	e := func(s string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(s))
		return soloASCII(b.String())
	}
	audio := `<audio silent="true"/>`
	if a.Sonido {
		audio = `<audio src="ms-winsoundevent:Notification.IM"/>`
	}
	return `<toast activationType="foreground" launch="` + e(a.Sala) + `"><visual><binding template="ToastGeneric">` +
		`<text hint-maxLines="1">` + e(limpiar(a.Titulo, maxTitulo)) + `</text><text>` + e(limpiar(a.Texto, maxTexto)) + `</text>` +
		`</binding></visual>` + audio + `</toast>`
}

// soloASCII sustituye los demás caracteres por referencias numéricas de XML.
func soloASCII(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < utf8.RuneSelf {
			b.WriteRune(r)
		} else {
			fmt.Fprintf(&b, "&#%d;", r)
		}
	}
	return b.String()
}

// Mostrar enseña un aviso.
func (s *Sistema) Mostrar(a Aviso) error {
	p := pedido{documento(a), make(chan error, 1)}
	s.pedidos <- p
	if err := <-p.error; err != nil {
		return errors.New("Windows no ha mostrado el aviso: " + err.Error())
	}
	return nil
}

// Quitar no hace nada: la biblioteca no permite retirar un aviso ya mostrado.
func (s *Sistema) Quitar(string) {}

// Cerrar no hace nada: los avisos siguen en el centro de actividades y abren la app.
func (s *Sistema) Cerrar() {}
