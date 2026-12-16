package chat

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/database"
)

const (
	// carpetaPendientes guarda los adjuntos por enviar. Están siempre cifrados, con una
	// clave para cada uno que solo está en memoria o en la base de datos cifrada.
	carpetaPendientes = "pendientes"
	// servidorLocal marca, en un mensaje sin enviar, los archivos que aún no se han subido.
	// El dominio .invalid no puede existir.
	servidorLocal = "local.invalid"

	maxBandeja    = 10
	limiteDefecto = 50_000_000 // mientras no se conoce el del servidor
	maxPegado     = 64 << 20
)

// Preparado es un adjunto listo para enviar.
type Preparado struct {
	ID     string `json:"id"`
	Nombre string `json:"nombre"`
	Clase  string `json:"clase"` // imagen o archivo
	Tam    int64  `json:"tam"`

	contenido event.MessageEventContent
	vista     []byte
}

// Bandeja son los adjuntos que se enviarán con el siguiente mensaje.
type Bandeja struct {
	Elementos  []*Preparado `json:"elementos"`
	Preparando int          `json:"preparando"`
	Error      string       `json:"error"`
}

type bandeja struct {
	mu    sync.Mutex
	datos Bandeja
	vez   int // cambia al vaciarla: lo que se estaba preparando ya no entra
}

// cambiarBandeja modifica la bandeja y avisa a la ventana. f devuelve false si no hay cambio.
func (c *Client) cambiarBandeja(f func(b *bandeja) bool) bool {
	c.bandeja.mu.Lock()
	cambio := f(&c.bandeja)
	copia := c.bandeja.datos
	copia.Elementos = append([]*Preparado{}, copia.Elementos...)
	c.bandeja.mu.Unlock()
	if cambio {
		c.avisar("bandeja", copia)
	}
	return cambio
}

// Adjuntar prepara unos ficheros del equipo y los deja en la bandeja.
func (c *Client) Adjuntar(ctx context.Context, rutas []string) {
	var trabajos []func() (*Preparado, error)
	for _, ruta := range rutas {
		trabajos = append(trabajos, func() (*Preparado, error) { return c.prepararFichero(ctx, ruta) })
	}
	c.adjuntar(trabajos)
}

// Pegar prepara un archivo que llega del portapapeles, en base64.
func (c *Client) Pegar(ctx context.Context, nombre, datos string) {
	c.pegar(ctx, nombre, func() ([]byte, error) {
		if len(datos) > maxPegado/3*4 {
			return nil, errors.New("es demasiado grande para pegarlo: adjúntalo como archivo")
		}
		b, err := base64.StdEncoding.DecodeString(datos)
		if err != nil || len(b) == 0 {
			return nil, errors.New("no se ha podido leer el portapapeles")
		}
		return b, nil
	})
}

// PegarImagen prepara una imagen que llega del portapapeles.
func (c *Client) PegarImagen(ctx context.Context, datos []byte) {
	c.pegar(ctx, "", func() ([]byte, error) { return datos, nil })
}

func (c *Client) pegar(ctx context.Context, nombre string, leer func() ([]byte, error)) {
	c.adjuntar([]func() (*Preparado, error){func() (*Preparado, error) {
		b, err := leer()
		if err != nil {
			return nil, err
		}
		if nombre == "" || nombre == "image.png" { // el que pone el motor web a una captura
			nombre = time.Now().Format("imagen-20060102-150405") + ".png"
		}
		return c.preparar(ctx, NombreSeguro(nombre), bytes.NewReader(b), int64(len(b)))
	}})
}

func (c *Client) adjuntar(trabajos []func() (*Preparado, error)) {
	var vez int
	c.cambiarBandeja(func(b *bandeja) bool {
		b.datos.Error = ""
		if sitio := maxBandeja - len(b.datos.Elementos) - b.datos.Preparando; len(trabajos) > sitio {
			trabajos = trabajos[:max(sitio, 0)]
			b.datos.Error = fmt.Sprintf("Se pueden enviar hasta %d archivos a la vez.", maxBandeja)
		}
		b.datos.Preparando += len(trabajos)
		vez = b.vez
		return true
	})
	for _, trabajo := range trabajos {
		p, err := trabajo()
		entra := c.cambiarBandeja(func(b *bandeja) bool {
			if b.vez != vez {
				return false
			}
			b.datos.Preparando--
			if err != nil {
				t := []rune(err.Error())
				b.datos.Error = strings.ToUpper(string(t[:1])) + string(t[1:]) + "."
			} else {
				b.datos.Elementos = append(b.datos.Elementos, p)
			}
			return true
		})
		if !entra && p != nil {
			c.borrarLocales(&p.contenido)
		}
	}
}

