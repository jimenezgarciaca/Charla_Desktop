// Package diag genera el informe de diagnóstico. No incluye el servidor, el
// usuario, los identificadores de sala ni el contenido de los mensajes.
package diag

import (
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

// Identificadores de Matrix (@usuario:servidor, !sala:servidor, $evento, #alias),
// direcciones e IP, por si algún mensaje del backend los llevara.
var privado = regexp.MustCompile(`[@!$#][^\s"']*[:\w][^\s"']*|[a-z]+://[^\s"']+|\b\d{1,3}(\.\d{1,3}){3}(:\d+)?\b|\b[\w-]+(\.[\w-]+)*\.[a-z]{2,}\b(:\d+)?`)

// Clean quita de un texto lo que pueda identificar al usuario o a su servidor.
func Clean(s string) string { return privado.ReplaceAllString(s, "[…]") }

// Log cuenta los avisos y errores por tipo. Solo en memoria.
type Log struct {
	mu     sync.Mutex
	counts map[string]int
	last   map[string]time.Time
}

// Run recibe los registros del backend. Solo se queda con el texto fijo: los
// campos, que es donde van identificadores y contenido, se descartan.
func (l *Log) Run(_ *zerolog.Event, level zerolog.Level, msg string) {
	if level >= zerolog.WarnLevel && level != zerolog.NoLevel {
		l.Add(level.String() + ": " + msg)
	}
}

// Add anota un suceso.
func (l *Log) Add(msg string) {
	msg = Clean(msg)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.counts == nil {
		l.counts, l.last = map[string]int{}, map[string]time.Time{}
	}
	if _, ok := l.counts[msg]; !ok && len(l.counts) >= 200 {
		return
	}
	l.counts[msg]++
	l.last[msg] = time.Now()
}

// Report devuelve el informe. datos son pares de nombre y valor sin datos personales.
func (l *Log) Report(version string, datos [][2]string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "Informe de diagnóstico de %s\n", version)
	fmt.Fprintf(&b, "Generado: %s\n", time.Now().UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "Sistema: %s/%s, %s\n", runtime.GOOS, runtime.GOARCH, runtime.Version())
	for _, d := range datos {
		fmt.Fprintf(&b, "%s: %s\n", d[0], d[1])
	}
	b.WriteString("\nAvisos y errores:\n")
	if len(l.counts) == 0 {
		b.WriteString("(ninguno)\n")
	}
	msgs := make([]string, 0, len(l.counts))
	for m := range l.counts {
		msgs = append(msgs, m)
	}
	slices.SortFunc(msgs, func(a, b string) int { return l.last[b].Compare(l.last[a]) })
	for _, m := range msgs {
		fmt.Fprintf(&b, "%s ×%d %s\n", l.last[m].UTC().Format(time.RFC3339), l.counts[m], m)
	}
	return b.String()
}
