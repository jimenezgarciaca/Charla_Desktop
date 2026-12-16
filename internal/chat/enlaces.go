package chat

import (
	"errors"
	"net/url"
)

// EnlaceSeguro comprueba que una dirección escrita en un mensaje se puede abrir en el
// navegador: solo https, con servidor y sin usuario ni contraseña, que sirven para
// disfrazar el destino (https://banco.example@otro.example).
func EnlaceSeguro(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(s) > 4096 {
		return "", errors.New("solo se abren enlaces https")
	}
	return u.String(), nil
}
