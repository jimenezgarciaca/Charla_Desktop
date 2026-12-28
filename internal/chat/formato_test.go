package chat

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"maunium.net/go/mautrix/id"
)

// Los mismos casos que FormatoTest.kt en Charla: un mensaje tiene que salir igual del
// móvil y del escritorio.
func TestPrepararSaliente(t *testing.T) {
	marta := []Mencion{{"Marta", "@marta:example.com"}}
	enlaceMarta := `<a href="https://matrix.to/#/@marta:example.com">Marta</a>`
	for _, v := range []struct {
		texto, html string
		menciones   []Mencion
		n           int
	}{
		{"Hola, mira https://example.com/a.", "", nil, 0},
		{"**ya** está *hecho* y _bien_, ver [carta](https://example.com/c)", `<strong>ya</strong> está <em>hecho</em> y <em>bien</em>, ver <a href="https://example.com/c">carta</a>`, nil, 0},
		{`**<script>** & "x"`, "<strong>&lt;script&gt;</strong> &amp; &#34;x&#34;", nil, 0},
		{"nombre_de_fichero y 2*3*4", "", nil, 0},
		{"Se lo digo a Marta y a Martín", "Se lo digo a " + enlaceMarta + " y a Martín", marta, 1},
		{"Ya no la menciono", "", marta, 0},
		{"Martano, Marta", "Martano, " + enlaceMarta, marta, 1},
		{"**a**\nb", "<strong>a</strong><br>b", nil, 0},
		{"*a* *b*", "<em>a</em> <em>b</em>", nil, 0},
		{"** a** y * b*", "", nil, 0},
		{"*x* https://example.com/a_b_c, fin", `<em>x</em> <a href="https://example.com/a_b_c">https://example.com/a_b_c</a>, fin`, nil, 0},
		{"[x](javascript:alert(1))", "", nil, 0},
		{"[ver a Marta](https://example.com)", `<a href="https://example.com">ver a ` + enlaceMarta + `</a>`, marta, 1},
		{"\uE0000\uE001 *a*", " 0  <em>a</em>", nil, 0},
		{"Hola Eva", "", []Mencion{{"Eva", `"><script>`}, {" ", "@x:example.com"}}, 0},
	} {
		s := prepararSaliente(v.texto, v.menciones)
		if s.html != v.html || s.cuerpo != v.texto || len(s.mencionados) != v.n {
			t.Errorf("%q:\n tiene  %q\n quiere %q (%d menciones)", v.texto, s.html, v.html, len(s.mencionados))
		}
	}
}

func TestFormatoRecibido(t *testing.T) {
	const yo = id.UserID("@ana:example.com")
	for _, v := range []struct{ html, quiere string }{
		{"solo texto", `null`},
		{"dos<br>líneas", `null`},
		{"<b>hola</b>", `[{"t":"negrita","n":[{"x":"hola"}]}]`},
		{`<mx-reply><blockquote>x</blockquote></mx-reply><img src="mxc://a/b"><b>hola</b>`, `[{"t":"negrita","n":[{"x":"hola"}]}]`},
		{"<mx-reply>solo cita</mx-reply>", `null`},
		{strings.Repeat("x", 30_000), `null`},
		{"<p>uno <em>dos</em></p>\n", `[{"x":"uno "},{"t":"cursiva","n":[{"x":"dos"}]}]`},
		{`<script>alert(1)</script><style>p{}</style><iframe src="x"></iframe><i>a</i>`, `[{"t":"cursiva","n":[{"x":"a"}]}]`},
		{`<a href="javascript:alert(1)" onclick="x()">a</a><b onmouseover="x()">b</b>`, `[{"x":"a"},{"t":"negrita","n":[{"x":"b"}]}]`},
		{`<a href="https://example.com/x">y</a>`, `[{"t":"enlace","u":"https://example.com/x","n":[{"x":"y"}]}]`},
		{`<a href="https://matrix.to/#/%40ana%3Aexample.com">Ana</a>`, `[{"t":"mencion","u":"@ana:example.com","m":true,"n":[{"x":"Ana"}]}]`},
		{`<a href="https://matrix.to/#/@bea:example.com">Bea</a>`, `[{"t":"mencion","u":"@bea:example.com","n":[{"x":"Bea"}]}]`},
		{"<ul><li>a</li></ul>", `[{"t":"lista","n":[{"t":"elemento","n":[{"x":"a"}]}]}]`},
		{"<pre><code>a\n b</code></pre>", `[{"t":"bloque","n":[{"t":"codigo","n":[{"x":"a\n b"}]}]}]`},
	} {
		b, _ := json.Marshal(formatoRecibido(v.html, yo))
		if string(b) != v.quiere {
			t.Errorf("%.80q:\n tiene  %s\n quiere %s", v.html, b, v.quiere)
		}
	}
	// Muchos niveles no tiran la app.
	formatoRecibido(strings.Repeat("<b><i>", 3000)+"x", yo)
	// Lo que envía la app se lee igual al recibirlo.
	s := prepararSaliente("*a* & Ana", []Mencion{{"Ana", yo}})
	b, _ := json.Marshal(formatoRecibido(s.html, yo))
	if string(b) != `[{"t":"cursiva","n":[{"x":"a"}]},{"x":" \u0026 "},{"t":"mencion","u":"@ana:example.com","m":true,"n":[{"x":"Ana"}]}]` {
		t.Errorf("ida y vuelta: %s", b)
	}
}

