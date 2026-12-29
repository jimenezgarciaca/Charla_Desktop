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
  leido: 0,          // posición hasta la que han leído todos los demás, o 0
  responde: null,    // mensaje al que se responde
  edita: null,       // mensaje que se está editando
  borrador: null,    // lo que había escrito al empezar a editar
  menciones: [],     // personas elegidas con la arroba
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
  if (e.conexion !== conexion) {
    conexion = e.conexion;
    pintarConexion();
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
    buscarMensajes();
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

// Buscar mensajes en todas las salas, debajo de las salas que coinciden.
let hallados = [], relojBusca = null, vezBusca = 0;
function buscarMensajes() {
  clearTimeout(relojBusca);
  const esta = ++vezBusca, texto = $("buscar").value.trim();
  if (texto.length < 2) { hallados = []; return; }
  relojBusca = setTimeout(async () => {
    try {
      const r = await api.Buscar(texto, "");
      if (esta !== vezBusca) return;
      hallados = r;
      pintarSalas();
    } catch (e) {
      if (esta === vezBusca) nota(error(e));
    }
  }, 250);
}
function filaHallada(r, conSala) {
  const b = el("button", "hallado"), linea = el("span", "linea"), trozo = el("span", "trozo", r.antes);
  b.type = "button";
  linea.append(el("span", "quien", conSala ? `${r.nombre} · ${r.autor}` : r.autor), el("span", "hora", horaSala(r.hora)));
  trozo.append(el("mark", "", r.marca), r.despues);
  b.append(linea, trozo);
  b.onclick = async () => {
    const sala = s.salas.find((x) => x.id === r.sala);
    if (!sala) return;
    await abrirSala(sala);
    if (s.sala?.id === r.sala) irA(r.evento);
  };
  return b;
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
  if (busca && hallados.length) nodos.push(el("h2", "apartado", "Mensajes"), ...hallados.map((r) => filaHallada(r, true)));
  $("salas").replaceChildren(...nodos);
  if (enfocada) nodos.find((n) => n.dataset.id === enfocada)?.focus();
  const r = s.sala && s.salas.find((x) => x.id === s.sala.id);
  if (r) { s.sala = r; pintarCabecera(); }
}

$("buscar").addEventListener("input", () => {
  $("borrar-busqueda").hidden = !$("buscar").value;
  buscarMensajes();
  pintarSalas();
});
function borrarBusqueda() {
  $("buscar").value = "";
  $("borrar-busqueda").hidden = true;
  buscarMensajes();
  pintarSalas();
  $("buscar").focus();
}
$("borrar-busqueda").onclick = borrarBusqueda;
$("buscar").addEventListener("keydown", (ev) => {
  if (ev.key === "Escape") borrarBusqueda();
  if (ev.key === "Enter") $("salas").querySelector(".sala, .hallado")?.click();
});

// --- Conversación

const caja = $("mensajes"), columna = $("columna");
const cercaDelFinal = () => caja.scrollHeight - caja.scrollTop - caja.clientHeight < 48;
const leyendo = () => s.sala && document.hasFocus() && cercaDelFinal();
function alFinal() { caja.scrollTop = caja.scrollHeight; $("bajar").hidden = true; }

// Ejecuta un cambio en la conversación sin mover lo que se está leyendo.
function sinMover(f) {
  const pegado = cercaDelFinal(), arriba = caja.getBoundingClientRect().top;
  const ancla = pegado ? null : s.mensajes.find((m) => nodos.get(m)?.getBoundingClientRect().bottom > arriba);
  const antes = ancla && nodos.get(ancla).getBoundingClientRect().top;
  const r = f();
  if (pegado) alFinal();
  else if (ancla && nodos.get(ancla)) caja.scrollTop += nodos.get(ancla).getBoundingClientRect().top - antes;
  return r;
}

function pintarBarra() { $("barra").hidden = !(s.sala && (s.cargando || conexion === "")); }
function pintarConexion() {
  $("sinred").hidden = conexion !== "error";
  const n = s.mensajes.filter((m) => m.propio && m.estado !== "enviado").length;
  $("sr-texto").textContent = "Sin conexión con el servidor. Reintentando…" + (n ? ` · ${n} ${n === 1 ? "mensaje" : "mensajes"} sin enviar` : "");
  pintarBarra();
}

function pintarCabecera() {
  const r = s.sala;
  $("c-nombre").textContent = r.nombre;
  $("c-candado").setAttribute("href", r.cifrada ? "#i-candado" : "#i-abierto");
  $("c-texto").textContent = (r.cifrada ? "Cifrada" : "Sin cifrar") + (r.miembros ? ` · ${r.miembros} ${r.miembros === 1 ? "miembro" : "miembros"}` : "");
}

function cerrarSala() {
  s.turno++;
  Object.assign(s, { sala: null, mensajes: [], siguiente: 0, hayMas: false, cortado: false, cargando: false, leido: 0 });
  quitarContexto();
  s.menciones = [];
  sugerir();
  cerrarFlotantes();
  cerrarPanel();
  pintarConexion();
  for (const i of ["c-cabecera", "redactar", "bajar"]) $(i).hidden = true;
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
  const escrito = $("texto").value.trim();
  const borrador = escrito && escrito !== s.edita?.texto || adjuntos.elementos.length || adjuntos.preparando;
  if (borrador && !await dialogo("Hay un mensaje sin enviar", "Si cambias de sala se pierde lo que has escrito o adjuntado.", { si: "Cambiar de sala", no: "Seguir aquí" })) return;
  cerrarSala();
  s.sala = r;
  pintarCabecera();
  $("c-cabecera").hidden = $("redactar").hidden = false;
  $("vacio").hidden = true;
  viendo();
  ajustar();
  pintarSalas();
  api.PrepararSala(r.id);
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
    if (ev.button < 2) abrirEnlace(a);
  });
}

