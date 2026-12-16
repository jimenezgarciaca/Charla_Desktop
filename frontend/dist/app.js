"use strict";

// Todo el texto que llega de otros usuarios se pinta con textContent, nunca como HTML.

const api = window.go.main.App;
const $ = (id) => document.getElementById(id);
const pantallas = ["cargando", "inicio", "verificar", "bloqueada", "lista"];

let adjuntos = { elementos: [], preparando: 0, error: "" }; // lo que se enviará con el siguiente mensaje

const s = {
  salas: [],
  sala: null,        // sala abierta
  mensajes: [],      // del más antiguo al más reciente
  siguiente: 0,      // posición desde la que pedir lo anterior
  hayMas: false,
  cortado: false,    // quedaba historial, pero falló al pedirlo
  cargando: false,
  turno: 0,          // cambia al abrir otra sala: descarta respuestas atrasadas
  leidos: new Map(), // último mensaje confirmado de cada sala
};

function el(tag, clase, texto) {
  const n = document.createElement(tag);
  if (clase) n.className = clase;
  if (texto !== undefined) n.textContent = texto;
  return n;
}

const error = (e) => (typeof e === "string" ? e : e?.message) || "Error desconocido";
const frase = (t) => t.charAt(0).toUpperCase() + t.slice(1);

let reloj = null;
function nota(texto) {
  $("nota").textContent = frase(texto);
  $("nota").hidden = false;
  clearTimeout(reloj);
  reloj = setTimeout(() => { $("nota").hidden = true; }, 5000);
}

function dialogo(titulo, texto, { si = "Aceptar", no = "Cancelar", informe } = {}) {
  const d = $("dialogo");
  $("d-titulo").textContent = titulo;
  $("d-texto").textContent = texto;
  $("d-informe").hidden = !informe;
  $("d-informe").textContent = informe || "";
  $("d-si").textContent = si;
  $("d-no").textContent = no;
  return new Promise((ok) => {
    const fin = (v) => { d.close(); ok(v); };
    $("d-si").onclick = () => fin(true);
    $("d-no").onclick = () => fin(false);
    d.oncancel = () => ok(false);
    d.showModal();
  });
}

// --- Fechas

const fHora = new Intl.DateTimeFormat("es", { hour: "2-digit", minute: "2-digit" });
const fDia = new Intl.DateTimeFormat("es", { weekday: "long", day: "numeric", month: "long" });
const fDiaAnio = new Intl.DateTimeFormat("es", { day: "numeric", month: "long", year: "numeric" });
const fSemana = new Intl.DateTimeFormat("es", { weekday: "short" });
const fCorta = new Intl.DateTimeFormat("es", { day: "numeric", month: "short" });

function diasAtras(ms) {
  const a = new Date(), b = new Date(ms);
  return Math.round((Date.UTC(a.getFullYear(), a.getMonth(), a.getDate()) - Date.UTC(b.getFullYear(), b.getMonth(), b.getDate())) / 864e5);
}
function nombreDia(ms) {
  const n = diasAtras(ms);
  if (n === 0) return "Hoy";
  if (n === 1) return "Ayer";
  return frase((new Date(ms).getFullYear() === new Date().getFullYear() ? fDia : fDiaAnio).format(ms));
}
function horaSala(ms) {
  const n = diasAtras(ms);
  if (n <= 0) return fHora.format(ms);
  if (n === 1) return "Ayer";
  return (n < 7 ? fSemana : fCorta).format(ms);
}

// --- Fotos. Se piden una vez y se quedan en memoria, no en la caché del motor web.

const fotos = new Map();
function foto(url) {
  if (!fotos.has(url)) {
    fotos.set(url, fetch(url).then(async (r) => {
      if (!r.ok) throw new Error();
      return URL.createObjectURL(await r.blob());
    }).catch(() => {
      setTimeout(() => fotos.delete(url), 600000);
      return "";
    }));
  }
  return fotos.get(url);
}
function olvidarFotos() {
  for (const p of fotos.values()) p.then((u) => u && URL.revokeObjectURL(u));
  fotos.clear();
}

// Imágenes de la sala abierta. Se piden al acercarse a la parte visible.

const imagenes = new Map();
const rutaImagen = (m) => `/imagen?sala=${encodeURIComponent(s.sala.id)}&evento=${encodeURIComponent(m.id)}`;
async function pedirImagen(url) {
  const r = await fetch(url);
  if (!r.ok) throw r.status;
  return URL.createObjectURL(await r.blob());
}
function imagen(url) {
  if (!imagenes.has(url)) {
    const p = pedirImagen(url);
    imagenes.set(url, p);
    p.catch(() => imagenes.delete(url));
  }
  return imagenes.get(url);
}
function conservarImagen(antes, ahora) {
  const p = imagenes.get(antes);
  if (!p) return;
  imagenes.delete(antes);
  imagenes.set(ahora, p);
}
function olvidarImagenes() {
  for (const p of imagenes.values()) p.then((u) => URL.revokeObjectURL(u), () => {});
  imagenes.clear();
}
const alAcercarse = new WeakMap();
const vigia = new IntersectionObserver((lista) => {
  for (const e of lista) {
    if (!e.isIntersecting) continue;
    vigia.unobserve(e.target);
    alAcercarse.get(e.target)?.();
  }
}, { root: $("mensajes"), rootMargin: "600px 0px" });