func TestMencionesYBusqueda(t *testing.T) {
	for _, u := range []string{"https://matrix.to/#/%40ana%3Aexample.com", "https://matrix.to/#/@ana:example.com?via=example.com"} {
		if usuarioDeEnlace(u) != "@ana:example.com" {
			t.Error("mención:", u)
		}
	}
	for _, u := range []string{"https://matrix.to/#/!sala:example.com", "https://example.com/#/@ana:example.com", ""} {
		if usuarioDeEnlace(u) != "" {
			t.Error("no es una mención:", u)
		}
	}
	if s := plegar("Canción REUNIÓN ñandú e\u0301"); s != "cancion reunion nandu e" {
		t.Errorf("plegar: %q", s)
	}
	if p := palabras("  Reunión  lunes reunion"); !slices.Equal(p, []string{"reunion", "lunes"}) {
		t.Error("palabras:", p)
	}
	for _, v := range []struct {
		consulta string
		si       bool
	}{{"", true}, {"mar", true}, {"garc", true}, {"arcia", false}, {"mgar", true}} {
		if coincideMiembro("María García", "@mgarcia:example.com", v.consulta) != v.si {
			t.Error("miembro:", v)
		}
	}

	a, m, d, ok := fragmento("El restaurante del Puérto cierra", []string{"puerto", "cierra"})
	if !ok || a != "El restaurante del " || m != "Puérto" || d != " cierra" {
		t.Errorf("fragmento: %q %q %q", a, m, d)
	}
	if _, _, _, ok = fragmento("El puerto", []string{"puerto", "lunes"}); ok {
		t.Error("falta una palabra y lo da por bueno")
	}
	a, m, d, _ = fragmento(strings.Repeat("ñ ", 100)+"objetivo"+strings.Repeat(" b", 100), []string{"objetivo"})
	if m != "objetivo" || !strings.HasPrefix(a, "…") || !strings.HasSuffix(d, "…") || utf8.RuneCountInString(a+m+d) != anchoTrozo+2 {
		t.Errorf("recorte: %q %q %q", a, m, d)
	}
	if s := extracto("uno\n dos   tres ", 160); s != "uno dos tres" {
		t.Errorf("extracto: %q", s)
	}
	if s := extracto("abcdefghij", 5); s != "abcd…" {
		t.Errorf("extracto: %q", s)
	}
}

func TestAgruparReacciones(t *testing.T) {
	nombre := func(u id.UserID) string { return u.Localpart() }
	const yo = id.UserID("@yo:example.com")
	r := agruparReacciones([]reaccionSuelta{
		{"❤️", "@b:example.com", "$2"},
		{"🎉", "@b:example.com", "$5"},
		{"👍", "@a:example.com", "$1"},
		{"👍\uFE0F", yo, "$3"}, // Element añade el selector; se ve igual
		{"👍", "@a:example.com", "$6"},
		{"  ", "@c:example.com", "$4"},
	}, yo, nombre)
	if len(r) != 3 || r[0].Texto != "👍" || r[0].Cuenta != 2 || !r[0].Mia || !slices.Equal(r[0].Quienes, []string{"Tú", "a"}) || !slices.Equal(r[0].mias, []id.EventID{"$3"}) {
		t.Errorf("%+v", r)
	}
	if r[1].Texto != "❤️" || r[2].Texto != "🎉" || r[1].Mia {
		t.Errorf("orden de llegada: %+v", r[1:])
	}
	if s := recortarClave(" ok\n"); s != "ok" {
		t.Errorf("%q", s)
	}
	if s := recortarClave(strings.Repeat("a", 23) + "😀😀"); !strings.HasSuffix(s, "😀…") {
		t.Errorf("%q", s)
	}
	if s := recortarClave("a\u202Eb"); s != "ab" {
		t.Errorf("%q", s)
	}
}