// Un texto que parece una dirección y lleva a otra se avisa antes de abrir.
async function abrirEnlace(a) {
  const url = a.dataset.url ?? a.textContent;
  try {
    const visto = a.textContent.trim().match(/^(?:https?:\/\/)?((?:[\w-]+\.)+[a-z]{2,})(?=[/:?#]|$)/i)?.[1];
    if (visto && url.startsWith("https:") && new URL(url).hostname !== new URL("https://" + visto).hostname
      && !await dialogo("El enlace lleva a otra dirección", `Se lee «${a.textContent.trim().slice(0, 200)}», pero abre ${url}`, { si: "Abrir" })) return;
    await api.AbrirEnlace(url);
  } catch (e) {
    nota(error(e));
  }
}

const ETIQUETAS = {
  negrita: "strong", cursiva: "em", tachado: "s", subrayado: "u", codigo: "code", bloque: "pre", cita: "blockquote",
  lista: "ul", numerada: "ol", elemento: "li", parrafo: "div", titulo: "div", salto: "br", enlace: "a", mencion: "span",
};
// Crea los elementos de un mensaje con formato a partir de lo que ha interpretado Go.
function conFormato(lista, literal) {
  const f = document.createDocumentFragment();
  for (const x of lista) {
    if (!x.t) { f.append(literal ? x.x : conEnlaces(x.x ?? "")); continue; }
    const n = el(ETIQUETAS[x.t] ?? "span", ["parrafo", "titulo"].includes(x.t) ? x.t : "");
    if (x.t === "enlace") {
      n.dataset.url = n.title = x.u;
      n.href = x.u;
    } else if (x.t === "mencion") {
      n.className = "mencion" + (x.m ? " mia" : "");
      n.title = x.u;
    }
    n.append(conFormato(x.n ?? [], literal || ["enlace", "mencion", "codigo", "bloque"].includes(x.t)));
    f.append(n);
  }
  return f;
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
  citasPerdidas.clear();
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

// Una marca cuando está en el servidor y dos cuando lo han leído todos los demás.
const esLeido = (m) => s.leido !== 0 && m.fila !== 0 && m.fila <= s.leido;
function pintarLeidos() {
  for (const m of s.mensajes) if (m.propio) nodos.get(m)?.classList.toggle("leido", esLeido(m));
}

function pie(m, clase) {
  const n = el("span", clase), subiendo = m.estado === "enviando" && m.adjunto;
  const edita = m.edicionTxn !== "";
  if (m.estado === "error") n.textContent = edita ? "Edición sin enviar" : "Sin enviar";
  else if (m.estado === "pendiente") n.textContent = edita ? "Edición pendiente de enviar" : "Pendiente de enviar";
  else {
    n.textContent = (m.editado ? "editado · " : "") + fHora.format(m.hora)
      + (m.estado !== "enviando" ? "" : subiendo && subidas.has(m.txn) ? ` · enviando ${subidas.get(m.txn)} %` : " · enviando");
    if (m.propio && m.estado === "enviado" && m.clase !== "eliminado") {
      for (const [id, c, t] of [["#i-enviado", "una", "Enviado"], ["#i-leido", "dos", "Leído"]]) {
        const i = icono(id);
        i.setAttribute("class", "marca-envio " + c);
        i.setAttribute("role", "img");
        i.setAttribute("aria-label", t);
        n.append(i);
      }
    }
  }
  return n;
}

// Mensaje citado. Si no está en el equipo se pide cuando va a verse.
const citasPerdidas = new Set();
function cita(m) {
  const q = m.cita, perdida = citasPerdidas.has(q.id);
  const b = el("button", "cita"), t = el("span", "", q.falta ? (perdida ? "Mensaje no disponible" : "Cargando…") : q.texto);
  b.type = "button";
  b.title = "Ir al mensaje citado";
  if (!q.falta) b.append(el("b", "", q.propio ? "Tú" : q.autor));
  b.append(t);
  b.onclick = () => irA(q.id);
  if (q.falta && !perdida) {
    const turno = s.turno, sala = s.sala.id;
    alAcercarse.set(b, async () => {
      let r = null;
      try { r = await api.Cita(sala, q.id); } catch { citasPerdidas.add(q.id); }
      if (turno !== s.turno) return;
      if (r) m.cita = r;
      sinMover(() => repintar(m));
    });
    vigia.observe(b);
  }
  return b;
}

function pastillas(m) {
  const n = el("div", "reacciones");
  for (const r of m.reacciones) {
    const b = el("button", "reaccion" + (r.mia ? " mia" : ""));
    b.type = "button";
    const mas = r.cuenta - r.quienes.length;
    b.title = r.quienes.join(", ") + (mas > 0 ? ` y ${mas} más` : "");
    b.setAttribute("aria-label", `${r.texto} ${r.cuenta}${r.mia ? ", incluida la tuya" : ""}`);
    b.setAttribute("aria-pressed", String(r.mia));
    b.append(el("span", "", r.texto), el("span", "", r.cuenta));
    b.onclick = () => reaccionar(m, r.clave);
    n.append(b);
  }
  return n;
}

const mensajeDe = new WeakMap(); // de cada fila, su mensaje
function burbuja(m, primero) {
  const fallido = m.estado === "error", espera = m.estado === "pendiente";
  const subiendo = m.estado === "enviando" && m.adjunto;
  const fila = el("div", ["fila", m.clase, m.propio && "propio", primero && "primero", fallido && "fallido", espera && "espera", subiendo && "subiendo", m.propio && esLeido(m) && "leido", m.adjunto && !m.texto && "sinpie"].filter(Boolean).join(" "));
  mensajeDe.set(fila, m);
  if (!m.propio) fila.append(primero ? avatar({ nombre: m.autor, color: m.color, url: m.avatar, chico: true }) : el("span", "hueco"));
  const txn = m.edicionTxn || m.txn; // una edición se descarta o se reintenta sin tocar el mensaje
  if ((fallido || espera || subiendo) && txn) {
    const accion = (nombre, f) => {
      const b = el("button", "accion", nombre);
      b.type = "button";
      b.onclick = f;
      return b;
    };
    fila.append(
      accion("Descartar", async () => {
        try {
          await api.Descartar(txn);
          if (m.edicionTxn) await releer([m.id]); else quitar(m);
          refrescarSalas();
          pintarConexion();
        } catch (e) { nota(error(e)); novedades(); }
      }));
    if (fallido) {
      fila.append(accion("Reintentar", async () => {
        m.estado = "enviando";
        repintar(m);
        try { await api.Reintentar(txn); } catch (e) { m.estado = "error"; repintar(m); nota(error(e)); }
      }));
    }
  }
  const bloque = el("div", "bloque"), b = el("div", "burbuja");
  if (!m.propio && primero) {
    const a = el("span", "autor", m.autor);
    a.title = m.autorID; // dos personas pueden usar el mismo nombre
    b.append(a);
  }
  if (m.cita) b.append(cita(m));
  if (m.adjunto) {
    const a = adjunto(m);
    b.append(a);
    if (subiendo) (a.classList.contains("doc") ? a : b).append(progreso(m));
  }
  const cuerpo = el("div", "cuerpo" + (m.formato ? " con-formato" : ""));
  cuerpo.append(m.formato ? conFormato(m.formato) : m.clase === "texto" || m.adjunto ? conEnlaces(m.texto) : m.texto);
  const hueco = pie(m, "hueco-pie");
  hueco.setAttribute("aria-hidden", "true");
  const ultimo = cuerpo.lastChild;
  (ultimo?.className === "parrafo" ? ultimo : cuerpo).append(hueco);
  b.append(cuerpo, pie(m, "pie"));
  bloque.append(b);
  if (m.reacciones?.length) bloque.append(pastillas(m));
  fila.append(bloque);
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
  pintarBarra();
  try {
    const p = await api.Mensajes(s.sala.id, s.siguiente, limite);
    if (turno !== s.turno) return;
    anteponer(p);
  } catch (e) {
    if (turno === s.turno) { s.hayMas = false; s.cortado = true; nota(error(e)); }
  } finally {
    if (turno === s.turno) { s.cargando = false; pintarBarra(); }
  }
}

function anteponer(p) {
  s.siguiente = p.siguiente;
  s.hayMas = p.hayMas;
  s.leido = p.leido;
  const vistos = new Set(s.mensajes.map(clave));
  const nuevos = p.mensajes.filter((m) => !vistos.has(clave(m)));
  // Se conserva la posición: lo que se estaba leyendo no se mueve.
  const abajo = caja.scrollHeight - caja.scrollTop;
  const primero = s.mensajes[0];
  if (primero && nuevos.length && mismoDia(nuevos.at(-1), primero)) columna.firstElementChild.remove(); // su separador de día
  columna.prepend(tramo(nuevos, null));
  s.mensajes = nuevos.concat(s.mensajes);
  if (primero && nuevos.length) repintar(primero);
  pintarLeidos();
  caja.scrollTop = caja.scrollHeight - abajo;
}

// Lleva a un mensaje. Si no está en la ventana, carga el historial hasta él.
const MAX_SALTO = 5000;
async function irA(id) {
  const turno = s.turno, estan = () => s.mensajes.find((x) => x.id === id);
  if (!estan() && s.hayMas) {
    while (s.cargando && turno === s.turno) await new Promise((ok) => setTimeout(ok, 50));
    if (turno !== s.turno) return;
    s.cargando = true;
    pintarBarra();
    try {
      let desde = s.siguiente, junto = [], p;
      do {
        p = await api.Mensajes(s.sala.id, desde, 200);
        if (turno !== s.turno) return;
        junto = p.mensajes.concat(junto);
        desde = p.siguiente;
      } while (p.hayMas && junto.length < MAX_SALTO && !p.mensajes.some((x) => x.id === id));
      anteponer({ ...p, mensajes: junto }); // de una vez: pintar cada tramo es más lento
    } catch (e) {
      if (turno === s.turno) nota(error(e));
      return;
    } finally {
      if (turno === s.turno) { s.cargando = false; pintarBarra(); }
    }
  }
  const m = estan();
  if (!m) { nota(s.hayMas ? "El mensaje es demasiado antiguo para llegar hasta él" : "El mensaje no está en el historial"); return; }
  const n = nodos.get(m);
  n.scrollIntoView({ block: "center" });
  n.classList.add("resaltado");
  setTimeout(() => nodos.get(m)?.classList.remove("resaltado"), 2500);
}

const huella = (m) => JSON.stringify([m.texto, m.clase, m.estado, m.editado, m.id, m.autor, m.avatar, m.edicionTxn, m.formato, m.cita, m.reacciones]);
function unir(lista) {
  const hay = new Map();
  for (const m of s.mensajes) { hay.set(clave(m), m); hay.set(m.id, m); }
  const nuevos = [];
  for (const m of lista) {
    const viejo = hay.get(clave(m)) ?? hay.get(m.id);
    if (!viejo) { nuevos.push(m); continue; }
    m.fila ||= viejo.fila;
    // Una cita ya pedida al servidor no se pierde con una respuesta anterior a ella.
    if (m.cita?.falta && viejo.cita && !viejo.cita.falta) m.cita = viejo.cita;
    if (huella(viejo) === huella(m)) {
      viejo.fila = m.fila; // cambia si se rehace el historial
    } else {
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
    s.leido = p.leido;
    const nuevos = sinMover(() => {
      const nuevos = unir(p.mensajes);
      if (nuevos.length) {
        columna.append(tramo(nuevos, s.mensajes.at(-1)));
        s.mensajes.push(...nuevos);
        if (!s.siguiente) s.siguiente = p.siguiente;
      }
      return nuevos;
    });
    pintarLeidos();
    pintarConexion();
    if (!pegado && nuevos.length) $("bajar").hidden = false;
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

// Vuelve a leer mensajes que han cambiado, estén donde estén, y los que los citan.
async function releer(ids) {
  if (!ids?.length || !s.sala) return;
  const que = new Set(ids), turno = s.turno;
  const lista = s.mensajes.filter((m) => que.has(m.id) || m.cita && que.has(m.cita.id)).map((m) => m.id);
  if (!lista.length) return;
  try {
    const r = await api.Releer(s.sala.id, lista);
    if (turno !== s.turno) return;
    sinMover(() => unir(r));
    pintarConexion();
  } catch (e) {
    if (turno === s.turno) nota(error(e));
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
$("texto").addEventListener("input", () => { ajustar(); sugerir(); $("b-fallo").hidden = true; });
$("texto").addEventListener("click", () => sugerir());
$("texto").addEventListener("keydown", (ev) => {
  if (teclaSugerencia(ev)) return;
  if (ev.key === "Escape" && !ev.isComposing) { cancelarContexto(); return; }
  // isComposing: una tilde o un carácter a medio escribir no envía el mensaje.
  if (ev.key === "Enter" && !ev.shiftKey && !ev.isComposing) {
    ev.preventDefault();
    $("redactar").requestSubmit();
  }
});
$("redactar").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const texto = $("texto").value, hayAdjuntos = adjuntos.elementos.length > 0;
  if (s.edita) { guardarEdicion(); return; }
  if (!s.sala || !texto.trim() && !hayAdjuntos) return;
  if (adjuntos.preparando) { nota("Espera a que se preparen los archivos"); return; }
  const turno = s.turno, sala = s.sala.id, responde = texto.trim() ? s.responde : null, menciones = s.menciones;
  $("texto").value = "";
  if (texto.trim()) { quitarContexto(); s.menciones = []; }
  sugerir();
  ajustar();
  try {
    // El texto va detrás, como un mensaje aparte: así se lee en cualquier cliente.
    if (hayAdjuntos) pintarEnviados(turno, await api.EnviarAdjuntos(sala));
    if (texto.trim()) pintarEnviados(turno, [await api.Enviar(sala, texto, responde?.id ?? "", menciones)]);
  } catch (e) {
    if (turno === s.turno && !$("texto").value && !s.edita) {
      $("texto").value = texto;
      s.menciones = menciones;
      if (responde) responder(responde);
      ajustar();
    }
    nota(error(e));
  }
});

// --- Responder y editar

const CORTOS = { imagen: "Imagen: ", archivo: "Archivo: " };
const resumen = (m) => m.texto || (CORTOS[m.clase] ?? "") + (m.adjunto?.nombre ?? "");
const actuable = (m) => m && m.id.startsWith("$") && m.clase !== "eliminado" && m.clase !== "ilegible";
const editable = (m) => actuable(m) && m.propio && m.clase === "texto";

function ponerContexto(icono, titulo, texto) {
  const pegado = cercaDelFinal();
  $("x-icono").setAttribute("href", icono);
  $("x-titulo").textContent = titulo;
  $("x-texto").textContent = texto;
  $("contexto").hidden = false;
  if (pegado) alFinal();
  $("texto").focus();
}
function quitarContexto() {
  s.responde = s.edita = s.borrador = null;
  $("contexto").hidden = true;
}
function responder(m) {
  if (s.edita) cancelarContexto();
  s.responde = m;
  ponerContexto("#i-responder", `Respondiendo a ${m.propio ? "ti" : m.autor}`, resumen(m));
}

// Personas mencionadas en un mensaje con formato, para no perderlas al editarlo.
function mencionesDe(lista) {
  const texto = (n) => (n.x ?? "") + (n.n ?? []).map(texto).join("");
  return (lista ?? []).flatMap((n) => n.t === "mencion" ? [{ nombre: texto(n), usuario: n.u }] : mencionesDe(n.n));
}
function editar(m) {
  const antes = s.edita ? s.borrador : { texto: $("texto").value, menciones: s.menciones, responde: s.responde };
  s.responde = null;
  s.edita = m;
  s.borrador = antes;
  s.menciones = mencionesDe(m.formato);
  $("texto").value = m.texto;
  ponerContexto("#i-editar", "Editando mensaje", m.texto);
  $("texto").setSelectionRange(m.texto.length, m.texto.length);
  sugerir();
  ajustar();
}
// Al dejar de editar vuelve lo que se estaba escribiendo.
function cancelarContexto() {
  const b = s.borrador;
  quitarContexto();
  if (b) {
    $("texto").value = b.texto;
    s.menciones = b.menciones;
    if (b.responde) responder(b.responde);
    ajustar();
  }
  sugerir();
}
$("x-cerrar").onclick = () => { cancelarContexto(); $("texto").focus(); };

async function guardarEdicion() {
  const m = s.edita, texto = $("texto").value, menciones = s.menciones, turno = s.turno;
  if (!texto.trim()) return;
  cancelarContexto();
  if (texto.trim() === m.texto) return;
  try {
    const r = await api.Editar(s.sala.id, m.id, texto, menciones);
    if (turno !== s.turno) return;
    sinMover(() => unir([r]));
    pintarConexion();
    refrescarSalas();
  } catch (e) {
    nota(error(e));
    if (turno !== s.turno || s.edita) return;
    editar(m);
    $("texto").value = texto;
    s.menciones = menciones;
    ajustar();
  }
}

// --- Menciones

let sugeridos = [], marcado = 0, arroba = -1, vezSugiere = 0;
function pintarSugerencias() {
  $("sugerencias").hidden = !sugeridos.length;
  $("sugerencias").replaceChildren(...sugeridos.map((p, i) => {
    const b = el("button"), datos = el("span", "datos");
    b.type = "button";
    b.setAttribute("role", "option");
    b.setAttribute("aria-selected", String(i === marcado));
    datos.append(el("span", "nombre", p.nombre), el("span", "usuario", p.usuario));
    b.append(avatar({ nombre: p.nombre, color: p.color, url: p.avatar, chico: true }), datos);
    b.onmousedown = (ev) => ev.preventDefault(); // el campo no pierde el cursor
    b.onclick = () => elegirMencion(p);
    return b;
  }));
}
// Si el cursor está justo detrás de «@algo», propone a quién mencionar.
async function sugerir() {
  const t = $("texto"), esta = ++vezSugiere;
  const m = s.sala && t.selectionStart === t.selectionEnd && t.value.slice(0, t.selectionStart).match(/(?:^|\s)@([^\s@]{0,40})$/);
  let r = [];
  if (m) {
    arroba = t.selectionStart - m[1].length - 1;
    try { r = await api.Sugerir(s.sala.id, m[1]); } catch { /* sin propuestas */ }
    if (esta !== vezSugiere) return;
  }
  if (!r.length && !sugeridos.length) return;
  sugeridos = r;
  marcado = 0;
  pintarSugerencias();
}
function elegirMencion(p) {
  const t = $("texto");
  t.focus();
  t.setSelectionRange(arroba, t.selectionStart);
  document.execCommand("insertText", false, p.nombre + " "); // se puede deshacer
  s.menciones.push({ nombre: p.nombre, usuario: p.usuario });
  sugerir();
}
function teclaSugerencia(ev) {
  if (!sugeridos.length || ev.isComposing) return false;
  if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
    marcado = (marcado + (ev.key === "ArrowDown" ? 1 : sugeridos.length - 1)) % sugeridos.length;
    pintarSugerencias();
  } else if (ev.key === "Enter" && !ev.shiftKey || ev.key === "Tab") {
    elegirMencion(sugeridos[marcado]);
  } else if (ev.key === "Escape") {
    vezSugiere++;
    sugeridos = [];
    pintarSugerencias();
  } else {
    return false;
  }
  ev.preventDefault();
  return true;
}

// --- Reaccionar

const RAPIDAS = ["👍", "❤️", "😂", "😮", "😢", "🙏"];
const pelada = (t) => t.replaceAll("\uFE0F", "");
async function reaccionar(m, clave) {
  const turno = s.turno;
  try {
    const r = await api.Reaccionar(s.sala.id, m.id, clave);
    if (turno === s.turno) sinMover(() => unir([r]));
  } catch (e) {
    nota(error(e));
  }
}

// --- Botones al pasar el ratón y menú con el botón derecho

function boton(id, nombre, f) {
  const b = el("button");
  b.type = "button";
  b.title = nombre;
  b.setAttribute("aria-label", nombre);
  b.append(icono(id));
  b.onclick = f;
  return b;
}
const acciones = el("div");
acciones.id = "acciones";
let sobre = null; // mensaje que tiene los botones
const bEditar = boton("#i-editar", "Editar", () => editar(sobre));
acciones.append(
  boton("#i-cara", "Reaccionar", (ev) => {
    const m = sobre, r = ev.currentTarget.getBoundingClientRect();
    abrirEmojis(r.left, r.bottom + 4, (e) => { cerrarFlotantes(); reaccionar(m, e); });
  }),
  boton("#i-responder", "Responder", () => responder(sobre)),
  bEditar);
function ponerAcciones(ev) {
  const fila = ev.target.closest?.(".fila"), m = fila && mensajeDe.get(fila);
  if (!actuable(m)) { acciones.remove(); return; }
  if (sobre === m && acciones.parentNode?.parentNode === fila) return;
  sobre = m;
  bEditar.hidden = !editable(m);
  fila.querySelector(".bloque").append(acciones);
}
columna.addEventListener("pointerover", ponerAcciones);
columna.addEventListener("focusin", ponerAcciones);
caja.addEventListener("pointerleave", () => acciones.remove());

function cerrarFlotantes() { $("menu-mensaje").hidden = $("emojis").hidden = true; }
function flotar(n, x, y) {
  cerrarFlotantes();
  n.hidden = false;
  const r = n.getBoundingClientRect();
  n.style.left = Math.max(8, Math.min(x, innerWidth - r.width - 8)) + "px";
  n.style.top = Math.max(8, Math.min(y, innerHeight - r.height - 8)) + "px";
}
document.addEventListener("pointerdown", (ev) => {
  if (!ev.target.closest?.(".flotante")) cerrarFlotantes();
});
for (const id of ["menu-mensaje", "emojis"]) {
  $(id).addEventListener("keydown", (ev) => {
    if (ev.key === "Escape") { cerrarFlotantes(); $("texto").focus(); }
  });
}
caja.addEventListener("scroll", cerrarFlotantes, { passive: true });

columna.addEventListener("contextmenu", (ev) => {
  const fila = ev.target.closest(".fila"), m = fila && mensajeDe.get(fila);
  // Con texto seleccionado se deja el menú del sistema, que permite copiar.
  if (!actuable(m) || !getSelection().isCollapsed) return;
  ev.preventDefault();
  const menu = $("menu-mensaje"), rapidas = el("div", "rapidas"), x = ev.clientX, y = ev.clientY;
  for (const e of RAPIDAS) {
    const mia = m.reacciones?.some((r) => r.mia && pelada(r.clave) === pelada(e));
    const b = el("button", mia ? "mia" : "", e);
    b.type = "button";
    b.setAttribute("aria-label", (mia ? "Quitar reacción " : "Reaccionar con ") + e);
    b.onclick = () => { cerrarFlotantes(); reaccionar(m, e); };
    rapidas.append(b);
  }
  rapidas.append(boton("#i-mas", "Más emojis", () => abrirEmojis(x, y, (e) => { cerrarFlotantes(); reaccionar(m, e); })));
  const opcion = (id, nombre, f) => {
    const b = el("button");
    b.type = "button";
    b.setAttribute("role", "menuitem");
    b.append(icono(id), nombre);
    b.onclick = () => { cerrarFlotantes(); f(m); };
    return b;
  };
  menu.replaceChildren(rapidas, opcion("#i-responder", "Responder", responder), ...(editable(m) ? [opcion("#i-editar", "Editar", editar)] : []));
  flotar(menu, x, y);
  menu.querySelector("[role=menuitem]").focus({ preventScroll: true });
});
$("menu-mensaje").addEventListener("keydown", (ev) => {
  const paso = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1 }[ev.key];
  if (!paso) return;
  ev.preventDefault();
  const b = [...$("menu-mensaje").querySelectorAll("button")];
  b[(b.indexOf(document.activeElement) + paso + b.length) % b.length].focus();
});

// --- Selector de emojis. Los datos se cargan la primera vez que se abre.

let gruposEmoji = null, alElegir = null;
async function abrirEmojis(x, y, f) {
  try {
    gruposEmoji ??= await (await fetch("emojis.json")).json();
  } catch {
    nota("No se han podido cargar los emojis");
    return;
  }
  alElegir = f;
  if (!$("e-grupos").childElementCount) {
    $("e-grupos").append(...gruposEmoji.map((g, i) => {
      const b = el("button", "", g.emojis[0][0]);
      b.type = "button";
      b.title = g.nombre;
      b.setAttribute("aria-label", g.nombre);
      b.onclick = () => {
        if ($("e-buscar").value) { $("e-buscar").value = ""; pintarEmojis(); }
        const n = $("e-lista").children[i];
        $("e-lista").scrollTop = n.offsetTop;
      };
      return b;
    }));
  }
  if ($("e-buscar").value || !$("e-lista").childElementCount) {
    $("e-buscar").value = "";
    pintarEmojis();
  }
  flotar($("emojis"), x, y);
  $("e-lista").scrollTop = 0;
  $("e-buscar").focus();
}
function pintarEmojis() {
  const busca = plano($("e-buscar").value.trim()).split(/\s+/).filter(Boolean);
  const grupos = gruposEmoji.map((g) => ({ nombre: g.nombre, emojis: busca.length ? g.emojis.filter((e) => busca.every((p) => e[2].includes(p))) : g.emojis })).filter((g) => g.emojis.length);
  $("e-lista").replaceChildren(...grupos.map((g) => {
    const n = el("div", "grupo"), r = el("div", "rejilla");
    n.style.containIntrinsicSize = `auto ${28 + Math.ceil(g.emojis.length / 8) * 40}px`;
    for (const [e, nombre] of g.emojis) {
      const b = el("button", "", e);
      b.type = "button";
      b.title = nombre;
      b.dataset.emoji = e;
      r.append(b);
    }
    n.append(el("h3", "", g.nombre), r);
    return n;
  }));
  if (!grupos.length) $("e-lista").append(el("p", "", "Ningún emoji con ese nombre"));
}
$("e-buscar").addEventListener("input", pintarEmojis);
$("e-buscar").addEventListener("keydown", (ev) => {
  if (ev.key === "Enter") { ev.preventDefault(); $("e-lista").querySelector("button")?.click(); }
});
$("e-lista").addEventListener("click", (ev) => {
  const e = ev.target.closest("button")?.dataset.emoji;
  if (e) alElegir(e);
});
$("cara").onclick = () => {
  const r = $("cara").getBoundingClientRect(), t = $("texto");
  let ini = t.selectionStart, fin = t.selectionEnd;
  abrirEmojis(r.right - 352, r.top - 368, (e) => {
    // No se cierra: se pueden poner varios seguidos.
    t.focus();
    t.setSelectionRange(ini, fin);
    document.execCommand("insertText", false, e);
    ini = fin = t.selectionStart;
  });
};

// --- Buscar en la conversación

let relojPanel = null, vezPanel = 0;
function cerrarPanel() {
  $("panel").hidden = true;
  $("panel").parentNode.classList.remove("con-panel");
  $("q-buscar").value = "";
  clearTimeout(relojPanel);
  vezPanel++;
}
function abrirPanel() {
  if (!s.sala || document.querySelector("dialog[open]")) return;
  if ($("panel").hidden) {
    const pegado = cercaDelFinal();
    $("panel").hidden = false;
    $("panel").parentNode.classList.add("con-panel");
    if (pegado) alFinal();
    buscarAqui();
    api.Cobertura(s.sala.id).then(pintarCobertura, () => {});
  }
  $("q-buscar").focus();
  $("q-buscar").select();
}
$("b-abrir").onclick = () => { if ($("panel").hidden) abrirPanel(); else cerrarPanel(); };
$("q-cerrar").onclick = () => { cerrarPanel(); $("texto").focus(); };
$("panel").addEventListener("keydown", (ev) => { if (ev.key === "Escape") { cerrarPanel(); $("texto").focus(); } });
$("q-buscar").addEventListener("input", buscarAqui);
$("q-buscar").addEventListener("keydown", (ev) => { if (ev.key === "Enter") $("q-lista").querySelector(".hallado")?.click(); });
document.addEventListener("keydown", (ev) => {
  if ((ev.ctrlKey || ev.metaKey) && !ev.altKey && ev.key.toLowerCase() === "f" && s.sala) { ev.preventDefault(); abrirPanel(); }
});
function buscarAqui() {
  clearTimeout(relojPanel);
  const esta = ++vezPanel, texto = $("q-buscar").value.trim();
  if (texto.length < 2) {
    $("q-cuenta").textContent = "Escribe al menos dos letras";
    $("q-lista").replaceChildren();
    return;
  }
  relojPanel = setTimeout(async () => {
    try {
      const r = await api.Buscar(texto, s.sala.id);
      if (esta !== vezPanel) return;
      $("q-cuenta").textContent = !r.length ? "Sin resultados en esta sala" : r.length === 1 ? "1 resultado" : r.length >= 200 ? "Los 200 más recientes" : `${r.length} resultados`;
      $("q-lista").replaceChildren(...r.map((x) => filaHallada(x, false)));
    } catch (e) {
      if (esta === vezPanel) $("q-cuenta").textContent = frase(error(e));
    }
  }, 250);
}
const fLarga = new Intl.DateTimeFormat("es", { day: "numeric", month: "short", year: "numeric" });
let activa = false;
function pintarCobertura(k) {
  if (s.sala?.id !== k.sala) return;
  const desde = k.desde ? fLarga.format(k.desde) : "", p = $("q-cobertura").querySelector("p"), b = $("q-cobertura").querySelector("button");
  if (activa && !k.activa) buscarAqui(); // al terminar puede haber más resultados
  activa = k.activa;
  if (k.activa) p.textContent = `Descargando historial… ${k.mensajes} mensajes${desde ? `, hasta el ${desde}` : ""}`;
  else if (k.error) p.textContent = `La descarga se ha interrumpido: ${k.error}.`;
  else if (k.completa) p.textContent = `Historial completo guardado en este equipo${desde ? `, desde el ${desde}` : ""}.`;
  else p.textContent = desde ? `Solo se busca en lo guardado en este equipo, desde el ${desde}.` : "Aún no hay mensajes de esta sala guardados.";
  b.hidden = k.completa && !k.activa;
  b.textContent = k.activa ? "Detener" : k.error ? "Continuar" : "Descargar historial anterior";
  b.onclick = async () => {
    try {
      if (k.activa) { await api.DetenerHistorial(k.sala); return; }
      await api.DescargarHistorial(k.sala);
      pintarCobertura(await api.Cobertura(k.sala));
    } catch (e) { nota(error(e)); }
  };
}
window.runtime.EventsOn("historial", (k) => { if (!$("panel").hidden) pintarCobertura(k); });

function pintarEnviados(turno, lista) {
  if (turno !== s.turno) return;
  for (const m of lista) {
    m.estado = avisados.get(m.txn) ?? m.estado; // el aviso puede llegar antes que esta respuesta
    if (s.mensajes.some((x) => clave(x) === clave(m))) continue;
    columna.append(tramo([m], s.mensajes.at(-1)));
    s.mensajes.push(m);
  }
  alFinal();
  pintarConexion();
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
  for (const p of n.querySelectorAll(".pie, .hueco-pie")) p.textContent = `${fHora.format(m.hora)} · enviando ${e.parte} %`;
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
  if (s.sala && c.salas.includes(s.sala.id)) {
    novedades();
    releer(c.tocados?.[s.sala.id]);
    if (sugeridos.length) sugerir(); // puede haber llegado la lista de miembros
  }
});
window.runtime.EventsOn("envio", (e) => {
  avisados.set(e.txn, e.estado);
  subidas.delete(e.txn);
  if (e.evento) { // una edición o una reacción: cambia el mensaje al que afecta
    if (s.sala?.id !== e.sala) return;
    if (e.estado === "error" && !s.mensajes.some((x) => x.edicionTxn === e.txn)) nota("El servidor no ha aceptado la reacción");
    releer([e.evento]);
    return;
  }
  const m = s.mensajes.find((x) => x.txn && x.txn === e.txn);
  if (!m) return;
  const estado = e.estado;
  if (m.estado === estado) return;
  const pegado = cercaDelFinal();
  m.estado = estado;
  repintar(m);
  if (pegado) alFinal();
  pintarConexion();
});
api.Version().then((v) => { $("m-version").textContent = v; });
api.Estado().then((e) => { if (e.fase) pintarEstado(e); });