const segmentos = new Intl.Segmenter("es");
function inicial(nombre) {
  const limpio = nombre.replace(/^[\s@#!]+/, "");
  return ([...segmentos.segment(limpio)][0]?.segment ?? "?").toUpperCase();
}

function avatar({ nombre, color, url, chico }) {
  const n = el("span", `avatar c${color}${chico ? " chico" : ""}`, inicial(nombre));
  n.setAttribute("aria-hidden", "true");
  if (url) {
    foto(url).then((u) => {
      if (!u) return;
      const i = el("img");
      i.alt = "";
      i.src = u;
      n.append(i);
    });
  }
  return n;
}

// --- Sesión

let fase = "", conexion = "";
function pintarEstado(e) {
  for (const p of pantallas) $("p-" + p).hidden = p !== e.fase;
  $("i-aviso").textContent = e.aviso;
  $("i-aviso").hidden = !e.aviso;
  $("b-aviso").textContent = e.aviso;
  $("v-sinclaves").hidden = !e.sinClaves;
  $("m-usuario").textContent = e.usuario;
  $("sinred").hidden = e.conexion !== "error";
  if (e.conexion !== conexion) {
    conexion = e.conexion;
    if (s.sala) {
      if (conexion === "conectada") recuperar();
      novedades(); // los mensajes sin enviar cambian de estado con la conexión
    }
  }
  if (e.fase === fase) return;
  fase = e.fase;
  cerrarSala();
  cerrarMenu();
  if (fase === "lista") {
    refrescarSalas();
  } else {
    s.salas = [];
    s.leidos.clear();
    $("salas").replaceChildren();
    $("buscar").value = "";
    $("borrar-busqueda").hidden = true;
    olvidarFotos();
  }
  if (fase === "inicio") $("i-servidor").focus();
  if (fase === "verificar") $("v-clave").focus();
}

function formulario(id, campoError, accion) {
  $(id).addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const boton = $(id).querySelector("[type=submit]");
    $(campoError).hidden = true;
    boton.disabled = true;
    try {
      await accion();
    } catch (e) {
      $(campoError).textContent = frase(error(e)) + ".";
      $(campoError).hidden = false;
    } finally {
      boton.disabled = false;
    }
  });
}

formulario("f-inicio", "i-error", async () => {
  await api.Login($("i-servidor").value, $("i-usuario").value.trim(), $("i-clave").value);
  $("i-clave").value = "";
});

formulario("f-verificar", "v-error", async () => {
  await api.Verificar($("v-clave").value.trim());
  $("v-clave").value = "";
});

async function salir() {
  if (!await dialogo("Cerrar sesión", "Se borran los mensajes guardados en este equipo, que siguen en el servidor. Los pendientes de enviar se pierden.", { si: "Cerrar sesión" })) return;
  try {
    await api.Logout();
  } catch (e) {
    if (await dialogo("No se ha podido cerrar", `${frase(error(e))}. ¿Borrar los datos de este equipo de todas formas? La sesión seguirá abierta en el servidor.`, { si: "Borrar" })) await api.BorrarDatos();
  }
}
$("v-salir").onclick = salir;
$("b-borrar").onclick = async () => {
  if (await dialogo("Borrar los datos locales", "Tendrás que iniciar sesión y verificar de nuevo.", { si: "Borrar" })) api.BorrarDatos();
};

// --- Menú

function cerrarMenu() {
  $("menu").hidden = true;
  $("m-abrir").setAttribute("aria-expanded", "false");
}
$("m-abrir").onclick = () => {
  const abrir = $("menu").hidden;
  $("menu").hidden = !abrir;
  $("m-abrir").setAttribute("aria-expanded", String(abrir));
  if (abrir) $("m-diagnostico").focus();
};
document.addEventListener("pointerdown", (ev) => {
  if (!$("menu").hidden && !$("menu").contains(ev.target) && !$("m-abrir").contains(ev.target)) cerrarMenu();
});
$("menu").addEventListener("keydown", (ev) => {
  if (ev.key === "Escape") { cerrarMenu(); $("m-abrir").focus(); }
  if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
    ev.preventDefault();
    (document.activeElement === $("m-salir") ? $("m-diagnostico") : $("m-salir")).focus();
  }
});
$("m-salir").onclick = () => { cerrarMenu(); salir(); };
$("m-diagnostico").onclick = async () => {
  cerrarMenu();
  const informe = await api.Diagnostico(s.mensajes.length);
  if (await dialogo("Diagnóstico", "No incluye servidor, usuario ni mensajes.", { si: "Copiar", no: "Cerrar", informe })) {
    await api.Copiar(informe);
    nota("Informe copiado");
  }
};

// --- Salas

let refrescando = false, repetir = false;
async function refrescarSalas() {
  if (refrescando) { repetir = true; return; }
  refrescando = true;
  try {
    s.salas = await api.Salas();
    if (fase === "lista") pintarSalas();
  } catch (e) {
    if (fase === "lista") nota(error(e));
  } finally {
    refrescando = false;
    if (repetir) { repetir = false; refrescarSalas(); }
  }
}

