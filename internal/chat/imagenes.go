package chat

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"runtime/debug"
	"time"

	"go.mau.fi/util/dbutil"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli"
)

const (
	ladoMiniatura    = 720  // el doble de lo que ocupa en la conversación, para pantallas densas
	ladoGrande       = 3072 // como en Charla
	ladoEnvio        = 2560 // como en Charla
	ladoMiniEnvio    = 800
	maxPNG           = 5 << 20
	maxBytesImagen   = 50 << 20
	maxPixelesFoto   = 64 << 20 // 50 Mpx es lo que da la cámara de muchos móviles
	maxGuardadas     = 1000
	plazoImagen      = 2 * time.Minute
	calidadMiniatura = 85
	calidadGrande    = 92
)

// errFormato: no es una imagen que se pueda mostrar; sigue siendo un archivo.
var errFormato = errors.New("formato de imagen no admitido")

// Las miniaturas se guardan en la base de datos cifrada. La imagen grande no se guarda.
func prepararImagenes(ctx context.Context, db *dbutil.Database) error {
	_, err := db.Exec(ctx, `CREATE TABLE IF NOT EXISTS charla_imagen (evento TEXT PRIMARY KEY, datos BLOB NOT NULL, vista INTEGER NOT NULL) STRICT`)
	if err == nil {
		// Las de mensajes borrados no se conservan.
		_, err = db.Exec(ctx, `DELETE FROM charla_imagen WHERE evento IN (SELECT event_id FROM event WHERE redacted_by IS NOT NULL)`)
	}
	return err
}

// Imagen devuelve la imagen de un mensaje, codificada de nuevo en JPEG o PNG. La
// ventana nunca recibe el fichero que envió la otra persona.
func (c *Client) Imagen(ctx context.Context, sala id.RoomID, ev id.EventID, grande bool) ([]byte, error) {
	h, e, err := c.evento(ctx, sala, ev)
	if err != nil {
		return nil, err
	}
	m := contenidoAdjunto(e)
	if m == nil {
		return nil, errFormato
	}
	var datos []byte
	if !grande && h.DB.QueryRow(ctx, "SELECT datos FROM charla_imagen WHERE evento = $1", ev).Scan(&datos) == nil {
		return datos, nil
	}
	if grande {
		return c.imagen(ctx, func(w *bytes.Buffer) error { return c.descargar(ctx, h, e, m.URL, m.File, w, maxBytesImagen) }, ladoGrande, calidadGrande)
	}
	// La miniatura que adjunta el otro cliente ahorra bajar la imagen entera.
	if i := m.Info; i != nil && (i.ThumbnailFile != nil || i.ThumbnailURL != "") {
		datos, _ = c.imagen(ctx, func(w *bytes.Buffer) error {
			return c.descargar(ctx, h, e, i.ThumbnailURL, i.ThumbnailFile, w, maxBytesImagen)
		}, ladoMiniatura, calidadMiniatura)
	}
	if datos == nil {
		datos, err = c.imagen(ctx, func(w *bytes.Buffer) error { return c.descargar(ctx, h, e, m.URL, m.File, w, maxBytesImagen) }, ladoMiniatura, calidadMiniatura)
	}
	if err != nil {
		return nil, err
	}
	c.guardarMiniatura(ctx, h, ev, datos)
	return datos, nil
}

func (c *Client) guardarMiniatura(ctx context.Context, h *hicli.HiClient, ev id.EventID, datos []byte) {
	_, err := h.DB.Exec(ctx, "INSERT OR REPLACE INTO charla_imagen (evento, datos, vista) VALUES ($1, $2, $3)", ev, datos, time.Now().UnixMilli())
	if err == nil {
		_, err = h.DB.Exec(ctx, "DELETE FROM charla_imagen WHERE evento NOT IN (SELECT evento FROM charla_imagen ORDER BY vista DESC LIMIT $1)", maxGuardadas)
	}
	if err != nil && ctx.Err() == nil {
		c.log.Add("guardar miniatura: " + err.Error())
	}
}

