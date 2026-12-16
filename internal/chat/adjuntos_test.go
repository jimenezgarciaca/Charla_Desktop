package chat

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func TestNombreSeguro(t *testing.T) {
	for entra, sale := range map[string]string{
		"informe.pdf":                     "informe.pdf",
		"Año 2026, ñandú 🎉.pdf":           "Año 2026, ñandú 🎉.pdf",
		"/etc/passwd":                     "passwd",
		`C:\Windows\a.txt`:                "a.txt",
		"../../.bashrc":                   "bashrc",
		"..":                              "archivo",
		"":                                "archivo",
		"a/":                              "archivo",
		"-rf":                             "rf",
		"factura\u202efdp.exe":            "facturafdp.exe",
		"factura.pdf\u200b.exe":           "factura.pdf.exe",
		"programa.exe. . ":                "programa.exe",
		"nota.txt:oculto.pdf":             "nota.txt_oculto.pdf",
		"con.txt":                         "_con.txt",
		"COM1.tar.gz":                     "_COM1.tar.gz",
		"a\nb\x00.txt":                    "ab.txt",
		"a\xff.txt":                       "a.txt",
		strings.Repeat("ñ", 300):          strings.Repeat("ñ", 75),
		strings.Repeat("a", 300) + ".pdf": strings.Repeat("a", 146) + ".pdf",
	} {
		if r := NombreSeguro(entra); r != sale {
			t.Errorf("%q: %q, se esperaba %q", entra, r, sale)
		}
	}
	for nombre, si := range map[string]bool{"a.pdf": true, "A.PDF": true, "a.exe": false, "a.pdf.lnk": false, "a.html": false, "a.svg": false, "a.docm": false, "a.desktop": false, "pdf": false} {
		if abrible(nombre) != si {
			t.Error("abrible:", nombre)
		}
	}
}

// jpegGirado crea una foto cuya mitad de arriba, una vez girada, es roja y la de abajo azul.
func jpegGirado(t *testing.T, w, h, orientacion int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rojo, azul := image.NewUniform(color.RGBA{220, 20, 20, 255}), image.NewUniform(color.RGBA{20, 20, 220, 255})
	primera, segunda := image.Rect(0, 0, w, h/2), image.Rect(0, h/2, w, h)
	if orientacion >= 5 {
		primera, segunda = image.Rect(0, 0, w/2, h), image.Rect(w/2, 0, w, h)
	}
	if orientacion == 3 || orientacion == 4 || orientacion == 7 || orientacion == 8 {
		rojo, azul = azul, rojo
	}
	draw.Draw(img, primera, rojo, image.Point{}, draw.Src)
	draw.Draw(img, segunda, azul, image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	exif := []byte("\xff\xe1\x00\x22Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00")
	binary.BigEndian.PutUint16(exif[28:], uint16(orientacion))
	return append(append([]byte{0xff, 0xd8}, exif...), b.Bytes()[2:]...)
}

func comprobarGiro(t *testing.T, img image.Image) {
	t.Helper()
	b := img.Bounds()
	r, _, _, _ := img.At(b.Dx()/2, b.Dy()/8).RGBA()
	_, _, a, _ := img.At(b.Dx()/2, b.Dy()*7/8).RGBA()
	if r>>8 < 180 || a>>8 < 180 {
		t.Error("imagen mal girada")
	}
}

func TestRecodificar(t *testing.T) {
	for o := 1; o <= 8; o++ {
		datos, err := recodificar(jpegGirado(t, 400, 200, o), 100, 90)
		if err != nil {
			t.Fatal(o, err)
		}
		if bytes.Contains(datos, []byte("Exif")) {
			t.Error("conserva los metadatos")
		}
		img, _, err := image.Decode(bytes.NewReader(datos))
		if err != nil {
			t.Fatal(o, err)
		}
		w, h := 100, 50
		if o >= 5 {
			w, h = h, w
		}
		if img.Bounds().Dx() != w || img.Bounds().Dy() != h {
			t.Error(o, img.Bounds())
		}
		comprobarGiro(t, img)
	}
	// La transparencia se conserva; lo pequeño no se amplía.
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 10, 20)))
	datos, err := recodificar(b.Bytes(), 100, 90)
	if cfg, f, _ := image.DecodeConfig(bytes.NewReader(datos)); err != nil || f != "png" || cfg.Width != 10 {
		t.Error("PNG transparente:", f, cfg, err)
	}
	// Una imagen que dice medir 60000 × 60000 se rechaza sin reservar memoria.
	bomba := bytes.Clone(b.Bytes())
	binary.BigEndian.PutUint32(bomba[16:], 60000)
	binary.BigEndian.PutUint32(bomba[20:], 60000)
	binary.BigEndian.PutUint32(bomba[29:], crc32.ChecksumIEEE(bomba[12:29]))
	if _, err = recodificar(bomba, 100, 90); !errors.Is(err, errDemasiadoGrande) {
		t.Error("imagen enorme:", err)
	}
	for _, malo := range []string{"", "<svg/>", "\xff\xd8\xff", "\x89PNG\r\n\x1a\n"} {
		if _, err = recodificar([]byte(malo), 100, 90); !errors.Is(err, errFormato) {
			t.Errorf("%q: %v", malo, err)
		}
	}
}

func FuzzOrientacion(f *testing.F) {
	f.Add([]byte("\xff\xd8\xff\xe1\x00\x22Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00"))
	f.Add([]byte("\xff\xd8\xff\xe1\x00\x10Exif\x00\x00II\x2a\x00\xff\xff\xff\xff"))
	f.Fuzz(func(t *testing.T, d []byte) {
		if o := orientacion(d); o < 1 || o > 8 {
			t.Error(o)
		}
	})
}
