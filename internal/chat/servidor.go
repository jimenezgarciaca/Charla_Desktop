package chat

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"maunium.net/go/mautrix"
)

var (
	errSoloHTTPS   = errors.New("la dirección del servidor tiene que ser https")
	errServidor    = errors.New("escribe el servidor, por ejemplo example.com")
	errNoHayMatrix = errors.New("no se encuentra un servidor Matrix en esa dirección")
)

// normalizarServidor deja la dirección en https://equipo[:puerto], sin ruta ni
// credenciales. Acepta el nombre del servidor, su dirección o un usuario completo.
func normalizarServidor(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "@") {
		if _, servidor, ok := strings.Cut(s, ":"); ok {
			s = servidor
		}
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || strings.ContainsAny(u.Host, " ") {
		return "", errServidor
	}
	if u.Scheme != "https" {
		return "", errSoloHTTPS
	}
	return "https://" + u.Host, nil
}

// descubrir devuelve la dirección de la API de Matrix: la que anuncia el servidor
// en .well-known o, si no anuncia ninguna, la propia dirección.
func descubrir(ctx context.Context, servidor string) (string, error) {
	base, err := normalizarServidor(servidor)
	if err != nil {
		return "", err
	}
	candidatas := []string{base}
	if wk, err := mautrix.DiscoverClientAPI(ctx, strings.TrimPrefix(base, "https://")); err == nil && wk != nil {
		anunciada, err := normalizarServidor(wk.Homeserver.BaseURL)
		if err != nil {
			return "", err
		}
		candidatas = []string{anunciada, base}
	}
	for _, c := range candidatas {
		cli, err := mautrix.NewClient(c, "", "")
		if err != nil {
			continue
		}
		cli.DefaultHTTPRetries = 1
		if _, err = cli.Versions(ctx); err == nil {
			return c, nil
		}
	}
	return "", errNoHayMatrix
}