// QuitarAdjunto saca un elemento de la bandeja.
func (c *Client) QuitarAdjunto(quitado string) {
	c.cambiarBandeja(func(b *bandeja) bool {
		b.datos.Error = ""
		b.datos.Elementos = slices.DeleteFunc(b.datos.Elementos, func(p *Preparado) bool {
			if p.ID == quitado {
				c.borrarLocales(&p.contenido)
			}
			return p.ID == quitado
		})
		return true
	})
}

// VaciarBandeja descarta todos los adjuntos, también los que se están preparando.
func (c *Client) VaciarBandeja() {
	c.cambiarBandeja(func(b *bandeja) bool {
		habia := len(b.datos.Elementos)+b.datos.Preparando > 0 || b.datos.Error != ""
		for _, p := range b.datos.Elementos {
			c.borrarLocales(&p.contenido)
		}
		b.datos = Bandeja{}
		b.vez++
		return habia
	})
}

// EnviarAdjuntos pone en la cola lo que hay en la bandeja, cada archivo en un mensaje.
func (c *Client) EnviarAdjuntos(ctx context.Context, sala id.RoomID) ([]Mensaje, error) {
	h, err := c.backend()
	if err != nil {
		return nil, err
	}
	q := c.laCola()
	defer q.despertar()
	var enviados []Mensaje
	c.cambiarBandeja(func(b *bandeja) bool {
		if b.datos.Preparando > 0 {
			err = errors.New("espera a que se preparen los archivos")
			return false
		}
		b.datos.Error = ""
		for len(b.datos.Elementos) > 0 {
			p := b.datos.Elementos[0]
			var e *database.Event
			e, err = h.SendMessage(h.Log.WithContext(ctx), sala, p.contenido, nil, func(txn string) { q.marcarNuevo(txn, true) })
			if err != nil {
				c.log.Add("envío: " + err.Error())
				err = traducir(err)
				break
			}
			// La miniatura ya está hecha: no hay que prepararla otra vez.
			if p.vista != nil {
				c.guardarMiniatura(ctx, h, e.ID, p.vista)
			}
			m, _ := c.mensaje(ctx, h, e, map[id.UserID]persona{})
			enviados = append(enviados, m)
			b.datos.Elementos = b.datos.Elementos[1:]
		}
		return true
	})
	return enviados, err
}

func (c *Client) prepararFichero(ctx context.Context, ruta string) (*Preparado, error) {
	nombre := NombreSeguro(filepath.Base(ruta))
	st, err := os.Stat(ruta)
	switch {
	case err != nil:
		return nil, fmt.Errorf("no se puede leer «%s»", nombre)
	case st.IsDir():
		return nil, fmt.Errorf("«%s» es una carpeta: comprímela para enviarla", nombre)
	case !st.Mode().IsRegular():
		return nil, fmt.Errorf("«%s» no es un archivo", nombre)
	case st.Size() == 0:
		return nil, fmt.Errorf("«%s» está vacío", nombre)
	}
	f, err := os.Open(ruta)
	if err != nil {
		return nil, fmt.Errorf("no se puede leer «%s»", nombre)
	}
	defer f.Close()
	return c.preparar(ctx, nombre, f, st.Size())
}

// preparar deja un archivo cifrado en el disco y listo para subirlo. Las imágenes que se
// saben leer se codifican de nuevo, sin metadatos; lo demás va tal cual.
func (c *Client) preparar(ctx context.Context, nombre string, f io.ReadSeeker, tam int64) (*Preparado, error) {
	p := &Preparado{ID: rand.Text(), Nombre: nombre, Clase: "archivo", Tam: tam}
	p.contenido = event.MessageEventContent{MsgType: event.MsgFile, Info: &event.FileInfo{MimeType: tipoMIME(nombre)}}
	info := p.contenido.Info
	var contenido io.Reader = f
	var mini *imagenLista
	if tam <= maxBytesImagen {
		datos, err := io.ReadAll(f)
		if err != nil {
			return nil, fmt.Errorf("no se puede leer «%s»", nombre)
		}
		contenido = bytes.NewReader(datos)
		final, m, err := c.prepararImagen(ctx, datos)
		switch {
		case err == nil:
			mini = m
			contenido = bytes.NewReader(final.datos)
			p.Clase, p.Tam, p.vista = "imagen", int64(len(final.datos)), m.datos
			p.Nombre = conExtension(nombre, final.mime)
			p.contenido.MsgType = event.MsgImage
			info.MimeType, info.Width, info.Height = final.mime, final.ancho, final.alto
		case ctx.Err() != nil:
			return nil, errors.New("cancelado")
		}
	}
	if limite := c.limiteSubida(ctx); p.Tam > limite {
		return nil, fmt.Errorf("«%s» ocupa %s; el servidor admite hasta %s", p.Nombre, tamano(p.Tam), tamano(limite))
	}
	if p.Clase == "archivo" {
		switch tipo, _, _ := strings.Cut(info.MimeType, "/"); tipo {
		case "video":
			p.contenido.MsgType = event.MsgVideo
		case "audio":
			p.contenido.MsgType = event.MsgAudio
		}
	}
	p.contenido.Body = p.Nombre
	info.Size = int(p.Tam)
	var err error
	if p.contenido.File, err = c.cifrarLocal(contenido, p.Tam); err != nil {
		return nil, err
	}
	// Una imagen pequeña no necesita miniatura: se envía solo si es distinta.
	if mini != nil && (mini.ancho != info.Width || mini.alto != info.Height) {
		info.ThumbnailInfo = &event.FileInfo{MimeType: mini.mime, Width: mini.ancho, Height: mini.alto, Size: len(mini.datos)}
		if info.ThumbnailFile, err = c.cifrarLocal(bytes.NewReader(mini.datos), int64(len(mini.datos))); err != nil {
			c.borrarLocales(&p.contenido)
			return nil, err
		}
	}
	return p, nil
}