const plano = (t) => t.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();

function pintarSalas() {
  const busca = plano($("buscar").value.trim());
  const enfocada = document.activeElement?.closest?.(".sala")?.dataset.id;
  const nodos = s.salas.filter((r) => plano(r.nombre).includes(busca)).map((r) => {
    const abierta = s.sala?.id === r.id;
    const sinLeer = abierta && leyendo() ? 0 : r.noLeidos;
    const b = el("button", "sala" + (sinLeer ? " pendiente" : ""));
    b.type = "button";
    b.dataset.id = r.id;
    if (abierta) b.setAttribute("aria-current", "true");
    const datos = el("span", "datos"), arriba = el("span", "linea"), abajo = el("span", "linea");
    arriba.append(el("span", "nombre", r.nombre), el("span", "hora", horaSala(r.hora)));
    abajo.append(el("span", "vista", r.vista));
    if (sinLeer) {
      const n = el("span", "num", sinLeer > 99 ? "99+" : sinLeer);
      n.setAttribute("aria-label", `${sinLeer} sin leer`);
      abajo.append(n);
    }
    datos.append(arriba, abajo);
    b.append(avatar({ nombre: r.nombre, color: r.color, url: r.avatar }), datos);
    b.onclick = () => abrirSala(r);
    return b;
  });
  if (!nodos.length) nodos.push(el("p", "", busca ? "Ninguna sala con ese nombre" : "Cargando salas…"));
  $("salas").replaceChildren(...nodos);
  if (enfocada) nodos.find((n) => n.dataset.id === enfocada)?.focus();
  const r = s.sala && s.salas.find((x) => x.id === s.sala.id);
  if (r) { s.sala = r; pintarCabecera(); }
}

$("buscar").addEventListener("input", () => {
  $("borrar-busqueda").hidden = !$("buscar").value;
  pintarSalas();
});
function borrarBusqueda() {
  $("buscar").value = "";
  $("borrar-busqueda").hidden = true;
  pintarSalas();
  $("buscar").focus();
}
$("borrar-busqueda").onclick = borrarBusqueda;
$("buscar").addEventListener("keydown", (ev) => {
  if (ev.key === "Escape") borrarBusqueda();
  if (ev.key === "Enter") $("salas").querySelector(".sala")?.click();
});

// --- Conversación

const caja = $("mensajes"), columna = $("columna");
const cercaDelFinal = () => caja.scrollHeight - caja.scrollTop - caja.clientHeight < 48;
const leyendo = () => s.sala && document.hasFocus() && cercaDelFinal();
function alFinal() { caja.scrollTop = caja.scrollHeight; $("bajar").hidden = true; }

function pintarCabecera() {
  const r = s.sala;
  $("c-nombre").textContent = r.nombre;
  $("c-candado").setAttribute("href", r.cifrada ? "#i-candado" : "#i-abierto");
  $("c-texto").textContent = (r.cifrada ? "Cifrada" : "Sin cifrar") + (r.miembros ? ` · ${r.miembros} ${r.miembros === 1 ? "miembro" : "miembros"}` : "");
}

function cerrarSala() {
  s.turno++;
  Object.assign(s, { sala: null, mensajes: [], siguiente: 0, hayMas: false, cortado: false, cargando: false });
  for (const i of ["c-cabecera", "redactar", "bajar", "barra"]) $(i).hidden = true;
  $("vacio").hidden = false;
  $("texto").value = "";
  if (adjuntos.elementos.length || adjuntos.preparando || adjuntos.error) api.VaciarBandeja();
  viendo();
  vigia.disconnect();
  columna.replaceChildren();
  olvidarImagenes();
}

async function abrirSala(r) {
  if (s.sala?.id === r.id) return;
  const borrador = $("texto").value.trim() || adjuntos.elementos.length || adjuntos.preparando;
  if (borrador && !await dialogo("Hay un mensaje sin enviar", "Si cambias de sala se pierde lo que has escrito o adjuntado.", { si: "Cambiar de sala", no: "Seguir aquí" })) return;
  cerrarSala();
  s.sala = r;
  pintarCabecera();
  $("c-cabecera").hidden = $("redactar").hidden = false;
  $("vacio").hidden = true;
  viendo();
  ajustar();
  pintarSalas();
  await anteriores(50);
  alFinal();
  marcarLeido();
  $("texto").focus();
}