func (c *Client) imagen(ctx context.Context, bajar func(*bytes.Buffer) error, lado, calidad int) ([]byte, error) {
	var b bytes.Buffer
	var datos []byte
	err := c.conTurno(ctx, c.descargas, func() error { return bajar(&b) })
	if err == nil {
		err = c.conTurno(ctx, c.imagenes, func() (err error) {
			defer c.liberarLuego()
			datos, err = recodificar(b.Bytes(), lado, calidad)
			return err
		})
	}
	if err != nil && ctx.Err() == nil {
		c.log.Add("imagen: " + err.Error())
	}
	return datos, err
}

// conTurno ejecuta f cuando hay sitio en turnos.
func (c *Client) conTurno(ctx context.Context, turnos chan struct{}, f func() error) error {
	select {
	case turnos <- struct{}{}:
		defer func() { <-turnos }()
		return f()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// recodificar decodifica una imagen, la reduce a lado píxeles como mucho, aplica el giro
// de la cámara y la codifica de nuevo, sin los metadatos.
func recodificar(datos []byte, lado, calidad int) ([]byte, error) {
	img, _, err := abrirImagen(datos, lado)
	if err != nil {
		return nil, err
	}
	lista, err := codificar(img, calidad)
	return lista.datos, err
}

// imagenLista es una imagen codificada por la app.
type imagenLista struct {
	datos       []byte
	mime        string
	ancho, alto int
}

func codificar(img *image.RGBA, calidad int) (imagenLista, error) {
	var out bytes.Buffer
	l := imagenLista{mime: "image/jpeg", ancho: img.Rect.Dx(), alto: img.Rect.Dy()}
	var err error
	if img.Opaque() {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: calidad})
	} else {
		l.mime = "image/png"
		err = png.Encode(&out, img)
	}
	l.datos = out.Bytes()
	return l, err
}

