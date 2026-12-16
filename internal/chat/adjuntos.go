package chat

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/database"
)

// maxAdjunto es lo más que se descarga de un archivo.
const maxAdjunto = 1 << 30

// carpetaAbiertos guarda, sin cifrar, las copias que se entregan a otras aplicaciones.
// Se vacía al abrir la app, al cerrarla y al cerrar la sesión.
const carpetaAbiertos = "abiertos"

// Adjunto describe un archivo o una imagen de un mensaje.
type Adjunto struct {
	Nombre string `json:"nombre"`
	Tam    int64  `json:"tam"` // 0 si no se sabe; lo dice quien lo envía
	Ancho  int    `json:"ancho"`
	Alto   int    `json:"alto"`
	// Abrible: la extensión es de las que se abren con la aplicación del sistema.
	Abrible bool `json:"abrible"`
}

// contenidoAdjunto devuelve el contenido del evento si lleva un archivo descargable.
func contenidoAdjunto(e *database.Event) *event.MessageEventContent {
	tipo := e.GetType()
	if e.RedactedBy != "" || tipo != event.EventMessage && tipo != event.EventSticker {
		return nil
	}
	m, ok := e.GetMautrixContent().Parsed.(*event.MessageEventContent)
	if !ok || tipo == event.EventMessage && !m.MsgType.IsMedia() {
		return nil
	}
	uri := m.URL
	if m.File != nil {
		uri = m.File.URL
	}
	if _, err := uri.Parse(); err != nil || uri == "" {
		return nil
	}
	return m
}

// adjunto devuelve los datos que se muestran, la clase ("imagen" o "archivo") y el
// texto que acompaña al archivo.
func adjunto(e *database.Event) (*Adjunto, string, string) {
	m := contenidoAdjunto(e)
	if m == nil {
		return nil, "", ""
	}
	a := &Adjunto{Nombre: NombreSeguro(m.GetFileName())}
	a.Abrible = abrible(a.Nombre)
	if i := m.Info; i != nil {
		a.Tam, a.Ancho, a.Alto = int64(max(i.Size, 0)), max(i.Width, 0), max(i.Height, 0)
	}
	if e.GetType() == event.EventSticker {
		return a, "imagen", ""
	} else if m.MsgType == event.MsgImage && !strings.EqualFold(filepath.Ext(a.Nombre), ".svg") {
		return a, "imagen", m.GetCaption()
	}
	return a, "archivo", m.GetCaption()
}

// NombreSeguro convierte el nombre que eligió otra persona en uno válido en Linux y en
// Windows, sin rutas ni caracteres que disfracen la extensión.
func NombreSeguro(nombre string) string {
	nombre = nombre[strings.LastIndexAny(nombre, `/\`)+1:]
	nombre = strings.Map(func(r rune) rune {
		switch {
		case r == utf8.RuneError, unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.In(r, unicode.Zl, unicode.Zp):
			return -1 // Cf incluye los que invierten el sentido de la escritura
		case strings.ContainsRune(`<>:"|?*`, r):
			return '_'
		case unicode.IsSpace(r):
			return ' '
		}
		return r
	}, nombre)
	nombre = strings.TrimRight(strings.TrimLeft(nombre, " .-~"), " .")
	ext := filepath.Ext(nombre)
	if len(ext) > 16 {
		ext = ""
	}
	base := strings.TrimRight(strings.TrimSuffix(nombre, ext), " .")
	for len(base)+len(ext) > 150 {
		_, n := utf8.DecodeLastRuneInString(base)
		base = base[:len(base)-n]
	}
	// Windows reserva estos nombres con cualquier extensión.
	dispositivo, _, _ := strings.Cut(strings.ToUpper(base), ".")
	dispositivo = strings.TrimRight(dispositivo, " ")
	if slices.Contains([]string{"CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$"}, dispositivo) ||
		utf8.RuneCountInString(dispositivo) == 4 && (strings.HasPrefix(dispositivo, "COM") || strings.HasPrefix(dispositivo, "LPT")) {
		base = "_" + base
	}
	if base == "" {
		base = "archivo"
	}
	return base + ext
}

// Lo que se abre con otra aplicación es una lista cerrada: documentos, imágenes, audio y
// vídeo. Lo demás (programas, scripts, HTML, SVG, documentos con macros) solo se guarda.
var extensionesAbribles = strings.Fields(`
	.pdf .txt .csv .log .epub
	.docx .xlsx .pptx .odt .ods .odp
	.jpg .jpeg .png .gif .webp .heic .heif .avif .bmp .tif .tiff
	.mp3 .m4a .aac .ogg .oga .opus .wav .flac
	.mp4 .m4v .mov .webm .mkv .3gp .avi`)

func abrible(nombre string) bool {
	return slices.Contains(extensionesAbribles, strings.ToLower(filepath.Ext(nombre)))
}

// evento busca un mensaje guardado.
func (c *Client) evento(ctx context.Context, sala id.RoomID, ev id.EventID) (*hicli.HiClient, *database.Event, error) {
	h, err := c.backend()
	if err != nil {
		return nil, nil, err
	}
	e, err := h.DB.Event.GetByID(ctx, sala, ev)
	if err != nil || e == nil {
		return nil, nil, errors.New("no se encuentra el mensaje")
	}
	return h, e, nil
}