// Direcciones https del texto, sin la puntuación que las sigue.
function conEnlaces(texto) {
  const f = document.createDocumentFragment();
  let fin = 0;
  for (const m of texto.matchAll(/https:\/\/[^\s<>"«»]+/gi)) {
    let u = m[0].replace(/[.,;:!?'’”*_]+$/, "");
    while (u.endsWith(")") && u.split(")").length > u.split("(").length) u = u.slice(0, -1).replace(/[.,;:!?]+$/, "");
    if (u.length < 12) continue;
    f.append(texto.slice(fin, m.index));
    const a = el("a", "", u);
    a.href = u;
    f.append(a);
    fin = m.index + u.length;
  }
  f.append(texto.slice(fin));
  return f;
}
// Un enlace nunca navega dentro de la ventana: Go comprueba la dirección y la abre fuera.
for (const tipo of ["click", "auxclick"]) {
  document.addEventListener(tipo, (ev) => {
    const a = ev.target.closest?.("a");
    if (!a) return;
    ev.preventDefault();
    if (ev.button < 2) api.AbrirEnlace(a.textContent).catch((e) => nota(error(e)));
  });
}

const mismoDia = (a, b) => new Date(a.hora).toDateString() === new Date(b.hora).toDateString();
const seguido = (a, b) => a && a.autorID === b.autorID && mismoDia(a, b);

function tamano(n) {
  if (!n) return "";
  const f = (x) => x.toLocaleString("es", { maximumFractionDigits: x < 10 ? 1 : 0 });
  return n < 1e3 ? `${n} B` : n < 1e6 ? `${f(n / 1e3)} kB` : n < 1e9 ? `${f(n / 1e6)} MB` : `${f(n / 1e9)} GB`;
}

// Archivos que se están descargando: sus botones siguen inactivos aunque se redibujen.
const descargando = new Map();
function botonesArchivo(m, ...otros) {
  const caja = el("span", "botones"), sala = s.sala.id;
  const boton = (nombre, f) => {
    const b = el("button", "accion", nombre);
    b.type = "button";
    b.onclick = f;
    return b;
  };
  const hacer = (texto, f) => async () => {
    descargando.set(m.id, texto);
    repintar(m);
    try { await f(); } catch (e) { nota(error(e)); }
    descargando.delete(m.id);
    repintar(m);
  };
  if (descargando.has(m.id)) {
    caja.append(el("span", "estado", descargando.get(m.id)));
    return caja;
  }
  caja.append(...otros);
  if (m.adjunto.abrible) caja.append(boton("Abrir", hacer("Descargando…", () => api.AbrirAdjunto(sala, m.id))));
  caja.append(boton("Guardar", hacer("Guardando…", () => guardar(sala, m.id))));
  return caja;
}
async function guardar(sala, id) {
  if (await api.GuardarAdjunto(sala, id)) nota("Archivo guardado");
}

function icono(id) {
  const n = document.createElementNS("http://www.w3.org/2000/svg", "svg"), u = document.createElementNS("http://www.w3.org/2000/svg", "use");
  u.setAttribute("href", id);
  n.append(u);
  return n;
}

// Un mensaje sin enviar todavía no está en el servidor: no hay nada que abrir ni guardar.
const local = (m) => m.id.startsWith("~");
const subidas = new Map(); // tanto por ciento subido de cada adjunto propio

function progreso(m) {
  const n = el("span", "subida"), parte = subidas.get(m.txn) ?? 0;
  n.setAttribute("role", "progressbar");
  n.setAttribute("aria-label", `Subiendo ${m.adjunto.nombre}`);
  n.setAttribute("aria-valuenow", String(parte));
  const b = el("span");
  b.style.width = parte + "%";
  n.append(b);
  return n;
}

function archivo(m, ...otros) {
  const n = el("div", "doc" + (local(m) ? " sinbotones" : "")), datos = el("span", "datos");
  const nombre = el("span", "nombre", m.adjunto.nombre);
  nombre.title = m.adjunto.nombre;
  datos.append(nombre, el("span", "tam", tamano(m.adjunto.tam)));
  const marca = el("span", "marca");
  marca.append(icono("#i-informe"));
  n.append(marca, datos);
  if (!local(m)) n.append(botonesArchivo(m, ...otros));
  return n;
}

// El hueco se reserva antes de cargar, con las medidas que dice el mensaje, para que la
// conversación no salte. Si no son ciertas, la imagen se ajusta dentro.
const LADO = 320;
function miniatura(m) {
  const { ancho, alto, nombre } = m.adjunto;
  const r = ancho && alto ? Math.min(Math.max(ancho / alto, 1 / 3), 3) : 4 / 3;
  const b = el("button", "foto");
  b.type = "button";
  b.setAttribute("aria-label", `Ver imagen: ${nombre}`);
  const w = Math.round(Math.min(r >= 1 ? LADO : LADO * r, Math.max(ancho || LADO, 120)));
  b.style.width = w + "px";
  b.style.aspectRatio = String(r);
  b.onclick = () => ver(m);
  alAcercarse.set(b, async () => {
    const turno = s.turno;
    try {
      const u = await imagen(rutaImagen(m));
      if (turno !== s.turno) return;
      const i = el("img");
      i.alt = nombre;
      i.draggable = false;
      i.src = u;
      b.replaceChildren(i);
    } catch (e) {
      if (turno !== s.turno || !b.isConnected) return;
      // 415: no es una imagen que se pueda mostrar. Lo demás es la red o el servidor.
      m.sinVista = e === 415 ? "formato" : "red";
      const pegado = cercaDelFinal(), abajo = caja.scrollHeight - caja.scrollTop;
      repintar(m);
      if (pegado) alFinal(); else caja.scrollTop = caja.scrollHeight - abajo;
    }
  });
  vigia.observe(b);
  return b;
}

function adjunto(m) {
  if (m.clase === "archivo" || m.sinVista === "formato") return archivo(m);
  if (!m.sinVista) return miniatura(m);
  const b = el("button", "accion", "Ver");
  b.type = "button";
  b.onclick = () => { delete m.sinVista; repintar(m); };
  return archivo(m, b);
}

// Al volver la conexión se pide de nuevo lo que falló: imágenes e historial.
function recuperar() {
  const pegado = cercaDelFinal(), abajo = caja.scrollHeight - caja.scrollTop;
  for (const m of s.mensajes) {
    if (m.sinVista !== "red") continue;
    delete m.sinVista;
    repintar(m);
  }
  if (pegado) alFinal(); else caja.scrollTop = caja.scrollHeight - abajo;
  if (s.cortado) {
    s.cortado = false;
    s.hayMas = true;
    if (caja.scrollTop < 400) anteriores(50);
  }
}

// --- Visor

let vista = "", vez = 0;
function ver(m) {
  const sala = s.sala.id;
  verImagen(rutaImagen(m), m.adjunto.nombre, local(m) ? null : () => guardar(sala, m.id).catch((e) => nota(error(e))));
}
async function verImagen(url, nombre, alGuardar) {
  const esta = ++vez, d = $("visor"), i = $("v-imagen");
  $("v-nombre").textContent = nombre;
  $("v-guardar").hidden = !alGuardar;
  $("v-guardar").onclick = alGuardar;
  i.alt = nombre;
  i.classList.remove("ampliada");
  i.removeAttribute("src");
  $("v-nota").textContent = "Cargando…";
  d.showModal();
  imagen(url).then((u) => { if (esta === vez && !vista) i.src = u; }, () => {});
  try {
    const u = await pedirImagen(url + "&grande=1");
    if (esta !== vez) { URL.revokeObjectURL(u); return; }
    vista = u;
    i.src = u;
    $("v-nota").textContent = "";
  } catch {
    if (esta === vez) $("v-nota").textContent = "No se ha podido cargar la imagen completa";
  }
}
$("visor").addEventListener("close", () => {
  vez++;
  $("v-imagen").removeAttribute("src");
  if (vista) URL.revokeObjectURL(vista);
  vista = "";
});
$("v-cerrar").onclick = () => $("visor").close();
$("v-imagen").onclick = (ev) => {
  const i = $("v-imagen"), r = i.getBoundingClientRect(), hoja = $("v-hoja");
  const x = (ev.clientX - r.left) / r.width, y = (ev.clientY - r.top) / r.height;
  i.classList.toggle("ampliada");
  const n = i.getBoundingClientRect(); // al ampliar, lo pulsado queda en el centro
  hoja.scrollTo(x * n.width - hoja.clientWidth / 2, y * n.height - hoja.clientHeight / 2);
};
$("v-hoja").onclick = (ev) => { if (ev.target === $("v-hoja")) $("visor").close(); };

function burbuja(m, primero) {
  const fallido = m.estado === "error", espera = m.estado === "pendiente";
  const subiendo = m.estado === "enviando" && m.adjunto;
  const fila = el("div", ["fila", m.clase, m.propio && "propio", primero && "primero", fallido && "fallido", espera && "espera", subiendo && "subiendo", m.estado === "enviando" && "enviando", m.editado && "editado", m.adjunto && !m.texto && "sinpie"].filter(Boolean).join(" "));
  if (!m.propio) fila.append(primero ? avatar({ nombre: m.autor, color: m.color, url: m.avatar, chico: true }) : el("span", "hueco"));
  if ((fallido || espera || subiendo) && m.txn) {
    const accion = (nombre, f) => {
      const b = el("button", "accion", nombre);
      b.type = "button";
      b.onclick = f;
      return b;
    };
    fila.append(
      accion("Descartar", async () => {
        try { await api.Descartar(m.txn); quitar(m); refrescarSalas(); } catch (e) { nota(error(e)); novedades(); }
      }));
    if (fallido) {
      fila.append(accion("Reintentar", async () => {
        m.estado = "enviando";
        repintar(m);
        try { await api.Reintentar(m.txn); } catch (e) { m.estado = "error"; repintar(m); nota(error(e)); }
      }));
    }
  }
  const b = el("div", "burbuja");
  if (!m.propio && primero) {
    const a = el("span", "autor", m.autor);
    a.title = m.autorID; // dos personas pueden usar el mismo nombre
    b.append(a);
  }
  if (m.adjunto) {
    const a = adjunto(m);
    b.append(a);
    if (subiendo) (a.classList.contains("doc") ? a : b).append(progreso(m));
  }
  const cuerpo = el("span", "cuerpo");
  cuerpo.append(m.clase === "texto" || m.adjunto ? conEnlaces(m.texto) : m.texto);
  const pie = fallido ? "Sin enviar" : espera ? "Pendiente de enviar" : (m.editado ? "editado · " : "") + fHora.format(m.hora) + (m.estado === "enviando" ? (subiendo && subidas.has(m.txn) ? ` · enviando ${subidas.get(m.txn)} %` : " · enviando") : "");
  b.append(cuerpo, el("span", "pie", pie));
  fila.append(b);
  return fila;
}

const clave = (m) => m.txn || m.id;
const nodos = new WeakMap();

// Vuelve a dibujar un mensaje en su sitio, según el que tenga ahora delante.
function repintar(m) {
  const viejo = nodos.get(m);
  if (!viejo) return;
  const nuevo = burbuja(m, !seguido(s.mensajes[s.mensajes.indexOf(m) - 1], m));
  nodos.set(m, nuevo);
  viejo.replaceWith(nuevo);
}

function quitar(m) {
  const i = s.mensajes.indexOf(m);
  if (i < 0) return;
  const nodo = nodos.get(m), dia = nodo.previousElementSibling, otro = s.mensajes[i + 1];
  if (dia?.className === "dia" && !(otro && mismoDia(m, otro))) dia.remove();
  nodo.remove();
  s.mensajes.splice(i, 1);
  if (otro) repintar(otro);
}

// Nodos de una lista de mensajes seguidos, con los separadores de día.
function tramo(lista, previo) {
  const f = document.createDocumentFragment();
  for (const m of lista) {
    if (!previo || !mismoDia(previo, m)) f.append(el("p", "dia", nombreDia(m.hora)));
    const n = burbuja(m, !seguido(previo, m));
    nodos.set(m, n);
    f.append(n);
    previo = m;
  }
  return f;
}

async function anteriores(limite) {
  if (s.cargando || !s.sala) return;
  const turno = s.turno;
  s.cargando = true;
  $("barra").hidden = false;
  try {
    const p = await api.Mensajes(s.sala.id, s.siguiente, limite);
    if (turno !== s.turno) return;
    s.siguiente = p.siguiente;
    s.hayMas = p.hayMas;
    const vistos = new Set(s.mensajes.map(clave));
    const nuevos = p.mensajes.filter((m) => !vistos.has(clave(m)));
    // Se conserva la posición: lo que se estaba leyendo no se mueve.
    const abajo = caja.scrollHeight - caja.scrollTop;
    const primero = s.mensajes[0];
    if (primero && nuevos.length && mismoDia(nuevos.at(-1), primero)) columna.firstElementChild.remove(); // su separador de día
    columna.prepend(tramo(nuevos, null));
    s.mensajes = nuevos.concat(s.mensajes);
    if (primero && nuevos.length) repintar(primero);
    caja.scrollTop = caja.scrollHeight - abajo;
  } catch (e) {
    if (turno === s.turno) { s.hayMas = false; s.cortado = true; nota(error(e)); }
  } finally {
    if (turno === s.turno) { s.cargando = false; $("barra").hidden = true; }
  }
}

function unir(lista) {
  const hay = new Map();
  for (const m of s.mensajes) { hay.set(clave(m), m); hay.set(m.id, m); }
  const nuevos = [];
  for (const m of lista) {
    const viejo = hay.get(clave(m)) ?? hay.get(m.id);
    if (!viejo) { nuevos.push(m); continue; }
    if (["texto", "clase", "estado", "editado", "id", "autor", "avatar"].some((k) => viejo[k] !== m[k])) {
      // Al llegar al servidor cambia de identificador, pero la imagen es la misma.
      if (viejo.adjunto && viejo.id !== m.id) conservarImagen(rutaImagen(viejo), rutaImagen(m));
      Object.assign(viejo, m);
      repintar(viejo);
    }
  }
  return nuevos;
}

// Trae lo último y lo une a lo que hay: mensajes nuevos, descifrados, editados o enviados.
let uniendo = false, unirOtra = false;
async function novedades() {
  if (uniendo) { unirOtra = true; return; }
  uniendo = true;
  const turno = s.turno;
  try {
    let p = await api.Mensajes(s.sala.id, 0, 50);
    if (turno !== s.turno) return;
    const pegado = cercaDelFinal();
    const nuevos = unir(p.mensajes);
    if (nuevos.length) {
      columna.append(tramo(nuevos, s.mensajes.at(-1)));
      s.mensajes.push(...nuevos);
      if (!s.siguiente) s.siguiente = p.siguiente;
    }
    if (pegado) alFinal();
    else if (nuevos.length) $("bajar").hidden = false;
    marcarLeido();
    // Los que seguían ilegibles más arriba se miran también, por si ya hay clave.
    const ilegible = s.mensajes.find((m) => m.clase === "ilegible");
    for (let i = 0; ilegible && i < 10 && p.hayMas && p.siguiente > ilegible.fila; i++) {
      p = await api.Mensajes(s.sala.id, p.siguiente, 200);
      if (turno !== s.turno) return;
      const abajo = caja.scrollHeight - caja.scrollTop;
      unir(p.mensajes);
      caja.scrollTop = caja.scrollHeight - abajo;
    }
  } catch (e) {
    if (turno === s.turno) nota(error(e));
  } finally {
    uniendo = false;
    if (unirOtra) { unirOtra = false; if (s.sala) novedades(); }
  }
}

// Confirma la lectura cuando la ventana tiene el foco y se ve el final.
function marcarLeido() {
  if (!leyendo()) return;
  const m = s.mensajes.findLast((x) => !x.propio && x.id.startsWith("$"));
  if (!m || s.leidos.get(s.sala.id) === m.id) return;
  const sala = s.sala.id;
  s.leidos.set(sala, m.id);
  api.MarcarLeido(sala, m.id).catch(() => { if (s.leidos.get(sala) === m.id) s.leidos.delete(sala); });
  pintarSalas();
}
window.addEventListener("focus", () => { marcarLeido(); viendo(); });
window.addEventListener("blur", viendo);

// Go no avisa de los mensajes de la sala que se tiene delante.
let delante = "";
function viendo() {
  const sala = s.sala && document.hasFocus() ? s.sala.id : "";
  if (sala === delante) return;
  delante = sala;
  api.Viendo(sala);
}

caja.addEventListener("scroll", () => {
  $("bajar").hidden = !s.sala || cercaDelFinal();
  if (caja.scrollTop < 400 && s.hayMas && !s.cargando) anteriores(50);
  marcarLeido();
}, { passive: true });
$("bajar").onclick = () => { alFinal(); marcarLeido(); };
// Al cambiar el tamaño de la ventana, quien estaba al final sigue al final.
let altura = 0, estabaAlFinal = true;
new ResizeObserver(() => {
  if (estabaAlFinal && caja.clientHeight !== altura) alFinal();
  altura = caja.clientHeight;
}).observe(caja);
caja.addEventListener("scroll", () => { if (caja.clientHeight === altura) estabaAlFinal = cercaDelFinal(); }, { passive: true });

// --- Enviar

const avisados = new Map(); // último estado recibido de cada mensaje propio

function ajustar() {
  const t = $("texto");
  t.style.height = "48px";
  t.style.height = Math.min(Math.max(t.scrollHeight, 48), 174) + "px";
}
$("texto").addEventListener("input", () => { ajustar(); $("b-fallo").hidden = true; });
$("texto").addEventListener("keydown", (ev) => {
  // isComposing: una tilde o un carácter a medio escribir no envía el mensaje.
  if (ev.key === "Enter" && !ev.shiftKey && !ev.isComposing) {
    ev.preventDefault();
    $("redactar").requestSubmit();
  }
});
$("redactar").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const texto = $("texto").value, hayAdjuntos = adjuntos.elementos.length > 0;
  if (!s.sala || !texto.trim() && !hayAdjuntos) return;
  if (adjuntos.preparando) { nota("Espera a que se preparen los archivos"); return; }
  const turno = s.turno, sala = s.sala.id;
  $("texto").value = "";
  ajustar();
  try {
    // El texto va detrás, como un mensaje aparte: así se lee en cualquier cliente.
    if (hayAdjuntos) pintarEnviados(turno, await api.EnviarAdjuntos(sala));
    if (texto.trim()) pintarEnviados(turno, [await api.Enviar(sala, texto)]);
  } catch (e) {
    if (turno === s.turno && !$("texto").value) { $("texto").value = texto; ajustar(); }
    nota(error(e));
  }
});

function pintarEnviados(turno, lista) {
  if (turno !== s.turno) return;
  for (const m of lista) {
    m.estado = avisados.get(m.txn) ?? m.estado; // el aviso puede llegar antes que esta respuesta
    if (s.mensajes.some((x) => clave(x) === clave(m))) continue;
    columna.append(tramo([m], s.mensajes.at(-1)));
    s.mensajes.push(m);
  }
  alFinal();
}

// --- Adjuntar. La bandeja la lleva Go; aquí solo se dibuja.

function pintarBandeja(b) {
  if (!s.sala && b.elementos.length) { api.VaciarBandeja(); return; }
  const pegado = cercaDelFinal();
  adjuntos = b;
  $("b-fallo").hidden = !b.error;
  $("b-fallo").querySelector("span").textContent = b.error;
  const nodos = b.elementos.map((p) => {
    const n = el("div", p.clase === "imagen" ? "" : "suelto"), url = `/bandeja?id=${p.id}`;
    n.title = p.nombre;
    if (p.clase === "imagen") {
      const v = el("button", "ver"), i = el("img");
      v.type = "button";
      v.setAttribute("aria-label", `Ver ${p.nombre}`);
      v.onclick = () => verImagen(url, p.nombre, null);
      i.alt = "";
      i.draggable = false;
      i.src = url;
      v.append(i);
      n.append(v);
    } else {
      const marca = el("span", "marca"), datos = el("span", "datos");
      marca.append(icono("#i-informe"));
      datos.append(el("span", "nombre", p.nombre), el("span", "tam", tamano(p.tam)));
      n.append(marca, datos);
    }
    const q = el("button", "quitar"), x = el("span");
    q.type = "button";
    q.setAttribute("aria-label", `Quitar ${p.nombre}`);
    q.onclick = () => { api.QuitarAdjunto(p.id); $("texto").focus(); };
    x.append(icono("#i-cerrar"));
    q.append(x);
    n.append(q);
    return n;
  });
  if (b.preparando) nodos.push(el("div", "preparando", "Preparando…"));
  $("bandeja").replaceChildren(...nodos);
  $("bandeja").hidden = !nodos.length;
  $("bandeja").scrollTop = $("bandeja").scrollHeight;
  if (pegado) alFinal();
}

$("adjuntar").onclick = async () => {
  $("adjuntar").disabled = true; // un solo diálogo a la vez
  try { await api.ElegirAdjuntos(); } catch (e) { nota(error(e)); }
  $("adjuntar").disabled = false;
  $("texto").focus();
};

// Pegar una imagen o un archivo copiados. Si además hay texto, como al copiar de una hoja
// de cálculo, se pega el texto.
document.addEventListener("paste", (ev) => {
  const ficheros = [...(ev.clipboardData?.files ?? [])];
  if (!s.sala || !ficheros.length || document.querySelector("dialog[open]") || ev.clipboardData.getData("text/plain")) return;
  ev.preventDefault();
  for (const f of ficheros) {
    const r = new FileReader();
    r.onload = () => api.PegarAdjunto(f.name, r.result.slice(r.result.indexOf(",") + 1));
    r.onerror = () => nota("No se ha podido leer el portapapeles");
    r.readAsDataURL(f);
  }
  $("texto").focus();
});

// En Linux el motor web no entrega ni las imágenes ni los ficheros copiados: se los pide a Go.
let enLinux = false;
window.runtime.Environment().then((e) => { enLinux = e.platform === "linux"; });
$("texto").addEventListener("keydown", async (ev) => {
  if (!enLinux || !s.sala || ev.repeat) return;
  const pega = ev.ctrlKey && !ev.altKey && ev.key.toLowerCase() === "v" || ev.shiftKey && !ev.ctrlKey && ev.key === "Insert";
  if (!pega) return;
  ev.preventDefault();
  const texto = await api.PegarDelSistema();
  if (texto && document.activeElement === $("texto")) document.execCommand("insertText", false, texto); // se puede deshacer
});

// Arrastrar. Wails entrega las rutas a Go; esto solo enseña dónde se puede soltar.
window.runtime.OnFileDrop(() => {}, false);
const traeFicheros = (ev) => [...(ev.dataTransfer?.types ?? [])].some((t) => t === "Files" || t === "text/uri-list");
let quieto = null;
function dejarDeSoltar() { clearTimeout(quieto); $("soltar").hidden = true; }
window.addEventListener("dragover", (ev) => {
  if (!traeFicheros(ev)) return;
  ev.preventDefault();
  const si = s.sala && !document.querySelector("dialog[open]");
  ev.dataTransfer.dropEffect = si ? "copy" : "none";
  if (!si) return;
  $("soltar").querySelector("p").textContent = `Suelta para adjuntar en ${s.sala.nombre}`;
  $("soltar").hidden = false;
  clearTimeout(quieto);
  quieto = setTimeout(dejarDeSoltar, 1500); // por si no llega el aviso de que se ha ido
});
window.addEventListener("dragleave", (ev) => { if (!ev.relatedTarget) dejarDeSoltar(); });
window.addEventListener("drop", (ev) => {
  dejarDeSoltar();
  // Sin esto la ventana abre lo que se suelta y la app desaparece. Wails solo lo evita
  // cuando el tipo es «Files», y en Linux los ficheros llegan como «text/uri-list».
  if (traeFicheros(ev) || ev.target !== $("texto")) ev.preventDefault();
});

// --- Arranque

window.runtime.EventsOn("bandeja", (b) => { dejarDeSoltar(); pintarBandeja(b); });
window.runtime.EventsOn("subida", (e) => {
  subidas.set(e.txn, e.parte);
  const m = s.mensajes.find((x) => x.txn === e.txn), n = m && nodos.get(m);
  const barra = n?.querySelector(".subida");
  if (!barra) return;
  barra.setAttribute("aria-valuenow", String(e.parte));
  barra.firstElementChild.style.width = e.parte + "%";
  n.querySelector(".pie").textContent = `${fHora.format(m.hora)} · enviando ${e.parte} %`;
});

window.runtime.EventsOn("estado", pintarEstado);
window.runtime.EventsOn("abrir", async (id) => { // aviso pulsado
  if (fase !== "lista") return;
  if ($("visor").open) $("visor").close();
  if (!s.salas.some((r) => r.id === id)) await refrescarSalas();
  const r = s.salas.find((x) => x.id === id);
  if (r) abrirSala(r);
});
window.runtime.EventsOn("cambio", (c) => {
  if (fase !== "lista") return;
  refrescarSalas();
  if (s.sala && c.salas.includes(s.sala.id)) novedades();
});
window.runtime.EventsOn("envio", (e) => {
  avisados.set(e.txn, e.estado);
  subidas.delete(e.txn);
  const m = s.mensajes.find((x) => x.txn && x.txn === e.txn);
  if (!m) return;
  const estado = e.estado;
  if (m.estado === estado) return;
  const pegado = cercaDelFinal();
  m.estado = estado;
  repintar(m);
  if (pegado) alFinal();
});
api.Version().then((v) => { $("m-version").textContent = v; });
api.Estado().then((e) => { if (e.fase) pintarEstado(e); });
