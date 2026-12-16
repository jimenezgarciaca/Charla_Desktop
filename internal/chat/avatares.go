package chat

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix/id"
)

const (
	ladoAvatar     = 96
	maxBytesAvatar = 2 << 20
	maxPixeles     = 4 << 20
	reintentoFoto  = 10 * time.Minute
)

// avatares evita pedir dos veces a la vez la misma foto y repetir las que fallan.
type avatares struct {
	mu      sync.Mutex
	turnos  map[string]*sync.Mutex
	fallos  map[string]time.Time
	espacio chan struct{} // descargas simultáneas
}

func (a *avatares) olvidar() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.turnos, a.fallos = map[string]*sync.Mutex{}, map[string]time.Time{}
	if a.espacio == nil {
		a.espacio = make(chan struct{}, 4)
	}
}

func (a *avatares) turno(clave string) (*sync.Mutex, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if t, ok := a.fallos[clave]; ok && time.Since(t) < reintentoFoto {
		return nil, false
	}
	m, ok := a.turnos[clave]
	if !ok {
		m = &sync.Mutex{}
		a.turnos[clave] = m
	}
	return m, true
}

func (a *avatares) fallo(clave string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.fallos[clave] = time.Now()
}

// Las fotos se guardan en la misma base de datos cifrada que los mensajes.
func prepararAvatares(ctx context.Context, db *dbutil.Database) error {
	_, err := db.Exec(ctx, `CREATE TABLE IF NOT EXISTS charla_avatar (mxc TEXT PRIMARY KEY, png BLOB NOT NULL) STRICT`)
	return err
}

// PrefijoAvatar es la ruta local en la que la ventana pide las fotos.
const PrefijoAvatar = "/avatar/"

func direccionAvatar(uri *id.ContentURI) string {
	if uri == nil || !uri.IsValid() {
		return ""
	}
	return PrefijoAvatar + uri.Homeserver + "/" + uri.FileID
}

// Avatar devuelve una foto en PNG de 96 × 96, de la base de datos o del servidor.
func (c *Client) Avatar(ctx context.Context, uri id.ContentURI) ([]byte, error) {
	h, err := c.backend()
	if err != nil {
		return nil, err
	}
	clave := uri.String()
	turno, ok := c.avatares.turno(clave)
	if !ok {
		return nil, errors.New("foto no disponible")
	}
	turno.Lock()
	defer turno.Unlock()
	var datos []byte
	err = h.DB.QueryRow(ctx, "SELECT png FROM charla_avatar WHERE mxc = $1", clave).Scan(&datos)
	if err == nil {
		return datos, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	c.avatares.espacio <- struct{}{}
	defer func() { <-c.avatares.espacio }()
	resp, err := h.Client.DownloadThumbnail(h.Log.WithContext(ctx), uri, ladoAvatar, ladoAvatar)
	if err == nil {
		datos, err = io.ReadAll(io.LimitReader(resp.Body, maxBytesAvatar+1))
		_ = resp.Body.Close()
	}
	if err == nil {
		datos, err = normalizarAvatar(datos)
	}
	if err != nil {
		if ctx.Err() == nil {
			c.avatares.fallo(clave)
			c.log.Add("foto: " + err.Error())
		}
		return nil, err
	}
	_, err = h.DB.Exec(ctx, "INSERT OR REPLACE INTO charla_avatar (mxc, png) VALUES ($1, $2)", clave, datos)
	if err != nil {
		c.log.Add("guardar foto: " + err.Error())
	}
	return datos, nil
}

// normalizarAvatar decodifica la foto en Go y la vuelve a codificar, para que a la
// ventana no llegue nunca un fichero elegido por otra persona (SVG incluido).
func normalizarAvatar(datos []byte) ([]byte, error) {
	if len(datos) > maxBytesAvatar {
		return nil, errors.New("foto demasiado grande")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(datos))
	if err != nil {
		return nil, errors.New("formato de foto no admitido")
	} else if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width*cfg.Height > maxPixeles {
		return nil, errors.New("foto demasiado grande")
	}
	orig, _, err := image.Decode(bytes.NewReader(datos))
	if err != nil {
		return nil, errors.New("foto dañada")
	}
	// Recorte cuadrado centrado y reducción por promedio de área.
	b := orig.Bounds()
	lado := min(b.Dx(), b.Dy())
	x0, y0 := b.Min.X+(b.Dx()-lado)/2, b.Min.Y+(b.Dy()-lado)/2
	src := image.NewRGBA(image.Rect(0, 0, lado, lado))
	draw.Draw(src, src.Bounds(), orig, image.Pt(x0, y0), draw.Src)
	n := min(lado, ladoAvatar)
	dst := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			sx0, sx1 := x*lado/n, max((x+1)*lado/n, x*lado/n+1)
			sy0, sy1 := y*lado/n, max((y+1)*lado/n, y*lado/n+1)
			var suma [4]int
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					i := src.PixOffset(sx, sy)
					for k := range suma {
						suma[k] += int(src.Pix[i+k])
					}
				}
			}
			area, j := (sx1-sx0)*(sy1-sy0), dst.PixOffset(x, y)
			for k := range suma {
				dst.Pix[j+k] = uint8(suma[k] / area)
			}
		}
	}
	var out bytes.Buffer
	err = png.Encode(&out, dst)
	return out.Bytes(), err
}

// ServeHTTP sirve a la ventana las fotos y las imágenes. No atiende nada más.
func (c *Client) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == RutaImagen && r.Method == http.MethodGet {
		c.servirImagen(w, r)
		return
	}
	if r.URL.Path == RutaBandeja && r.Method == http.MethodGet {
		c.servirBandeja(w, r)
		return
	}
	resto, ok := strings.CutPrefix(r.URL.Path, PrefijoAvatar)
	partes := strings.Split(resto, "/")
	if !ok || r.Method != http.MethodGet || len(partes) != 2 {
		http.NotFound(w, r)
		return
	}
	uri := id.ContentURI{Homeserver: partes[0], FileID: partes[1]}
	if !uri.IsValid() {
		http.NotFound(w, r)
		return
	}
	ctx, fin := context.WithTimeout(r.Context(), 30*time.Second)
	defer fin()
	datos, err := c.Avatar(ctx, uri)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(datos)
}
