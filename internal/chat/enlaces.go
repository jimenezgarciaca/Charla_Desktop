package chat

import (
	"errors"
	"net/mail"
	"net/url"
	"strings"
)

// EnlaceSeguro comprueba que una dirección de un mensaje se puede abrir fuera de la app.
// Vale https, con servidor y sin usuario ni contraseña, que sirven para disfrazar el
// destino (https://banco.example@otro.example), y mailto con una sola dirección: lo demás
// que admite mailto (asunto, texto, adjuntos) se quita.
func EnlaceSeguro(s string) (string, error) {
	u, err := url.Parse(s)
	if err == nil && len(s) <= 4096 {
		switch u.Scheme {
		case "https":
			if u.Hostname() != "" && u.User == nil {
				return u.String(), nil
			}
		case "mailto":
			d, err := url.PathUnescape(u.Opaque)
			if err != nil || strings.ContainsAny(d, " <>\"") {
				break
			}
			if a, err := mail.ParseAddress(d); err == nil && a.Address == d {
				return "mailto:" + d, nil
			}
		}
	}
	return "", errors.New("solo se abren enlaces https y direcciones de correo")
}
