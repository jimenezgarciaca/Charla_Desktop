"use strict";

// Interfaz de la prueba técnica. Todo el texto que llega de otros usuarios se pinta
// con textContent, nunca como HTML.

const api = window.go.main.App;
const $ = (id) => document.getElementById(id);
const pantallas = ["cargando", "inicio", "verificar", "bloqueada", "lista"];

const s = {
  sala: null,        // sala abierta
  mensajes: [],      // ordenados: primero los del historial, al final los pendientes
  siguiente: 0,
  hayMas: false,
  cargando: false,
  turno: 0,          // cambia al abrir otra sala: descarta respuestas atrasadas
  medidas: {},
};

const hora = new Intl.DateTimeFormat("es", { hour: "2-digit", minute: "2-digit" });
const dia = new Intl.DateTimeFormat("es", { weekday: "long", day: "numeric", month: "long", year: "numeric" });
const corta = new Intl.DateTimeFormat("es", { day: "numeric", month: "short" });

function el(tag, clase, texto) {
  const n = document.createElement(tag);
  if (clase) n.className = clase;
  if (texto !== undefined) n.textContent = texto;
  return n;
}

const error = (e) => (typeof e === "string" ? e : e?.message) || "Error desconocido";

let reloj = null;
function nota(texto) {
  $("nota").textContent = texto;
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

// --- Sesión

let fase = "";
function pintarEstado(e) {
  for (const p of pantallas) $("p-" + p).hidden = p !== e.fase;
  $("i-aviso").textContent = e.aviso;
  $("i-aviso").hidden = !e.aviso;
  $("b-aviso").textContent = e.aviso;
  $("v-sinclaves").hidden = !e.sinClaves;
  $("conexion").textContent = { conectada: "", esperando: "Conectando…", error: "Sin conexión" }[e.conexion] ?? "Conectando…";
  if (e.fase !== fase) {
    fase = e.fase;
    if (fase === "lista") refrescarSalas();
    else cerrarSala();
    if (fase === "inicio") $("i-servidor").focus();
    if (fase === "verificar") $("v-clave").focus();
  }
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
      $(campoError).textContent = error(e);
      $(campoError).hidden = false;
    } finally {
      boton.disabled = false;
    }
  });
}

formulario("f-inicio", "i-error", async () => {
  const clave = $("i-clave").value;
  await api.Login($("i-servidor").value, $("i-usuario").value.trim(), clave);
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
    if (await dialogo("No se ha podido cerrar", `${error(e)}. ¿Borrar los datos de este equipo de todas formas? La sesión seguirá abierta en el servidor.`, { si: "Borrar" })) await api.BorrarDatos();
  }
}
$("m-salir").onclick = salir;
$("v-salir").onclick = salir;
$("b-borrar").onclick = async () => {
  if (await dialogo("Borrar los datos locales", "Tendrás que iniciar sesión y verificar de nuevo.", { si: "Borrar" })) api.BorrarDatos();
};

$("m-diagnostico").onclick = async () => {
  const medidas = Object.entries(s.medidas).map(([k, v]) => `${k} ${v}`).join("; ") || "sin medidas";
  const informe = await api.Diagnostico(`${s.mensajes.length} mensajes pintados; ${medidas}`);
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
    pintarSalas(await api.Salas());
  } catch (e) {
    if (fase === "lista") nota(error(e));
  } finally {
    refrescando = false;
    if (repetir) { repetir = false; refrescarSalas(); }
  }
}

function pintarSalas(salas) {
  const hoy = new Date().toDateString();
  $("salas").replaceChildren(...salas.map((r) => {
    const b = el("button", "sala");
    const f = new Date(r.hora);
    b.type = "button";
    b.setAttribute("role", "option");
    b.setAttribute("aria-selected", String(s.sala?.id === r.id));
    b.append(el("b", "", r.nombre), el("span", "hora", f.toDateString() === hoy ? hora.format(f) : corta.format(f)), el("span", "vista", r.vista));
    if (r.noLeidos) b.append(el("span", "num", r.noLeidos > 99 ? "99+" : r.noLeidos));
    b.onclick = () => abrirSala(r);
    return b;
  }));
  if (!salas.length) $("salas").append(el("p", "vacio", "Cargando salas…"));
}

