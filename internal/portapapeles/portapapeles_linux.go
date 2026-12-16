package portapapeles

/*
#cgo pkg-config: gtk+-3.0
#include <gtk/gtk.h>

typedef struct {
	int tipo; // 0 nada, 1 texto, 2 ficheros (uno por línea), 3 imagen
	char *datos;
	gsize tam;
	gboolean listo;
	GMutex mutex;
	GCond cond;
} Lectura;

// Las funciones wait_for atienden el bucle de la ventana mientras esperan.
static gboolean leer(gpointer p) {
	Lectura *l = p;
	GtkClipboard *c = gtk_clipboard_get(GDK_SELECTION_CLIPBOARD);
	gchar **uris = gtk_clipboard_wait_for_uris(c);
	if (uris != NULL) {
		GString *s = g_string_new(NULL);
		for (gchar **u = uris; *u != NULL; u++) {
			gchar *f = g_filename_from_uri(*u, NULL, NULL); // NULL si no es de este equipo
			if (f != NULL && strchr(f, '\n') == NULL) {
				if (s->len > 0) g_string_append_c(s, '\n');
				g_string_append(s, f);
			}
			g_free(f);
		}
		g_strfreev(uris);
		l->tam = s->len;
		l->datos = g_string_free(s, FALSE);
		if (l->tam > 0) l->tipo = 2;
	}
	if (l->tipo == 0) {
		g_free(l->datos);
		l->datos = gtk_clipboard_wait_for_text(c);
		l->tam = l->datos != NULL ? strlen(l->datos) : 0;
		if (l->tam > 0) l->tipo = 1;
	}
	if (l->tipo == 0) {
		g_free(l->datos);
		l->datos = NULL;
		GtkSelectionData *d = gtk_clipboard_wait_for_contents(c, gdk_atom_intern_static_string("image/png"));
		if (d != NULL && gtk_selection_data_get_length(d) > 0) {
			l->tam = gtk_selection_data_get_length(d);
			l->datos = g_memdup2(gtk_selection_data_get_data(d), l->tam);
			l->tipo = 3;
		}
		if (d != NULL) gtk_selection_data_free(d);
	}
	if (l->tipo == 0) {
		GdkPixbuf *i = gtk_clipboard_wait_for_image(c);
		if (i != NULL && gdk_pixbuf_save_to_buffer(i, &l->datos, &l->tam, "png", NULL, NULL)) l->tipo = 3;
		if (i != NULL) g_object_unref(i);
	}
	g_mutex_lock(&l->mutex);
	l->listo = TRUE;
	g_cond_signal(&l->cond);
	g_mutex_unlock(&l->mutex);
	return G_SOURCE_REMOVE;
}

static void pedir(Lectura *l) {
	g_mutex_init(&l->mutex);
	g_cond_init(&l->cond);
	g_idle_add(leer, l);
	g_mutex_lock(&l->mutex);
	while (!l->listo) g_cond_wait(&l->cond, &l->mutex);
	g_mutex_unlock(&l->mutex);
	g_mutex_clear(&l->mutex);
	g_cond_clear(&l->cond);
}
*/
import "C"

import (
	"strings"
	"unsafe"
)

// Leer devuelve lo que hay en el portapapeles. Los ficheros van antes que el texto, porque
// al copiarlos también se copia su nombre; y el texto antes que la imagen, porque una hoja
// de cálculo ofrece los dos. No se puede llamar desde el hilo de la ventana.
func Leer() (c Contenido) {
	l := (*C.Lectura)(C.calloc(1, C.sizeof_Lectura))
	defer C.free(unsafe.Pointer(l))
	C.pedir(l)
	defer C.g_free(C.gpointer(unsafe.Pointer(l.datos)))
	datos := unsafe.Slice((*byte)(unsafe.Pointer(l.datos)), int(l.tam))
	switch l.tipo {
	case 1:
		c.Texto = string(datos)
	case 2:
		c.Ficheros = strings.Split(string(datos), "\n")
	case 3:
		c.Imagen = append(c.Imagen, datos...)
	}
	return c
}
