package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/appinfo"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/avisos"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/chat"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/diag"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/portapapeles"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/secret"
)

// App expone a la interfaz los métodos de Go. Todo lo que se añada aquí queda al
// alcance del código JavaScript de la ventana.
type App struct {
	ctx  context.Context
	log  diag.Log
	chat *chat.Client

	avisos    chan any // chat.Aviso o chat.SinAviso
	mostrados atomic.Int64
}

// NewApp crea la aplicación.
func NewApp() *App { return &App{avisos: make(chan any, 100)} }

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	dir, err := directorio()
	if err != nil {
		a.log.Add("sin directorio de datos")
		dir = filepath.Join(os.TempDir(), "charla-desktop")
	}
	a.chat = chat.New(dir, secret.Keyring{}, &a.log, func(nombre string, datos any) {
		switch datos.(type) {
		case chat.Aviso, chat.SinAviso:
			select {
			case a.avisos <- datos:
			default: // el sistema no responde: mejor perder el aviso que parar los mensajes
			}
		default:
			runtime.EventsEmit(ctx, nombre, datos)
		}
	})
	// Las rutas de lo que se suelta en la ventana llegan aquí, no a la interfaz.
	runtime.OnFileDrop(ctx, func(_, _ int, rutas []string) {
		if len(rutas) > 0 {
			go a.chat.Adjuntar(ctx, rutas)
		}
	})
	go a.avisar(dir)
	go a.chat.Start(ctx)
}

// ServeHTTP da a la ventana las fotos de salas y personas y las imágenes de los mensajes.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if a.chat == nil {
		http.NotFound(w, r)
		return
	}
	a.chat.ServeHTTP(w, r)
}

func (a *App) shutdown(context.Context) {
	a.chat.Stop()
	cerrado, plazo := make(chan struct{}), time.After(2*time.Second)
	select {
	case a.avisos <- cerrado:
		select {
		case <-cerrado:
		case <-plazo:
		}
	case <-plazo:
	}
}

// avisar muestra los avisos del sistema, de uno en uno.
func (a *App) avisar(dir string) {
	var sistema *avisos.Sistema
	abrir := func() {
		var err error
		if sistema, err = avisos.Abrir(icon, dir, a.abrirSala); err != nil {
			a.log.Add("avisos: " + err.Error())
			sistema = nil
		}
	}
	abrir()
	for p := range a.avisos {
		if cerrado, ok := p.(chan struct{}); ok {
			if sistema != nil {
				sistema.Cerrar()
			}
			close(cerrado)
			return
		}
		if sistema == nil {
			abrir() // el escritorio pudo no estar listo al arrancar
		}
		if sistema == nil {
			continue
		}
		switch p := p.(type) {
		case chat.Aviso:
			if err := sistema.Mostrar(avisos.Aviso{Sala: p.Sala.String(), Titulo: p.Titulo, Texto: p.Texto, Sonido: p.Sonido}); err != nil {
				a.log.Add("aviso: " + err.Error())
			} else {
				a.mostrados.Add(1)
			}
		case chat.SinAviso:
			sistema.Quitar(p.Sala.String())
		}
	}
}

// abrirSala trae la ventana al frente con la sala del aviso pulsado.
func (a *App) abrirSala(sala string) {
	a.alFrente()
	runtime.EventsEmit(a.ctx, "abrir", sala)
}

func (a *App) alFrente() {
	runtime.WindowUnminimise(a.ctx)
	runtime.WindowShow(a.ctx)
}

// directorio es la carpeta de datos del usuario. En Windows, la local: la itinerante
// se puede copiar a otros equipos.
func directorio() (string, error) {
	if goruntime.GOOS == "windows" {
		base, err := os.UserCacheDir() // %LocalAppData%
		return filepath.Join(base, "Charla Desktop"), err
	}
	if base := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(base) {
		return filepath.Join(base, "charla-desktop"), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "charla-desktop"), err
}

// onSecondInstance trae al frente la ventana abierta cuando se lanza la app otra vez.
func (a *App) onSecondInstance(options.SecondInstanceData) {
	if a.ctx == nil {
		return
	}
	a.alFrente()
}

func (a *App) plazo(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.ctx, d)
}

// Version devuelve el nombre y la versión.
func (a *App) Version() string { return appinfo.Display() }

// Estado devuelve la situación de la sesión.
func (a *App) Estado() chat.Estado { return a.chat.Estado() }

// Login inicia sesión con contraseña.
func (a *App) Login(servidor, usuario, clave string) error {
	ctx, fin := a.plazo(2 * time.Minute)
	defer fin()
	return a.chat.Login(ctx, servidor, usuario, clave)
}

