package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/diag"
)

func pngDe(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		img.Set(i%w, i/w, c)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBandeja(t *testing.T) {
	dir := t.TempDir()
	var ultima Bandeja
	c := New(filepath.Join(dir, "datos"), nil, &diag.Log{}, func(_ string, d any) {
		if b, ok := d.(Bandeja); ok {
			ultima = b
		}
	})
	ctx := context.Background()
	fichero := func(nombre string, datos []byte) string {
		t.Helper()
		ruta := filepath.Join(dir, nombre)
		if err := os.WriteFile(ruta, datos, 0o600); err != nil {
			t.Fatal(err)
		}
		return ruta
	}
	copias := func() int {
		f, _ := os.ReadDir(filepath.Join(dir, "datos", carpetaPendientes))
		return len(f)
	}
	leer := func(p *Preparado) []byte {
		t.Helper()
		var b bytes.Buffer
		if err := c.leerLocal(p.contenido.File, &b, 1<<30); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}

	texto := []byte("contenido reconocible del documento")
	var gifs bytes.Buffer
	_ = gif.Encode(&gifs, image.NewPaletted(image.Rect(0, 0, 20, 10), color.Palette{color.Black, color.White}), nil)
	c.Adjuntar(ctx, []string{
		fichero("foto de la cámara.jpg", jpegGirado(t, 4000, 3000, 6)),
		fichero("captura.png", pngDe(t, 3000, 1000, color.RGBA{10, 20, 30, 255})),
		fichero("baile.gif", gifs.Bytes()),
		fichero("notas.txt", texto),
		fichero("falsa.jpg", []byte("no es una foto")),
		fichero("charla.mp4", []byte("vídeo")),
	})
	if ultima.Preparando != 0 || ultima.Error != "" || len(ultima.Elementos) != 6 {
		t.Fatalf("%+v", ultima)
	}
	for i, v := range []struct {
		nombre, clase, tipo, mime string
		ancho, alto               int
		mini                      bool
	}{
		{"foto de la cámara.jpg", "imagen", "m.image", "image/jpeg", 1920, 2560, true},
		{"captura.png", "imagen", "m.image", "image/png", 3000, 1000, true},
		{"baile.gif", "imagen", "m.image", "image/gif", 20, 10, false},
		{"notas.txt", "archivo", "m.file", "text/plain", 0, 0, false},
		{"falsa.jpg", "archivo", "m.file", "image/jpeg", 0, 0, false},
		{"charla.mp4", "archivo", "m.video", "video/mp4", 0, 0, false},
	} {
		p := ultima.Elementos[i]
		m := p.contenido
		if p.Nombre != v.nombre || p.Clase != v.clase || m.Body != v.nombre || string(m.MsgType) != v.tipo || m.Info.MimeType != v.mime ||
			m.Info.Width != v.ancho || m.Info.Height != v.alto || (m.Info.ThumbnailFile != nil) != v.mini || int64(m.Info.Size) != p.Tam {
			t.Errorf("%s: %+v %+v", v.nombre, p, m.Info)
		}
		datos := leer(p)
		if int64(len(datos)) != p.Tam || bytes.Contains(datos, []byte("Exif")) {
			t.Errorf("%s: %d bytes, %d declarados, o conserva los metadatos", v.nombre, len(datos), p.Tam)
		}
	}
	if !bytes.Equal(leer(ultima.Elementos[2]), gifs.Bytes()) || !bytes.Equal(leer(ultima.Elementos[3]), texto) {
		t.Error("el GIF o el texto han cambiado")
	}
	img, _, _ := image.Decode(bytes.NewReader(leer(ultima.Elementos[0])))
	comprobarGiro(t, img)
	// Nada en claro en el disco.
	_ = filepath.WalkDir(filepath.Join(dir, "datos"), func(ruta string, d os.DirEntry, _ error) error {
		if b, _ := os.ReadFile(ruta); bytes.Contains(b, texto[:12]) || bytes.HasPrefix(b, []byte("\xff\xd8")) || bytes.HasPrefix(b, []byte("\x89PNG")) {
			t.Error("copia en claro:", d.Name())
		}
		return nil
	})

	// Cada fallo se explica y no estropea lo demás.
	c.limite = 1000
	for ruta, quiere := range map[string]string{
		filepath.Join(dir, "no existe.pdf"): "No se puede leer «no existe.pdf».",
		dir:                                 "es una carpeta",
		fichero("vacío.txt", nil):           "«vacío.txt» está vacío.",
		fichero("grande.bin", make([]byte, 1500)): "«grande.bin» ocupa 1,5 kB; el servidor admite hasta 1 kB.",
	} {
		if c.Adjuntar(ctx, []string{ruta}); !strings.Contains(ultima.Error, quiere) || len(ultima.Elementos) != 6 {
			t.Errorf("%q: %q", quiere, ultima.Error)
		}
	}
	n := copias()
	c.QuitarAdjunto(ultima.Elementos[0].ID)
	if copias() != n-2 || len(ultima.Elementos) != 5 || ultima.Error != "" {
		t.Error("quitar:", copias(), n, ultima.Error)
	}
	c.Pegar(ctx, "image.png", base64.StdEncoding.EncodeToString(pngDe(t, 30, 30, color.RGBA{200, 0, 0, 255})))
	if p := ultima.Elementos[5]; !strings.HasPrefix(p.Nombre, "imagen-2") || !strings.HasSuffix(p.Nombre, ".png") || p.Clase != "imagen" {
		t.Errorf("pegar: %+v", p)
	}
	uno := fichero("uno.txt", []byte("1"))
	c.Adjuntar(ctx, []string{uno, uno, uno, uno, uno})
	if len(ultima.Elementos) != maxBandeja || !strings.Contains(ultima.Error, "hasta 10") {
		t.Error("tope:", len(ultima.Elementos), ultima.Error)
	}
	c.VaciarBandeja()
	if copias() != 0 || len(ultima.Elementos) != 0 {
		t.Error("vaciar:", copias())
	}
}

func TestPNGGrande(t *testing.T) {
	c := New(t.TempDir(), nil, &diag.Log{}, func(string, any) {})
	img := image.NewRGBA(image.Rect(0, 0, 3000, 2000))
	semilla := uint32(1)
	for i := range img.Pix {
		if semilla = semilla*1664525 + 1013904223; i%4 == 3 {
			img.Pix[i] = 255
		} else {
			img.Pix[i] = byte(semilla >> 24)
		}
	}
	var b bytes.Buffer
	_ = (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&b, img)
	final, _, err := c.prepararImagen(context.Background(), b.Bytes())
	if err != nil || final.mime != "image/jpeg" || final.ancho != 2560 {
		t.Errorf("%v %+v", err, final)
	}
	if n := conExtension("foto.de.ayer.png", "image/jpeg"); n != "foto.de.ayer.jpg" {
		t.Error(n)
	}
}

func TestTamano(t *testing.T) {
	for n, s := range map[int64]string{12: "12 B", 1000: "1 kB", 1500: "1,5 kB", 840_000: "840 kB", 50_000_000: "50 MB", 2_300_000_000: "2,3 GB"} {
		if r := tamano(n); r != s {
			t.Errorf("%d: %s", n, r)
		}
	}
}