function cerrarSala() {
  s.turno++;
  Object.assign(s, { sala: null, mensajes: [], siguiente: 0, hayMas: false, cargando: false });
  $("c-nombre").textContent = $("c-cifrada").textContent = "";
  for (const i of ["c-mil", "c-inventados", "redactar", "bajar", "barra"]) $(i).hidden = true;
  $("mensajes").replaceChildren(el("p", "vacio", "Elige una sala"));
}

async function abrirSala(r) {
  if (s.sala?.id === r.id) return;
  cerrarSala();
  s.sala = r;
  $("c-nombre").textContent = r.nombre;
  $("c-cifrada").textContent = r.cifrada ? "Cifrada de extremo a extremo" : "Sin cifrar";
  for (const i of ["c-mil", "c-inventados", "redactar"]) $(i).hidden = false;
  $("mensajes").replaceChildren();
  for (const b of $("salas").children) b.setAttribute("aria-selected", "false");
  refrescarSalas();
  await anteriores(50);
  alFinal();
  $("texto").focus();
}

// --- Mensajes

const caja = $("mensajes");
const cercaDelFinal = () => caja.scrollHeight - caja.scrollTop - caja.clientHeight < 48;
function alFinal() { caja.scrollTop = caja.scrollHeight; $("bajar").hidden = true; }

function burbuja(m) {
  const fila = el("div", `fila ${m.clase}${m.propio ? " propio" : ""}`);
  const b = el("div", "burbuja");
  if (!m.propio) b.append(el("span", "autor", m.autor));
  b.append(el("span", "cuerpo", m.texto));
  const marca = { enviando: " · enviando", error: " · sin enviar" }[m.estado] ?? "";
  b.append(el("span", "pie", (m.editado ? "editado · " : "") + hora.format(m.hora) + marca));
  if (m.estado === "error" && m.txn) {
    const r = el("button", "reintentar", "Reintentar");
    r.type = "button";
    r.onclick = async () => {
      m.estado = "enviando";
      repintar(m);
      try { await api.Reintentar(m.txn); } catch (e) { m.estado = "error"; repintar(m); nota(error(e)); }
    };
    b.append(r);
  }
  fila.append(b);
  return fila;
}

const clave = (m) => m.txn || m.id;
const nodos = new WeakMap();

function repintar(m) {
  const viejo = nodos.get(m);
  const nuevo = burbuja(m);
  nodos.set(m, nuevo);
  viejo?.replaceWith(nuevo);
}

// Nodos de una lista de mensajes seguidos, con los separadores de día.
function tramo(lista, anterior) {
  const f = document.createDocumentFragment();
  let previo = anterior ? new Date(anterior.hora).toDateString() : "";
  for (const m of lista) {
    const d = new Date(m.hora).toDateString();
    if (d !== previo) f.append(el("p", "dia", dia.format(m.hora)));
    previo = d;
    const n = burbuja(m);
    nodos.set(m, n);
    f.append(n);
  }
  return f;
}

async function anteriores(limite) {
  if (s.cargando || !s.sala) return false;
  const turno = s.turno;
  s.cargando = true;
  $("barra").hidden = false;
  try {
    const p = await api.Mensajes(s.sala.id, s.siguiente, limite);
    if (turno !== s.turno) return false;
    const avanza = p.siguiente !== s.siguiente;
    s.siguiente = p.siguiente;
    s.hayMas = p.hayMas && avanza;
    const vistos = new Set(s.mensajes.map(clave));
    const nuevos = p.mensajes.filter((m) => !vistos.has(clave(m)));
    // Se conserva la posición: lo que se estaba leyendo no se mueve.
    const alto = caja.scrollHeight, arriba = caja.scrollTop;
    const primero = s.mensajes[0];
    if (primero && nuevos.length && caja.firstChild?.className === "dia" &&
        new Date(primero.hora).toDateString() === new Date(nuevos.at(-1).hora).toDateString()) caja.firstChild.remove();
    caja.prepend(tramo(nuevos, null));
    s.mensajes = nuevos.concat(s.mensajes);
    caja.scrollTop = arriba + caja.scrollHeight - alto;
    return true;
  } catch (e) {
    if (turno === s.turno) nota(error(e));
    return false;
  } finally {
    if (turno === s.turno) { s.cargando = false; $("barra").hidden = true; }
  }
}

