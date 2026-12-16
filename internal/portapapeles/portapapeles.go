// Package portapapeles lee el portapapeles en Linux. El motor web no entrega ahí las
// imágenes ni los ficheros copiados; en Windows sí, y este paquete no se usa.
package portapapeles

// Contenido es lo que hay en el portapapeles: solo uno de los tres.
type Contenido struct {
	Texto    string
	Ficheros []string
	Imagen   []byte // PNG
}