// Verificar usa la clave o la frase de recuperación.
func (a *App) Verificar(clave string) error {
	ctx, fin := a.plazo(2 * time.Minute)
	defer fin()
	return a.chat.Verificar(ctx, clave)
}

// Logout cierra la sesión y borra los datos locales.
func (a *App) Logout() error {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	return a.chat.Logout(ctx)
}

// BorrarDatos borra los datos locales sin avisar al servidor.
func (a *App) BorrarDatos() { a.chat.BorrarDatos() }

// Salas devuelve la lista de conversaciones.
func (a *App) Salas() ([]chat.Sala, error) {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	return a.chat.Salas(ctx)
}

// Mensajes devuelve un tramo del historial.
func (a *App) Mensajes(sala string, antes int64, limite int) (*chat.Pagina, error) {
	ctx, fin := a.plazo(time.Minute)
	defer fin()
	return a.chat.Mensajes(ctx, id.RoomID(sala), antes, limite)
}

// Enviar envía un mensaje de texto, en respuesta a otro si respondeA no está vacío.
func (a *App) Enviar(sala, texto, respondeA string, menciones []chat.Mencion) (*chat.Mensaje, error) {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	return a.chat.Enviar(ctx, id.RoomID(sala), texto, id.EventID(respondeA), menciones)
}

// Editar cambia el texto de un mensaje propio.
func (a *App) Editar(sala, evento, texto string, menciones []chat.Mencion) (*chat.Mensaje, error) {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	return a.chat.Editar(ctx, id.RoomID(sala), id.EventID(evento), texto, menciones)
}

// Reaccionar pone una reacción o retira la propia si ya estaba.
func (a *App) Reaccionar(sala, evento, clave string) (*chat.Mensaje, error) {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	return a.chat.Reaccionar(ctx, id.RoomID(sala), id.EventID(evento), clave)
}

// Releer devuelve los mensajes dados tal como están ahora.
func (a *App) Releer(sala string, eventos []id.EventID) ([]chat.Mensaje, error) {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	return a.chat.Releer(ctx, id.RoomID(sala), eventos)
}

// Cita pide al servidor un mensaje citado que no está en el equipo.
func (a *App) Cita(sala, evento string) (*chat.Cita, error) {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	return a.chat.Cita(ctx, id.RoomID(sala), id.EventID(evento))
}

// PrepararSala completa la lista de miembros de la sala que se abre.
func (a *App) PrepararSala(sala string) { go a.chat.PrepararSala(id.RoomID(sala)) }

// Sugerir devuelve los miembros que encajan con lo escrito tras la arroba.
func (a *App) Sugerir(sala, consulta string) ([]chat.Miembro, error) {
	ctx, fin := a.plazo(10 * time.Second)
	defer fin()
	return a.chat.Sugerir(ctx, id.RoomID(sala), consulta)
}

// Buscar busca mensajes en una sala, o en todas si sala está vacía.
func (a *App) Buscar(consulta, sala string) ([]chat.Resultado, error) {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	return a.chat.Buscar(ctx, consulta, id.RoomID(sala))
}

// Cobertura dice desde cuándo hay mensajes guardados de una sala.
func (a *App) Cobertura(sala string) (chat.Cobertura, error) {
	ctx, fin := a.plazo(10 * time.Second)
	defer fin()
	return a.chat.Cobertura(ctx, id.RoomID(sala))
}

// DescargarHistorial trae los mensajes anteriores de una sala para poder buscarlos.
func (a *App) DescargarHistorial(sala string) error {
	return a.chat.DescargarHistorial(id.RoomID(sala))
}

// DetenerHistorial para esa descarga.
func (a *App) DetenerHistorial(sala string) { a.chat.DetenerHistorial(id.RoomID(sala)) }

// ElegirAdjuntos pregunta qué ficheros enviar y los deja en la bandeja.
func (a *App) ElegirAdjuntos() error {
	rutas, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: "Adjuntar"})
	if err != nil {
		a.log.Add("diálogo de adjuntar: " + err.Error())
		return errors.New("no se ha podido abrir el diálogo de adjuntar")
	}
	if len(rutas) > 0 {
		a.chat.Adjuntar(a.ctx, rutas)
	}
	return nil
}

// PegarAdjunto deja en la bandeja un archivo del portapapeles.
func (a *App) PegarAdjunto(nombre, datos string) { a.chat.Pegar(a.ctx, nombre, datos) }

// PegarDelSistema deja en la bandeja la imagen o los ficheros del portapapeles. Si lo que
// hay es texto, lo devuelve. Solo se usa en Linux.
func (a *App) PegarDelSistema() string {
	p := portapapeles.Leer()
	switch {
	case len(p.Ficheros) > 0:
		a.chat.Adjuntar(a.ctx, p.Ficheros)
	case p.Imagen != nil:
		a.chat.PegarImagen(a.ctx, p.Imagen)
	}
	return p.Texto
}

