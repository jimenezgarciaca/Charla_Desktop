package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/database"
)

// subidaParada es lo que puede pasar una subida sin avanzar. Incluye lo que tarda el
// servidor en contestar cuando ya lo tiene todo.
const subidaParada = 90 * time.Second

// subirAdjunto sube los archivos de un mensaje y cambia en él las copias locales por sus
// direcciones en el servidor. Cada uno se anota al acabar: si falla el segundo, no se
// repite el primero.
func (c *Client) subirAdjunto(ctx context.Context, h *hicli.HiClient, q *cola, e *database.Event) error {
	sala, err := h.DB.Room.Get(ctx, e.RoomID)
	if err != nil || sala == nil {
		return errors.Join(errors.New("unknown room"), err)
	}
	cifrada := e.Decrypted != nil
	if sala.EncryptionEvent != nil && !cifrada {
		// Se adjuntó antes de que la sala se cifrara: subirlo lo dejaría en claro.
		return hicli.ErrRoomNowEncrypted
	}
	m := contenidoAdjunto(e)
	// Al adjuntarlo sin conexión pudo no conocerse el límite.
	if int64(m.GetInfo().Size) > c.limiteSubida(ctx) {
		return errDemasiadoGrande
	}
	if i := m.Info; i != nil && i.ThumbnailFile != nil && c.rutaLocal(i.ThumbnailFile.URL) != "" {
		ruta := c.rutaLocal(i.ThumbnailFile.URL)
		tipo := ""
		if i.ThumbnailInfo != nil {
			tipo = i.ThumbnailInfo.MimeType
		}
		uri, err := c.subir(ctx, h, q, i.ThumbnailFile, tipo, cifrada, nil)
		if err != nil {
			return err
		}
		if i.ThumbnailFile.URL = uri; !cifrada {
			i.ThumbnailFile, i.ThumbnailURL = nil, uri
		}
		if err = c.anotarSubida(ctx, h, e, m); err != nil {
			return err
		}
		_ = os.Remove(ruta)
	}
	if m.File == nil || c.rutaLocal(m.File.URL) == "" {
		return nil
	}
	ruta := c.rutaLocal(m.File.URL)
	uri, err := c.subir(ctx, h, q, m.File, m.GetInfo().MimeType, cifrada, func(parte int) {
		c.avisar("subida", Subida{Txn: e.TransactionID, Sala: e.RoomID, Parte: parte})
	})
	if err != nil {
		return err
	}
	if m.File.URL = uri; !cifrada {
		m.File, m.URL = nil, uri
	}
	if err = c.anotarSubida(ctx, h, e, m); err != nil {
		return err
	}
	_ = os.Remove(ruta)
	return nil
}

// anotarSubida guarda el contenido del mensaje. Lo que ya está en el servidor se anota
// aunque entre tanto se haya cancelado.
func (c *Client) anotarSubida(ctx context.Context, h *hicli.HiClient, e *database.Event, m *event.MessageEventContent) error {
	b, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("failed to marshal event content: %w", err)
	}
	if e.Decrypted != nil {
		e.Decrypted = b
	} else {
		e.Content = b
	}
	if err = h.DB.Event.UpdateUnsentContent(context.WithoutCancel(ctx), e); err != nil {
		return fmt.Errorf("failed to save event after upload: %w", err)
	}
	return nil
}

// subir manda una copia local al servidor: tal como está en una sala cifrada y descifrada
// al vuelo en una sin cifrar.
func (c *Client) subir(ctx context.Context, h *hicli.HiClient, q *cola, cifrado *event.EncryptedFileInfo, tipo string, cifrada bool, avance func(parte int)) (id.ContentURIString, error) {
	f, err := os.Open(c.rutaLocal(cifrado.URL))
	if err != nil {
		return "", errSinCopia
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", errSinCopia
	}
	var lector io.Reader = f
	if cifrada {
		tipo = "application/octet-stream"
	} else {
		copia := paraDescifrar(cifrado)
		if err = copia.PrepareForDecryption(); err != nil {
			return "", err
		}
		lector = copia.DecryptStream(f)
	}
	ctx, cancelar := context.WithCancel(ctx)
	defer cancelar()
	parada := time.AfterFunc(subidaParada, cancelar)
	defer parada.Stop()
	r := &contador{r: lector, total: st.Size(), avance: avance, vivo: func() {
		parada.Reset(subidaParada)
		q.mu.Lock()
		q.subida.desde = time.Now()
		q.mu.Unlock()
	}}
	defer r.parar()
	resp, err := h.Client.UploadMedia(ctx, mautrix.ReqUploadMedia{
		Content:       r,
		ContentLength: st.Size(),
		ContentType:   tipo,
		// El cliente normal corta a los cinco minutos, y un archivo grande puede tardar más.
		Client: &http.Client{Transport: h.Client.Client.Transport},
	})
	if err != nil {
		return "", fmt.Errorf("failed to upload: %w", err)
	}
	return resp.ContentURI.CUString(), nil
}

// contador avisa de lo que se va leyendo. Tras parar no da más: el transporte puede seguir
// leyendo un poco después de cancelar la petición.
type contador struct {
	r            io.Reader
	leido, total int64
	parte        int
	avance       func(parte int) // puede faltar
	vivo         func()          // se llama con cada lectura
	parado       atomic.Bool
}

func (r *contador) parar() { r.parado.Store(true) }

func (r *contador) Read(b []byte) (int, error) {
	if r.parado.Load() {
		return 0, context.Canceled
	}
	n, err := r.r.Read(b)
	if r.parado.Load() {
		return n, err
	}
	r.vivo()
	r.leido += int64(n)
	if parte := int(r.leido * 100 / max(r.total, 1)); parte != r.parte && r.avance != nil {
		r.parte = parte
		r.avance(parte)
	}
	return n, err
}