// NombreAdjunto devuelve el nombre, ya saneado, del archivo de un mensaje.
func (c *Client) NombreAdjunto(ctx context.Context, sala id.RoomID, ev id.EventID) (string, error) {
	_, e, err := c.evento(ctx, sala, ev)
	if err != nil {
		return "", err
	}
	a, _, _ := adjunto(e)
	if a == nil {
		return "", errors.New("el mensaje no tiene ningún archivo")
	}
	return a.Nombre, nil
}

// descargar escribe en w el archivo, ya descifrado. Si devuelve un error, lo escrito no
// vale: en los cifrados, la integridad solo se conoce al final.
func (c *Client) descargar(ctx context.Context, h *hicli.HiClient, e *database.Event, uri id.ContentURIString, cifrado *event.EncryptedFileInfo, w io.Writer, limite int64) error {
	// Un mensaje propio sin enviar tiene el archivo en el equipo. En los demás, esa
	// dirección no significa nada: no se hace caso a quien la ponga.
	if cifrado != nil && sinEnviar(e) && c.rutaLocal(cifrado.URL) != "" {
		return c.leerLocal(cifrado, w, limite)
	}
	if cifrado != nil {
		uri = cifrado.URL
		if err := cifrado.PrepareForDecryption(); err != nil {
			return err
		}
	}
	mxc, err := uri.Parse()
	if err != nil {
		return err
	}
	resp, err := h.Client.Download(mautrix.WithMaxRetries(h.Log.WithContext(ctx), 1), mxc)
	if err != nil {
		return err
	}
	lector := resp.Body
	if cifrado != nil {
		lector = cifrado.DecryptStream(resp.Body)
	}
	n, err := io.Copy(w, io.LimitReader(lector, limite+1))
	if n > limite {
		_ = resp.Body.Close()
		return errDemasiadoGrande
	}
	return errors.Join(err, lector.Close())
}

var errDemasiadoGrande = errors.New("el archivo es demasiado grande")

// GuardarAdjunto descarga el archivo de un mensaje en ruta. Solo aparece con ese nombre
// cuando está completo y comprobado.
func (c *Client) GuardarAdjunto(ctx context.Context, sala id.RoomID, ev id.EventID, ruta string) error {
	h, e, err := c.evento(ctx, sala, ev)
	if err != nil {
		return err
	}
	m := contenidoAdjunto(e)
	if m == nil {
		return errors.New("el mensaje no tiene ningún archivo")
	}
	f, err := os.CreateTemp(filepath.Dir(ruta), ".charla-*.part")
	if err != nil {
		return errors.New("no se puede escribir en esa carpeta")
	}
	defer os.Remove(f.Name())
	err = c.descargar(ctx, h, e, m.URL, m.File, f, maxAdjunto)
	if errCierre := f.Close(); err == nil && errCierre != nil {
		err = errCierre
	}
	if err != nil {
		var escritura *os.PathError
		if errors.As(err, &escritura) { // sin la ruta, que lleva el nombre del archivo
			c.log.Add("escribir archivo: " + escritura.Err.Error())
			return errors.New("no se ha podido escribir el archivo: comprueba el espacio libre")
		}
		c.log.Add("descargar archivo: " + err.Error())
		return traducirDescarga(err)
	}
	_ = os.Chmod(f.Name(), 0o644) // los temporales solo los puede leer su dueño
	if err = os.Rename(f.Name(), ruta); err != nil {
		return errors.New("no se puede escribir ese archivo: puede estar abierto en otra aplicación")
	}
	marcarDescargado(ruta)
	return nil
}

func traducirDescarga(err error) error {
	switch {
	case errors.Is(err, errDemasiadoGrande):
		return err
	case errors.Is(err, mautrix.MNotFound):
		return errors.New("el archivo ya no está en el servidor")
	case errors.Is(err, context.Canceled):
		return errors.New("descarga cancelada")
	}
	if t := traducir(err); strings.HasPrefix(t.Error(), "el servidor") {
		return t
	}
	return errors.New("no se ha podido descargar el archivo")
}

// CopiaParaAbrir descarga el archivo en una carpeta propia y devuelve su ruta.
func (c *Client) CopiaParaAbrir(ctx context.Context, sala id.RoomID, ev id.EventID) (string, error) {
	nombre, err := c.NombreAdjunto(ctx, sala, ev)
	if err != nil {
		return "", err
	} else if !abrible(nombre) {
		return "", errors.New("este tipo de archivo no se abre desde aquí: guárdalo")
	}
	base := filepath.Join(c.dir, carpetaAbiertos)
	if err = os.MkdirAll(base, 0o700); err != nil {
		return "", errors.New("no se puede crear la copia")
	}
	dir, err := os.MkdirTemp(base, "")
	if err != nil {
		return "", errors.New("no se puede crear la copia")
	}
	ruta := filepath.Join(dir, nombre)
	if err = c.GuardarAdjunto(ctx, sala, ev, ruta); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	// Solo lectura: lo que se cambiara en esta copia se perdería.
	_ = os.Chmod(ruta, 0o400)
	return ruta, nil
}

// vaciarAbiertos borra las copias. En Windows no se puede si siguen abiertas en otra
// aplicación; se intenta de nuevo la próxima vez.
func (c *Client) vaciarAbiertos() {
	if err := os.RemoveAll(filepath.Join(c.dir, carpetaAbiertos)); err != nil {
		c.log.Add("quedan copias abiertas en otra aplicación")
	}
}
