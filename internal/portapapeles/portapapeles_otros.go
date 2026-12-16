//go:build !linux

package portapapeles

// Leer no hace nada: en los demás sistemas lo entrega el motor web.
func Leer() Contenido { return Contenido{} }