// Trae lo último y lo une a lo que hay: mensajes nuevos, descifrados, editados o enviados.
let uniendo = false, unirOtra = false;
async function novedades() {
  if (uniendo) { unirOtra = true; return; }
  uniendo = true;
  const turno = s.turno;
  try {
    const n = Math.min(200, Math.max(50, s.mensajes.filter((m) => m.clase === "ilegible").length * 2));
    const p = await api.Mensajes(s.sala.id, 0, n);
    if (turno !== s.turno) return;
    const pegado = cercaDelFinal();
    const hay = new Map(s.mensajes.map((m) => [clave(m), m]));
    const nuevos = [];
    for (const m of p.mensajes) {
      const viejo = hay.get(clave(m)) ?? hay.get(m.id);
      if (!viejo) { nuevos.push(m); continue; }
      if (["texto", "clase", "estado", "editado", "id"].some((k) => viejo[k] !== m[k])) {
        Object.assign(viejo, m);
        repintar(viejo);
      }
    }
    if (nuevos.length) {
      caja.append(tramo(nuevos, s.mensajes.at(-1)));
      s.mensajes.push(...nuevos);
    }
    if (pegado) alFinal();
    else if (nuevos.length) $("bajar").hidden = false;
  } catch (e) {
    if (turno === s.turno) nota(error(e));
  } finally {
    uniendo = false;
    if (unirOtra) { unirOtra = false; if (s.sala) novedades(); }
  }
}

caja.addEventListener("scroll", () => {
  $("bajar").hidden = cercaDelFinal();
  if (caja.scrollTop < 200 && s.hayMas && !s.cargando) anteriores(50);
}, { passive: true });
$("bajar").onclick = alFinal;

// --- Enviar

function ajustar() {
  const t = $("texto"), pegado = cercaDelFinal();
  t.style.height = "auto";
  t.style.height = Math.min(t.scrollHeight + 2, 168) + "px";
  if (pegado) caja.scrollTop = caja.scrollHeight; // que el campo al crecer no tape lo último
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
    if (turno !== s.turno || s.mensajes.some((x) => clave(x) === clave(m))) return;
    caja.append(tramo([m], s.mensajes.at(-1)));
    s.mensajes.push(m);
    alFinal();
  } catch (e) {
    if (turno === s.turno && !$("texto").value) { $("texto").value = texto; ajustar(); }
    nota(error(e));
  }
});

// --- Pruebas del motor web

$("c-mil").onclick = async () => {
  const t0 = performance.now(), antes = s.mensajes.length, turno = s.turno;
  while (turno === s.turno && s.mensajes.length < 1000 && s.hayMas && await anteriores(200));
  if (turno !== s.turno) return;
  s.medidas["carga"] = `${s.mensajes.length - antes} mensajes en ${Math.round(performance.now() - t0)} ms`;
  nota(`${s.mensajes.length} mensajes cargados${s.hayMas ? "" : " (no hay más)"}`);
};

const frases = [
  "¿Quedamos mañana a las nueve? 👍", "Añadí el camión a la lista, el ñandú no cabía.",
  "Una dirección muy larga: https://example.com/" + "ruta/".repeat(30),
  "Texto de varias líneas:\n— primera\n— segunda\n— tercera", "👩‍🚀🏳️‍🌈🇪🇸🧑🏽‍💻", "Vale",
  "Lorem ipsum dolor sit amet, consectetur adipiscing elit. ".repeat(6).trim(),
];
$("c-inventados").onclick = () => {
  const t0 = performance.now(), ahora = Date.now();
  const lista = Array.from({ length: 2000 }, (_, i) => ({
    id: "inventado-" + i + "-" + ahora, txn: "", autor: "Inventado", propio: i % 3 === 0, hora: ahora - (2000 - i) * 600000,
    texto: `${i + 1}. ${frases[i % frases.length]}`, clase: "texto", editado: false, estado: "",
  }));
  caja.append(tramo(lista, s.mensajes.at(-1)));
  s.mensajes.push(...lista);
  alFinal();
  void caja.offsetHeight;
  s.medidas["pintado"] = `2000 mensajes en ${Math.round(performance.now() - t0)} ms`;
  nota(`2000 mensajes inventados pintados en ${Math.round(performance.now() - t0)} ms. No se envían; desaparecen al cambiar de sala.`);
};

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
  if (m.estado !== estado) { m.estado = estado; repintar(m); }
});
api.Version().then((v) => { document.title = v; });
api.Estado().then((e) => { if (e.fase) pintarEstado(e); });