// QuitarAdjunto saca un archivo de la bandeja.
func (a *App) QuitarAdjunto(adjunto string) { a.chat.QuitarAdjunto(adjunto) }

// VaciarBandeja descarta los archivos que no se han enviado.
func (a *App) VaciarBandeja() { a.chat.VaciarBandeja() }

// EnviarAdjuntos envía los archivos de la bandeja.
func (a *App) EnviarAdjuntos(sala string) ([]chat.Mensaje, error) {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	return a.chat.EnviarAdjuntos(ctx, id.RoomID(sala))
}

// MarcarLeido confirma la lectura hasta el mensaje dado.
func (a *App) MarcarLeido(sala, evento string) error {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	return a.chat.MarcarLeido(ctx, id.RoomID(sala), id.EventID(evento))
}

// Viendo indica la sala que se tiene delante, o "" si la ventana no está activa.
func (a *App) Viendo(sala string) { a.chat.Viendo(id.RoomID(sala)) }

// Descartar borra un mensaje que no se ha podido enviar.
func (a *App) Descartar(txn string) error {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	return a.chat.Descartar(ctx, txn)
}

// AbrirEnlace abre una dirección en el navegador o en el correo del sistema.
func (a *App) AbrirEnlace(direccion string) error {
	u, err := chat.EnlaceSeguro(direccion)
	if err != nil {
		return err
	}
	runtime.BrowserOpenURL(a.ctx, u)
	return nil
}

// Las descargas no pasan de esto.
const plazoDescarga = 30 * time.Minute

// AbrirAdjunto descarga el archivo de un mensaje y lo abre con la aplicación del sistema.
func (a *App) AbrirAdjunto(sala, evento string) error {
	ctx, fin := a.plazo(plazoDescarga)
	defer fin()
	ruta, err := a.chat.CopiaParaAbrir(ctx, id.RoomID(sala), id.EventID(evento))
	if err != nil {
		return err
	}
	return chat.AbrirFichero(ruta)
}

// GuardarAdjunto pregunta dónde guardar el archivo de un mensaje y lo descarga. Devuelve
// false si se cancela.
func (a *App) GuardarAdjunto(sala, evento string) (bool, error) {
	ctx, fin := a.plazo(plazoDescarga)
	defer fin()
	nombre, err := a.chat.NombreAdjunto(ctx, id.RoomID(sala), id.EventID(evento))
	if err != nil {
		return false, err
	}
	ruta, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "Guardar archivo",
		DefaultDirectory: descargas(),
		DefaultFilename:  nombre,
	})
	if err != nil {
		a.log.Add("diálogo de guardar: " + err.Error())
		return false, errors.New("no se ha podido abrir el diálogo de guardar")
	} else if ruta == "" {
		return false, nil
	}
	return true, a.chat.GuardarAdjunto(ctx, id.RoomID(sala), id.EventID(evento), ruta)
}

// descargas es la carpeta de descargas del usuario o, si no la hay, la personal.
func descargas() string {
	if goruntime.GOOS != "windows" {
		if b, err := exec.Command("xdg-user-dir", "DOWNLOAD").Output(); err == nil {
			if d := strings.TrimSpace(string(b)); esCarpeta(d) {
				return d
			}
		}
	}
	home, _ := os.UserHomeDir()
	if d := filepath.Join(home, "Downloads"); esCarpeta(d) {
		return d
	}
	return home
}

func esCarpeta(d string) bool {
	st, err := os.Stat(d)
	return err == nil && st.IsDir()
}

// Reintentar vuelve a enviar un mensaje que falló.
func (a *App) Reintentar(txn string) error {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	return a.chat.Reintentar(ctx, txn)
}

// Diagnostico devuelve el informe. pintados es el número de mensajes en la ventana.
func (a *App) Diagnostico(pintados int) string {
	ctx, fin := a.plazo(30 * time.Second)
	defer fin()
	datos := a.chat.Diagnostico(ctx)
	var m goruntime.MemStats
	goruntime.ReadMemStats(&m)
	datos = append(datos,
		[2]string{"Memoria de Go", fmt.Sprintf("%d MiB", m.Sys/(1<<20))},
		[2]string{"Mensajes en la ventana", fmt.Sprint(pintados)},
		[2]string{"Avisos mostrados", fmt.Sprint(a.mostrados.Load())},
	)
	return a.log.Report(appinfo.Display(), datos)
}

// Copiar deja un texto en el portapapeles.
func (a *App) Copiar(texto string) error { return runtime.ClipboardSetText(a.ctx, texto) }