// escalar reduce una imagen a lado píxeles como mucho; si ya cabe, solo la copia.
func escalar(orig image.Image, lado int) *image.RGBA {
	b := orig.Bounds()
	w, h := b.Dx(), b.Dy()
	if mayor := max(w, h); mayor > lado {
		w, h = max(w*lado/mayor, 1), max(h*lado/mayor, 1)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if w == b.Dx() && h == b.Dy() {
		draw.Draw(dst, dst.Bounds(), orig, b.Min, draw.Src)
	} else {
		draw.BiLinear.Scale(dst, dst.Bounds(), orig, b, draw.Src, nil)
	}
	return dst
}

// abrirImagen decodifica una imagen, la reduce y aplica el giro de la cámara.
func abrirImagen(datos []byte, lado int) (*image.RGBA, string, error) {
	cfg, formato, err := image.DecodeConfig(bytes.NewReader(datos))
	if err != nil {
		return nil, "", errFormato
	} else if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 1<<16 || cfg.Height > 1<<16 || cfg.Width*cfg.Height > maxPixelesFoto {
		return nil, "", errDemasiadoGrande
	}
	orig, _, err := image.Decode(bytes.NewReader(datos))
	if err != nil {
		return nil, "", errFormato
	}
	dst := escalar(orig, lado)
	if formato == "jpeg" {
		dst = girar(dst, orientacion(datos))
	}
	return dst, formato, nil
}

// prepararImagen deja una imagen lista para enviar, sin metadatos, y su miniatura:
//
//   - Las fotos (JPEG, WebP), como en Charla: JPEG de 2560 px como mucho.
//   - Los PNG siguen en PNG y a su tamaño, para que se lea el texto de las capturas. Si
//     aun así ocupan demasiado, van como las fotos.
//   - Los GIF van como están, para no perder la animación.
func (c *Client) prepararImagen(ctx context.Context, datos []byte) (final, mini *imagenLista, err error) {
	err = c.conTurno(ctx, c.imagenes, func() error {
		defer c.liberarLuego()
		_, formato, err := image.DecodeConfig(bytes.NewReader(datos))
		if err != nil {
			return errFormato
		}
		lado := ladoEnvio
		if formato == "png" || formato == "gif" {
			lado = 1 << 16
		}
		img, _, err := abrirImagen(datos, lado)
		if err != nil {
			return err
		}
		l := imagenLista{ancho: img.Rect.Dx(), alto: img.Rect.Dy()}
		switch formato {
		case "gif":
			l.datos, l.mime = datos, "image/gif"
		case "png":
			var out bytes.Buffer
			if err = png.Encode(&out, img); err != nil {
				return err
			}
			if out.Len() <= maxPNG {
				l.datos, l.mime = out.Bytes(), "image/png"
				break
			}
			img = escalar(img, ladoEnvio)
			fallthrough
		default:
			if l, err = codificar(img, calidadMiniatura); err != nil {
				return err
			}
		}
		final = &l
		m := *final
		if max(l.ancho, l.alto) > ladoMiniEnvio || l.mime == "image/gif" {
			if m, err = codificar(escalar(img, ladoMiniEnvio), calidadMiniatura); err != nil {
				return err
			}
		}
		mini = &m
		return nil
	})
	return final, mini, err
}

// liberarLuego devuelve la memoria al sistema cuando deja de haber imágenes que preparar,
// en vez de esperar minutos a que lo haga Go. Se llama con el turno de las imágenes.
func (c *Client) liberarLuego() {
	if c.soltarLuego == nil {
		c.soltarLuego = time.AfterFunc(3*time.Second, debug.FreeOSMemory)
	} else {
		c.soltarLuego.Reset(3 * time.Second)
	}
}

// orientacion lee el giro (1 a 8) de los metadatos EXIF de un JPEG; 1 si no lo hay.
func orientacion(d []byte) int {
	for i := 2; i+4 <= len(d) && d[i] == 0xff && d[i+1] != 0xda; {
		marca, n := d[i+1], int(binary.BigEndian.Uint16(d[i+2:]))
		if n < 2 || i+2+n > len(d) {
			return 1
		}
		seg := d[i+4 : i+2+n]
		i += 2 + n
		if marca != 0xe1 || len(seg) < 14 || string(seg[:6]) != "Exif\x00\x00" {
			continue
		}
		t := seg[6:]
		var orden binary.ByteOrder = binary.LittleEndian
		if string(t[:2]) == "MM" {
			orden = binary.BigEndian
		}
		ifd := int64(orden.Uint32(t[4:]))
		if ifd+2 > int64(len(t)) {
			return 1
		}
		for k := range int64(orden.Uint16(t[ifd:])) {
			p := ifd + 2 + 12*k
			if p+12 > int64(len(t)) {
				return 1
			}
			if orden.Uint16(t[p:]) == 0x0112 {
				if v := int(orden.Uint16(t[p+8:])); v >= 1 && v <= 8 {
					return v
				}
				return 1
			}
		}
		return 1
	}
	return 1
}

func girar(src *image.RGBA, o int) *image.RGBA {
	if o <= 1 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range h {
		for x := range w {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			copy(dst.Pix[dst.PixOffset(dx, dy):][:4], src.Pix[src.PixOffset(x, y):][:4])
		}
	}
	return dst
}

// RutaImagen es la ruta local en la que la ventana pide las imágenes.
const RutaImagen = "/imagen"

func (c *Client) servirImagen(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ctx, fin := context.WithTimeout(r.Context(), plazoImagen)
	defer fin()
	datos, err := c.Imagen(ctx, id.RoomID(q.Get("sala")), id.EventID(q.Get("evento")), q.Get("grande") == "1")
	switch {
	case errors.Is(err, errFormato), errors.Is(err, errDemasiadoGrande):
		http.Error(w, "", http.StatusUnsupportedMediaType)
		return
	case err != nil:
		http.Error(w, "", http.StatusBadGateway)
		return
	}
	escribirImagen(w, datos)
}

func escribirImagen(w http.ResponseWriter, datos []byte) {
	w.Header().Set("Content-Type", http.DetectContentType(datos))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(datos)
}
