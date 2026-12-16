"use strict";

// Todo el texto que llega de otros usuarios se pinta con textContent, nunca como HTML.

const api = window.go.main.App;
const $ = (id) => document.getElementById(id);
const pantallas = ["cargando", "inicio", "verificar", "bloqueada", "lista"];

const s = {
  salas: [],
  sala: null,        // sala abierta
  mensajes: [],      // del más antiguo al más reciente
  siguiente: 0,      // posición desde la que pedir lo anterior
  hayMas: false,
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

let fase = "";
function pintarEstado(e) {
  for (const p of pantallas) $("p-" + p).hidden = p !== e.fase;
  $("i-aviso").textContent = e.aviso;
  $("i-aviso").hidden = !e.aviso;
  $("b-aviso").textContent = e.aviso;
  $("v-sinclaves").hidden = !e.sinClaves;
  $("m-usuario").textContent = e.usuario;
  $("sinred").hidden = e.conexion !== "error";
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
  if (!await dialogo("Cerrar sesión", "Se borran los mensajes guardados en este equipo. Siguen en el servidor.", { si: "Cerrar sesión" })) return;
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
  Object.assign(s, { sala: null, mensajes: [], siguiente: 0, hayMas: false, cargando: false });
  for (const i of ["c-cabecera", "redactar", "bajar", "barra"]) $(i).hidden = true;
  $("vacio").hidden = false;
  $("texto").value = "";
  columna.replaceChildren();
}

async function abrirSala(r) {
  if (s.sala?.id === r.id) return;
  const borrador = $("texto").value.trim();
  if (borrador && !await dialogo("Hay un mensaje sin enviar", "Si cambias de sala se pierde lo que has escrito.", { si: "Cambiar de sala", no: "Seguir aquí" })) return;
  cerrarSala();
  s.sala = r;
  pintarCabecera();
  $("c-cabecera").hidden = $("redactar").hidden = false;
  $("vacio").hidden = true;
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

function burbuja(m, primero) {
  const fallido = m.estado === "error";
  const fila = el("div", ["fila", m.clase, m.propio && "propio", primero && "primero", fallido && "fallido", m.estado === "enviando" && "enviando", m.editado && "editado"].filter(Boolean).join(" "));
  if (!m.propio) fila.append(primero ? avatar({ nombre: m.autor, color: m.color, url: m.avatar, chico: true }) : el("span", "hueco"));
  if (fallido && m.txn) {
    const accion = (nombre, f) => {
      const b = el("button", "accion", nombre);
      b.type = "button";
      b.onclick = f;
      return b;
    };
    fila.append(
      accion("Descartar", async () => {
        try { await api.Descartar(m.txn); quitar(m); refrescarSalas(); } catch (e) { nota(error(e)); }
      }),
      accion("Reintentar", async () => {
        m.estado = "enviando";
        repintar(m);
        try { await api.Reintentar(m.txn); } catch (e) { m.estado = "error"; repintar(m); nota(error(e)); }
      }));
  }
  const b = el("div", "burbuja");
  if (!m.propio && primero) {
    const a = el("span", "autor", m.autor);
    a.title = m.autorID; // dos personas pueden usar el mismo nombre
    b.append(a);
  }
  const cuerpo = el("span", "cuerpo");
  cuerpo.append(m.clase === "texto" ? conEnlaces(m.texto) : m.texto);
  const pie = fallido ? "Sin enviar" : (m.editado ? "editado · " : "") + fHora.format(m.hora) + (m.estado === "enviando" ? " · enviando" : "");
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
    if (turno === s.turno) { s.hayMas = false; nota(error(e)); }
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
window.addEventListener("focus", marcarLeido);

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

function ajustar() {
  const t = $("texto");
  t.style.height = "48px";
  t.style.height = Math.min(Math.max(t.scrollHeight, 48), 174) + "px";
}
$("texto").addEventListener("input", ajustar);
$("texto").addEventListener("keydown", (ev) => {
  // isComposing: una tilde o un carácter a medio escribir no envía el mensaje.
  if (ev.key === "Enter" && !ev.shiftKey && !ev.isComposing) {
    ev.preventDefault();
    $("redactar").requestSubmit();
  }
});
$("redactar").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const texto = $("texto").value;
  if (!texto.trim() || !s.sala) return;
  const turno = s.turno;
  $("texto").value = "";
  ajustar();
  try {
    const m = await api.Enviar(s.sala.id, texto);
    if (turno !== s.turno) return;
    if (!s.mensajes.some((x) => clave(x) === clave(m))) {
      columna.append(tramo([m], s.mensajes.at(-1)));
      s.mensajes.push(m);
    }
    alFinal();
  } catch (e) {
    if (turno === s.turno && !$("texto").value) { $("texto").value = texto; ajustar(); }
    nota(error(e));
  }
});

// --- Arranque

window.runtime.EventsOn("estado", pintarEstado);
window.runtime.EventsOn("cambio", (c) => {
  if (fase !== "lista") return;
  refrescarSalas();
  if (s.sala && c.salas.includes(s.sala.id)) novedades();
});
window.runtime.EventsOn("envio", (e) => {
  const m = s.mensajes.find((x) => x.txn && x.txn === e.txn);
  if (!m) return;
  const estado = e.error ? "error" : "enviado";
  if (m.estado === estado) return;
  const pegado = cercaDelFinal();
  m.estado = estado;
  repintar(m);
  if (pegado) alFinal();
});
api.Version().then((v) => { $("m-version").textContent = v; });
api.Estado().then((e) => { if (e.fase) pintarEstado(e); });
