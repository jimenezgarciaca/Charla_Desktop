package chat

import (
	"errors"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"
)

// red es un intermediario entre la app y el servidor de prueba que simula cortes.
type red struct {
	destino  string
	ln       net.Listener
	mu       sync.Mutex
	cambio   *sync.Cond
	modo     string // "", "cortada" (rechaza) o "muda" (acepta y no contesta, como un corte normal)
	abiertas map[net.Conn]bool
}

func nuevaRed(t *testing.T, destino string) *red {
	t.Helper()
	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &red{destino: destino, ln: ln, abiertas: map[net.Conn]bool{}}
	r.cambio = sync.NewCond(&r.mu)
	go r.atender()
	t.Cleanup(func() { _ = ln.Close(); r.poner("cortada") })
	return r
}

func (r *red) direccion() string { return "localhost:" + strconv.Itoa(r.ln.Addr().(*net.TCPAddr).Port) }

func (r *red) poner(modo string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.modo = modo
	if modo == "cortada" {
		for c := range r.abiertas {
			_ = c.Close()
		}
	}
	r.cambio.Broadcast()
}

// paso espera mientras la red está muda.
func (r *red) paso() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for r.modo == "muda" {
		r.cambio.Wait()
	}
	return r.modo == ""
}

func (r *red) atender() {
	for {
		c, err := r.ln.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		r.abiertas[c] = true
		r.mu.Unlock()
		go func() {
			defer r.cerrar(c)
			if !r.paso() {
				return
			}
			s, err := net.Dial("tcp", r.destino)
			if err != nil {
				return
			}
			r.mu.Lock()
			r.abiertas[s] = true
			r.mu.Unlock()
			go func() { r.copiar(s, c); r.cerrar(s) }()
			r.copiar(c, s)
			r.cerrar(s)
		}()
	}
}

func (r *red) copiar(a, de net.Conn) {
	b := make([]byte, 32<<10)
	for {
		n, err := de.Read(b)
		r.mu.Lock()
		parada := r.modo == "muda"
		r.mu.Unlock()
		if !r.paso() {
			return
		}
		if parada && n > 0 && n < len(b) {
			// Si entre tanto se ha tirado la conexión, lo que no llegó a salir se pierde
			// con ella, como en una red de verdad.
			_ = de.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
			var errMas error
			for errMas == nil && n < len(b) {
				var mas int
				mas, errMas = de.Read(b[n:])
				n += mas
			}
			_ = de.SetReadDeadline(time.Time{})
			var plazo net.Error
			if errMas != nil && !(errors.As(errMas, &plazo) && plazo.Timeout()) {
				return
			}
		}
		if n > 0 {
			if _, errA := a.Write(b[:n]); errA != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (r *red) cerrar(c net.Conn) {
	r.mu.Lock()
	delete(r.abiertas, c)
	r.mu.Unlock()
	_ = c.Close()
}
