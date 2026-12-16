package avisos

import (
	"encoding/xml"
	"io"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"golang.org/x/sys/windows"
)

func TestDocumento(t *testing.T) {
	malo := `]]></text><actions><action activationType="protocol" arguments="https://example.com" content="x"/></actions>`
	doc := documento(Aviso{Sala: `!a"b<c>&:example.com`, Titulo: malo, Texto: "ñ & <b>" + malo})
	var etiquetas, textos []string
	for d := xml.NewDecoder(strings.NewReader(doc)); ; {
		tok, err := d.Token()
		if err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			etiquetas = append(etiquetas, tok.Name.Local)
			if tok.Name.Local == "toast" && tok.Attr[1].Value != `!a"b<c>&:example.com` {
				t.Error("sala:", tok.Attr)
			}
		case xml.CharData:
			textos = append(textos, string(tok))
		}
	}
	if e := strings.Join(etiquetas, " "); e != "toast visual binding text text audio" {
		t.Error("el mensaje ha añadido elementos:", e)
	}
	if len(textos) != 2 || !strings.HasPrefix(textos[1], "ñ & <b>]]>") {
		t.Errorf("%q", textos)
	}
}

// Muestra un aviso con la API de Windows y hace de Windows al pulsarlo.
func TestMostrarYPulsar(t *testing.T) {
	pulsadas := make(chan string, 1)
	s, err := Abrir([]byte("icono"), t.TempDir(), func(sala string) { pulsadas <- sala })
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Mostrar(Aviso{Sala: "!una:example.com", Titulo: "Bea", Texto: "hola ñ <b>", Sonido: true}); err != nil {
		t.Fatal(err)
	}
	obj, err := ole.CreateInstance(ole.NewGUID(activador), ole.NewGUID("{53E31837-6600-4A81-9395-75CFFE746F94}"))
	if err != nil {
		t.Fatal("activador:", err)
	}
	app, _ := windows.UTF16PtrFromString(aplicacion)
	args, _ := windows.UTF16PtrFromString("!una:example.com")
	tabla := (*[4]uintptr)(unsafe.Pointer(obj.RawVTable))
	_, _, _ = syscall.SyscallN(tabla[3], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(app)), uintptr(unsafe.Pointer(args)), 0, 0)
	select {
	case sala := <-pulsadas:
		if sala != "!una:example.com" {
			t.Error("sala:", sala)
		}
	case <-time.After(5 * time.Second):
		t.Error("no llega la pulsación")
	}
}
