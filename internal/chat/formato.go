package chat

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"maunium.net/go/mautrix/id"
)

// Mencion es una persona elegida al escribir: el nombre tal como se insertó y su usuario.
type Mencion struct {
	Nombre  string    `json:"nombre"`
	Usuario id.UserID `json:"usuario"`
}

// saliente es un mensaje listo para enviar. html queda vacío si no hay formato ni menciones.
type saliente struct {
	cuerpo, html string
	mencionados  []id.UserID
}

const (
	abre   = '\uE000'
	cierra = '\uE001'
)

var (
	reEnlace   = regexp.MustCompile(`\[([^\]\n]+)\]\(((?:https://|http://|mailto:)[^\s)]+)\)`)
	reURL      = regexp.MustCompile(`https?://[^\s<>"]+`)
	reNegrita  = regexp.MustCompile(`\*\*(\S|\S.*?\S)\*\*`)
	reCursiva  = regexp.MustCompile(`\*([^\s*]|[^\s*][^*\n]*?[^\s*])\*`)
	reCursivaG = regexp.MustCompile(`_([^\s_]|[^\s_][^_\n]*?[^\s_])_`)
	reTrozo    = regexp.MustCompile("\uE000(\\d+)\uE001")
)

func letra(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// cambiarEntre sustituye las apariciones de re que no estén pegadas a un carácter que
// cumpla pegado. Hace falta porque las expresiones de Go no pueden mirar lo de alrededor.
func cambiarEntre(s string, re *regexp.Regexp, pegado func(rune) bool, f func(grupo string) string) string {
	var b strings.Builder
	for pos := 0; ; {
		m := re.FindStringSubmatchIndex(s[pos:])
		if m == nil {
			b.WriteString(s[pos:])
			return b.String()
		}
		ini, fin := pos+m[0], pos+m[1]
		antes, _ := utf8.DecodeLastRuneInString(s[:ini])
		despues, _ := utf8.DecodeRuneInString(s[fin:])
		if ini > 0 && pegado(antes) || fin < len(s) && pegado(despues) {
			_, n := utf8.DecodeRuneInString(s[ini:])
			b.WriteString(s[pos : ini+n])
			pos = ini + n
			continue
		}
		b.WriteString(s[pos:ini])
		b.WriteString(f(s[pos+m[2] : pos+m[3]]))
		pos = fin
	}
}

// prepararSaliente convierte lo escrito igual que Charla: **negrita**, *cursiva* o
// _cursiva_, [texto](https://…) y menciones. Las direcciones sueltas se enlazan si el
// mensaje lleva HTML. Todo el texto del usuario se escapa.
func prepararSaliente(texto string, menciones []Mencion) saliente {
	var trozos []string
	guardar := func(h string) string {
		trozos = append(trozos, h)
		return fmt.Sprintf("%c%d%c", abre, len(trozos)-1, cierra)
	}
	// Los caracteres reservados no pueden venir del usuario.
	t := strings.NewReplacer(string(abre), " ", string(cierra), " ").Replace(texto)
	con := false

	r := saliente{cuerpo: texto}
	menciones = slices.Clone(menciones)
	slices.SortStableFunc(menciones, func(a, b Mencion) int { return len(b.Nombre) - len(a.Nombre) })
	for _, m := range menciones {
		if strings.TrimSpace(m.Nombre) == "" || !usuarioValido(m.Usuario) || slices.Contains(r.mencionados, m.Usuario) {
			continue
		}
		hay := false
		t = cambiarEntre(t, regexp.MustCompile("("+regexp.QuoteMeta(m.Nombre)+")"), letra, func(string) string {
			hay = true
			return guardar(`<a href="https://matrix.to/#/` + html.EscapeString(m.Usuario.String()) + `">` + html.EscapeString(m.Nombre) + `</a>`)
		})
		if hay {
			con = true
			r.mencionados = append(r.mencionados, m.Usuario)
		}
	}
	t = reEnlace.ReplaceAllStringFunc(t, func(s string) string {
		con = true
		g := reEnlace.FindStringSubmatch(s)
		return guardar(`<a href="` + html.EscapeString(g[2]) + `">` + html.EscapeString(g[1]) + `</a>`)
	})
	t = reURL.ReplaceAllStringFunc(t, func(s string) string {
		u := strings.TrimRight(s, `.,;:!?)]'"`)
		return guardar(`<a href="`+html.EscapeString(u)+`">`+html.EscapeString(u)+`</a>`) + s[len(u):]
	})
	antes := html.EscapeString(t)
	h := reNegrita.ReplaceAllString(antes, "<strong>$1</strong>")
	cursiva := func(s string) string { return "<em>" + s + "</em>" }
	h = cambiarEntre(h, reCursiva, func(r rune) bool { return r == '*' || letra(r) }, cursiva)
	h = cambiarEntre(h, reCursivaG, letra, cursiva)
	if !con && h == antes {
		return r
	}
	h = strings.ReplaceAll(h, "\n", "<br>")
	// Un trozo puede llevar otro dentro: el texto de un enlace con el nombre de alguien.
	for i := 0; i < 3 && strings.ContainsRune(h, abre); i++ {
		h = reTrozo.ReplaceAllStringFunc(h, func(s string) string {
			n, _ := strconv.Atoi(reTrozo.FindStringSubmatch(s)[1])
			if n >= len(trozos) {
				return ""
			}
			return trozos[n]
		})
	}
	r.html = h
	return r
}

func usuarioValido(u id.UserID) bool {
	return strings.HasPrefix(u.String(), "@") && strings.Contains(u.String(), ":")
}

// Nodo es un trozo de un mensaje con formato. La ventana crea un elemento por cada uno: el
// HTML de otras personas nunca se inserta tal cual.
type Nodo struct {
	T string `json:"t,omitempty"` // clase; vacía si es texto
	X string `json:"x,omitempty"` // texto
	U string `json:"u,omitempty"` // dirección de un enlace o usuario de una mención
	M bool   `json:"m,omitempty"` // mención propia
	N []Nodo `json:"n,omitempty"`
}

const (
	maxHTML        = 20_000
	maxProfundidad = 30
)

var clases = map[atom.Atom]string{
	atom.Strong: "negrita", atom.B: "negrita", atom.Em: "cursiva", atom.I: "cursiva",
	atom.Del: "tachado", atom.S: "tachado", atom.Strike: "tachado", atom.U: "subrayado",
	atom.Code: "codigo", atom.Pre: "bloque", atom.Blockquote: "cita",
	atom.Ul: "lista", atom.Ol: "numerada", atom.Li: "elemento",
	atom.P: "parrafo", atom.Div: "parrafo", atom.Details: "parrafo", atom.Summary: "parrafo", atom.Tr: "parrafo",
	atom.H1: "titulo", atom.H2: "titulo", atom.H3: "titulo", atom.H4: "titulo", atom.H5: "titulo", atom.H6: "titulo",
}

// formatoRecibido interpreta el HTML de un mensaje. Devuelve nil si no aporta formato: se
// muestra entonces el texto plano.
func formatoRecibido(s string, yo id.UserID) []Nodo {
	if s == "" || len(s) > maxHTML {
		return nil
	}
	raices, err := html.ParseFragment(strings.NewReader(s), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return nil
	}
	var r []Nodo
	for _, n := range raices {
		r = append(r, nodo(n, yo, 0)...)
	}
	// Un único párrafo no necesita serlo: así la hora cabe en la última línea.
	var utiles []Nodo
	for _, n := range r {
		if n.T != "" || strings.TrimSpace(n.X) != "" {
			utiles = append(utiles, n)
		}
	}
	if len(utiles) == 1 && utiles[0].T == "parrafo" {
		r = utiles[0].N
	}
	for len(r) > 0 && (r[len(r)-1].T == "salto" || r[len(r)-1].T == "" && strings.TrimSpace(r[len(r)-1].X) == "") {
		r = r[:len(r)-1]
	}
	if !slices.ContainsFunc(r, func(n Nodo) bool { return n.T != "" && n.T != "salto" }) {
		return nil
	}
	return r
}

func nodo(n *html.Node, yo id.UserID, nivel int) []Nodo {
	if n.Type == html.TextNode {
		return []Nodo{{X: n.Data}}
	}
	if n.Type != html.ElementNode || nivel > maxProfundidad {
		return nil
	}
	if n.Data == "mx-reply" { // la cita antigua: la app muestra la suya
		return nil
	}
	attr := func(clave string) string {
		for _, a := range n.Attr {
			if a.Key == clave {
				return a.Val
			}
		}
		return ""
	}
	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Title, atom.Textarea, atom.Template, atom.Noscript, atom.Iframe, atom.Svg, atom.Math, atom.Object, atom.Select:
		return nil
	case atom.Br:
		return []Nodo{{T: "salto"}}
	case atom.Img:
		// Sin imágenes: cargarlas diría a otro servidor quién lee el mensaje.
		if alt := strings.TrimSpace(attr("alt")); alt != "" {
			return []Nodo{{X: alt}}
		}
		return nil
	}
	var hijos []Nodo
	for h := n.FirstChild; h != nil; h = h.NextSibling {
		hijos = append(hijos, nodo(h, yo, nivel+1)...)
	}
	switch n.DataAtom {
	case atom.Td, atom.Th:
		return append(hijos, Nodo{X: " "})
	case atom.A:
		if u := usuarioDeEnlace(attr("href")); u != "" {
			return []Nodo{{T: "mencion", U: u.String(), M: u == yo, N: hijos}}
		} else if u, err := EnlaceSeguro(attr("href")); err == nil {
			return []Nodo{{T: "enlace", U: u, N: hijos}}
		}
		return hijos
	}
	if clase := clases[n.DataAtom]; clase != "" && len(hijos) > 0 {
		return []Nodo{{T: clase, N: hijos}}
	}
	return hijos
}

// usuarioDeEnlace devuelve el usuario de un enlace de mención, o "" si no lo es.
func usuarioDeEnlace(s string) id.UserID {
	resto, ok := strings.CutPrefix(s, "https://matrix.to/#/")
	if !ok {
		return ""
	}
	resto, _, _ = strings.Cut(resto, "?")
	u, err := url.PathUnescape(resto)
	if err != nil || !usuarioValido(id.UserID(u)) {
		return ""
	}
	return id.UserID(u)
}