// cifrarLocal guarda una copia cifrada y devuelve sus claves.
func (c *Client) cifrarLocal(r io.Reader, tam int64) (*event.EncryptedFileInfo, error) {
	dir := filepath.Join(c.dir, carpetaPendientes)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, errors.New("no se puede preparar el archivo")
	}
	nombre := rand.Text()
	f, err := os.OpenFile(filepath.Join(dir, nombre), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, errors.New("no se puede preparar el archivo")
	}
	cifrado := attachment.NewEncryptedFile()
	// Se limita por si el fichero está creciendo mientras se lee.
	lector := cifrado.EncryptStream(io.LimitReader(r, tam))
	n, err := io.Copy(f, lector)
	err = errors.Join(err, lector.Close(), f.Close())
	if err != nil || n != tam {
		_ = os.Remove(f.Name())
		return nil, errors.New("no se ha podido copiar el archivo: comprueba el espacio libre")
	}
	uri := id.ContentURI{Homeserver: servidorLocal, FileID: nombre}
	return &event.EncryptedFileInfo{EncryptedFile: *cifrado, URL: uri.CUString()}, nil
}

// rutaLocal devuelve el fichero de un archivo sin subir, o "" si no lo es.
func (c *Client) rutaLocal(uri id.ContentURIString) string {
	u, err := uri.Parse()
	if err != nil || u.Homeserver != servidorLocal || len(u.FileID) != 26 || strings.Trim(u.FileID, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return ""
	}
	return filepath.Join(c.dir, carpetaPendientes, u.FileID)
}

// locales devuelve los archivos de un mensaje que no se han subido.
func (c *Client) locales(m *event.MessageEventContent) (l []*event.EncryptedFileInfo) {
	if m == nil {
		return nil
	}
	if i := m.Info; i != nil && i.ThumbnailFile != nil && c.rutaLocal(i.ThumbnailFile.URL) != "" {
		l = append(l, i.ThumbnailFile)
	}
	if m.File != nil && c.rutaLocal(m.File.URL) != "" {
		l = append(l, m.File)
	}
	return l
}

func (c *Client) borrarLocales(m *event.MessageEventContent) {
	for _, f := range c.locales(m) {
		_ = os.Remove(c.rutaLocal(f.URL))
	}
}

// limpiarPendientes borra las copias que no son de ningún mensaje sin enviar: las de una
// bandeja que no llegó a enviarse porque la app se cerró de golpe.
func (c *Client) limpiarPendientes(ctx context.Context, h *hicli.HiClient) {
	dir := filepath.Join(c.dir, carpetaPendientes)
	ficheros, _ := os.ReadDir(dir)
	if len(ficheros) == 0 {
		return
	}
	lista, err := h.DB.Event.GetAllUnsent(ctx)
	if err != nil {
		c.log.Add("leer mensajes sin enviar: " + err.Error())
		return
	}
	usados := map[string]bool{}
	for _, e := range lista {
		for _, f := range c.locales(contenidoAdjunto(e)) {
			usados[c.rutaLocal(f.URL)] = true
		}
	}
	for _, f := range ficheros {
		if ruta := filepath.Join(dir, f.Name()); !usados[ruta] {
			_ = os.RemoveAll(ruta)
		}
	}
}

// limiteSubida es el tamaño máximo que admite el servidor.
func (c *Client) limiteSubida(ctx context.Context) int64 {
	c.mu.Lock()
	h, limite := c.h, c.limite
	c.mu.Unlock()
	if limite != 0 {
		return limite
	} else if h == nil || !c.conectado() {
		return limiteDefecto
	}
	ctx, fin := context.WithTimeout(ctx, 5*time.Second)
	defer fin()
	r, err := h.Client.GetMediaConfig(h.Log.WithContext(ctx))
	if err != nil || r.UploadSize <= 0 {
		return limiteDefecto
	}
	c.mu.Lock()
	c.limite = r.UploadSize
	c.mu.Unlock()
	return r.UploadSize
}

// RutaBandeja es la ruta local de las imágenes de la bandeja.
const RutaBandeja = "/bandeja"

func (c *Client) servirBandeja(w http.ResponseWriter, r *http.Request) {
	buscado, grande := r.URL.Query().Get("id"), r.URL.Query().Get("grande") == "1"
	var vista []byte
	var m event.MessageEventContent
	c.bandeja.mu.Lock()
	for _, p := range c.bandeja.datos.Elementos {
		if p.ID == buscado {
			vista, m = p.vista, p.contenido
		}
	}
	c.bandeja.mu.Unlock()
	if vista == nil {
		http.NotFound(w, r)
		return
	}
	if grande {
		ctx, fin := context.WithTimeout(r.Context(), plazoImagen)
		defer fin()
		var err error
		if vista, err = c.imagen(ctx, func(b *bytes.Buffer) error {
			return c.leerLocal(m.File, b, maxBytesImagen)
		}, ladoGrande, calidadGrande); err != nil {
			http.Error(w, "", http.StatusBadGateway)
			return
		}
	}
	escribirImagen(w, vista)
}

// leerLocal descifra en w un archivo que no se ha subido.
func (c *Client) leerLocal(cifrado *event.EncryptedFileInfo, w io.Writer, limite int64) error {
	f, err := os.Open(c.rutaLocal(cifrado.URL))
	if err != nil {
		return errSinCopia
	}
	copia := paraDescifrar(cifrado)
	if err = copia.PrepareForDecryption(); err != nil {
		_ = f.Close()
		return err
	}
	lector := copia.DecryptStream(f)
	n, err := io.Copy(w, io.LimitReader(lector, limite+1))
	if n > limite {
		_ = f.Close()
		return errDemasiadoGrande
	}
	return errors.Join(err, lector.Close())
}

// paraDescifrar devuelve las claves sin lo que la biblioteca guarda al cifrar, que no
// incluye la huella y haría fallar la comprobación.
func paraDescifrar(f *event.EncryptedFileInfo) *attachment.EncryptedFile {
	return &attachment.EncryptedFile{Key: f.Key, InitVector: f.InitVector, Hashes: f.Hashes, Version: f.Version}
}

var errSinCopia = errors.New("falta la copia del archivo")

// Tipos de los archivos habituales. No se pregunta al sistema porque en Windows depende
// de los programas instalados.
var tiposMIME = map[string]string{
	".pdf": "application/pdf", ".txt": "text/plain", ".csv": "text/csv", ".md": "text/markdown",
	".zip": "application/zip", ".epub": "application/epub+zip", ".gpx": "application/gpx+xml",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".odt":  "application/vnd.oasis.opendocument.text", ".ods": "application/vnd.oasis.opendocument.spreadsheet",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif", ".webp": "image/webp",
	".heic": "image/heic", ".avif": "image/avif", ".svg": "image/svg+xml", ".dng": "image/x-adobe-dng",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".opus": "audio/ogg", ".wav": "audio/wav", ".flac": "audio/flac",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm", ".mkv": "video/x-matroska",
}

func tipoMIME(nombre string) string {
	ext := strings.ToLower(filepath.Ext(nombre))
	if t := tiposMIME[ext]; t != "" {
		return t
	}
	if t, _, err := mime.ParseMediaType(mime.TypeByExtension(ext)); err == nil {
		return t
	}
	return "application/octet-stream"
}

// conExtension cambia la extensión si la imagen se ha convertido a otro formato.
func conExtension(nombre, tipo string) string {
	if tipoMIME(nombre) == tipo {
		return nombre
	}
	return strings.TrimSuffix(nombre, filepath.Ext(nombre)) + map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif"}[tipo]
}

// tamano escribe un tamaño como lo hace la ventana.
func tamano(n int64) string {
	for _, u := range []struct {
		n int64
		s string
	}{{1e9, "GB"}, {1e6, "MB"}, {1e3, "kB"}} {
		if n >= u.n {
			v := float64(n) / float64(u.n)
			if v < 10 {
				return strings.TrimSuffix(strings.Replace(fmt.Sprintf("%.1f", v), ".", ",", 1), ",0") + " " + u.s
			}
			return fmt.Sprintf("%.0f %s", v, u.s)
		}
	}
	return fmt.Sprintf("%d B", n)
}
