// Cliente de contraste para la prueba de integración: matrix-js-sdk con la
// criptografía de Element (vodozemac). Recibe órdenes JSON por la entrada, una por
// línea, y responde igual. Todas las cuentas y claves son inventadas.
import { createInterface } from "node:readline";
import { createCipheriv, createDecipheriv, createHash, randomBytes } from "node:crypto";
import { createClient, ClientEvent, MsgType, EventType, Preset, Visibility } from "matrix-js-sdk";
import { logger } from "matrix-js-sdk/lib/logger.js";

logger.setLevel?.("silent");
for (const m of ["log", "info", "debug", "warn", "trace"]) console[m] = () => {};

const base = `https://${process.env.CHARLA_PRUEBA_SERVIDOR}`;
const clientes = {};
const secretos = {};
const iguales = (a, b) => Object.keys(a).length === Object.keys(b).length && Object.keys(a).every((k) => a[k] === b[k]);
const espera = (ms) => new Promise((r) => setTimeout(r, ms));

async function hasta(que, f, ms = 30000) {
  const fin = Date.now() + ms;
  for (;;) {
    const v = await f();
    if (v) return v;
    if (Date.now() > fin) throw new Error(`tiempo agotado: ${que}`);
    await espera(200);
  }
}

const ordenes = {
  // Inicia sesión; con "principal" crea las claves de la cuenta, como el primer Element.
  async entrar({ usuario, principal }) {
    const tmp = createClient({ baseUrl: base });
    const r = await tmp.loginRequest({
      type: "m.login.password",
      identifier: { type: "m.id.user", user: usuario },
      password: `clave-${usuario}`,
    });
    const c = createClient({
      baseUrl: base, userId: r.user_id, deviceId: r.device_id, accessToken: r.access_token,
      cryptoCallbacks: {
        getSecretStorageKey: async ({ keys }) => {
          const id = Object.keys(keys).find((k) => secretos[usuario]?.[k]);
          return id ? [id, secretos[usuario][id]] : null;
        },
        cacheSecretStorageKey: (id, _info, clave) => { (secretos[usuario] ??= {})[id] = clave; },
      },
    });
    await c.initRustCrypto({ useIndexedDB: false });
    clientes[usuario] = c;
    await c.startClient({ initialSyncLimit: 50 });
    await new Promise((ok) => c.on(ClientEvent.Sync, (s) => s === "PREPARED" && ok()));
    if (!principal) return { usuario: r.user_id };
    const cr = c.getCrypto();
    await cr.bootstrapCrossSigning({
      authUploadDeviceSigningKeys: (f) => f({
        type: "m.login.password", identifier: { type: "m.id.user", user: usuario }, password: `clave-${usuario}`,
      }),
    });
    const clave = await cr.createRecoveryKeyFromPassphrase();
    await cr.bootstrapSecretStorage({ createSecretStorageKey: async () => clave, setupNewSecretStorage: true, setupNewKeyBackup: true });
    await cr.checkKeyBackupAndEnable();
    return { usuario: r.user_id, recuperacion: clave.encodedPrivateKey };
  },
  async crearSala({ usuario, invitar, nombre, cifrada }) {
    const c = clientes[usuario];
    const { room_id } = await c.createRoom({
      name: nombre, preset: Preset.PrivateChat, visibility: Visibility.Private, invite: [invitar],
      initial_state: cifrada ? [{ type: "m.room.encryption", state_key: "", content: { algorithm: "m.megolm.v1.aes-sha2" } }] : [],
    });
    const otro = Object.values(clientes).find((x) => x.getUserId() === invitar);
    await hasta("invitación", () => otro.getRoom(room_id));
    await otro.joinRoom(room_id);
    await hasta("unión", () => c.getRoom(room_id)?.getMember(invitar)?.membership === "join");
    return { sala: room_id };
  },
  // Envía un archivo. En una sala cifrada, cifrado como indica la especificación.
  async adjuntar({ usuario, sala, tipo, nombre, pie, datos, mime, info, romper }) {
    const c = clientes[usuario], b = Buffer.from(datos, "base64");
    const content = { msgtype: tipo, body: pie ?? nombre, filename: nombre, info: { mimetype: mime, size: b.length, ...info } };
    if (c.getRoom(sala).hasEncryptionStateEvent()) {
      const clave = randomBytes(32), iv = Buffer.concat([randomBytes(8), Buffer.alloc(8)]);
      const cifra = createCipheriv("aes-256-ctr", clave, iv);
      const cifrado = Buffer.concat([cifra.update(b), cifra.final()]);
      const sha256 = createHash("sha256").update(cifrado).digest("base64").replace(/=+$/, "");
      if (romper) cifrado[cifrado.length - 1] ^= 1; // como si el servidor lo hubiera cambiado
      const { content_uri } = await c.uploadContent(cifrado, { type: "application/octet-stream" });
      content.file = {
        v: "v2", url: content_uri, iv: iv.toString("base64").replace(/=+$/, ""), hashes: { sha256 },
        key: { alg: "A256CTR", ext: true, key_ops: ["encrypt", "decrypt"], kty: "oct", k: clave.toString("base64url") },
      };
    } else {
      content.url = (await c.uploadContent(b, { type: mime })).content_uri;
    }
    await c.sendEvent(sala, EventType.RoomMessage, content);
    return {};
  },
  async orden({ usuario, sala, empieza }) {
    const t = clientes[usuario].getRoom(sala).getLiveTimeline().getEvents().map((x) => x.getContent()?.body ?? "");
    return { nombres: t.filter((x) => x.startsWith(empieza)) };
  },
  // Como escriben los bots: por defecto, las reglas de la cuenta no avisan de ello.
  async enviarBot({ usuario, sala, texto }) {
    await clientes[usuario].sendNotice(sala, texto);
    return {};
  },
  async avisarDeBots({ usuario, si }) {
    await clientes[usuario].setPushRuleEnabled("global", "override", ".m.rule.suppress_notices", !si);
    return {};
  },
  async borrarUltimo({ usuario, sala }) {
    const c = clientes[usuario];
    const e = c.getRoom(sala).getLiveTimeline().getEvents().findLast((x) => x.getSender() === c.getUserId() && x.getId().startsWith("$"));
    await c.redactEvent(sala, e.getId());
    return {};
  },
  // Descarga un archivo, lo descifra como indica la especificación y lo devuelve.
  async archivo({ usuario, sala, nombre }) {
    const c = clientes[usuario];
    const e = await hasta(`archivo en ${usuario}`, () =>
      c.getRoom(sala)?.getLiveTimeline().getEvents().find((x) => x.getContent()?.body === nombre));
    const m = e.getContent();
    const bajar = async (url, file, info) => {
      const r = await fetch(c.mxcUrlToHttp(file ? file.url : url, undefined, undefined, undefined, false, true, true), { headers: { Authorization: `Bearer ${c.getAccessToken()}` } });
      if (!r.ok) throw new Error(`descarga: ${r.status}`);
      let b = Buffer.from(await r.arrayBuffer());
      if (file) {
        if (createHash("sha256").update(b).digest("base64").replace(/=+$/, "") !== file.hashes.sha256) throw new Error("huella");
        const d = createDecipheriv("aes-256-ctr", Buffer.from(file.key.k, "base64url"), Buffer.from(file.iv, "base64"));
        b = Buffer.concat([d.update(b), d.final()]);
      } else if (!r.headers.get("content-type").startsWith(info.mimetype)) {
        throw new Error(`tipo ${r.headers.get("content-type")}`);
      }
      if (b.length !== info.size) throw new Error(`tamaño ${b.length}, dice ${info.size}`);
      return b.toString("base64");
    };
    const i = m.info;
    return {
      tipo: m.msgtype, cifrado: e.isEncrypted() && !!m.file && !m.url, datos: await bajar(m.url, m.file, i),
      mini: i.thumbnail_info ? await bajar(i.thumbnail_url, i.thumbnail_file, i.thumbnail_info) : "",
    };
  },
  async cifrarSala({ usuario, sala }) {
    await clientes[usuario].sendStateEvent(sala, EventType.RoomEncryption, { algorithm: "m.megolm.v1.aes-sha2" }, "");
    return {};
  },
  async enviar({ usuario, sala, textos }) {
    for (const body of textos) await clientes[usuario].sendEvent(sala, EventType.RoomMessage, { msgtype: MsgType.Text, body });
    return {};
  },
  // Espera a que la copia del servidor tenga el número de claves dado.
  async copiaLista({ usuario, claves }) {
    const c = clientes[usuario];
    await hasta("copia de claves", async () => {
      const v = await c.http.authedRequest("GET", "/room_keys/version").catch(() => null);
      return v && v.count >= claves;
    }, 60000);
    return {};
  },
  // Espera un mensaje y devuelve cómo ha llegado.
  async recibir({ usuario, sala, texto }) {
    const c = clientes[usuario];
    const e = await hasta(`mensaje en ${usuario}`, () =>
      c.getRoom(sala)?.getLiveTimeline().getEvents().find((x) => x.getContent()?.body === texto));
    const info = e.isEncrypted() ? await c.getCrypto().getEncryptionInfoForEvent(e) : null;
    return { tipo: e.getType(), cifrado: e.isEncrypted(), escudo: info ? info.shieldColour : -1 };
  },
  // Espera a que "lector" haya confirmado la lectura del mensaje.
  async leidoPor({ usuario, lector, sala, texto }) {
    const c = clientes[usuario], r = c.getRoom(sala);
    const e = r.getLiveTimeline().getEvents().find((x) => x.getContent()?.body === texto);
    await hasta("confirmación de lectura", () => r.hasUserReadEvent(lector, e.getId()));
    return {};
  },
  // Manda un contenido cualquiera en nombre de otro cliente.
  async contenido({ usuario, sala, contenido }) {
    return { evento: (await clientes[usuario].sendEvent(sala, EventType.RoomMessage, contenido)).event_id };
  },
  async reaccionar({ usuario, sala, evento, clave }) {
    return { evento: (await clientes[usuario].sendEvent(sala, EventType.Reaction, { "m.relates_to": { rel_type: "m.annotation", event_id: evento, key: clave } })).event_id };
  },
  async borrar({ usuario, sala, evento }) {
    await clientes[usuario].redactEvent(sala, evento);
    return {};
  },
  async leer({ usuario, sala, evento }) {
    const c = clientes[usuario];
    const e = await hasta("mensaje que leer", () => c.getRoom(sala)?.findEventById(evento));
    await c.sendReadReceipt(e);
    return {};
  },
  // Cómo ve este cliente un mensaje: texto tras editar, cita, menciones y reacciones. Con
  // "texto" o "reacciones" espera a que sea así.
  async ver({ usuario, sala, evento, texto, reacciones }) {
    const c = clientes[usuario], r = c.getRoom(sala);
    const mirar = () => {
      const e = r.findEventById(evento);
      if (!e || e.isBeingDecrypted()) return null;
      const m = e.getContent();
      const rel = r.relations.getChildEventsForEvent(evento, "m.annotation", "m.reaction");
      const cuenta = {};
      for (const [k, v] of rel?.getSortedAnnotationsByKey() ?? []) if (v.size) cuenta[k] = v.size;
      return {
        texto: m.body, html: m.formatted_body ?? "", cita: e.replyEventId ?? "", editado: !!e.replacingEvent(),
        menciones: m["m.mentions"]?.user_ids ?? [], reacciones: cuenta,
      };
    };
    return await hasta(`${texto ?? JSON.stringify(reacciones)}; tiene ${JSON.stringify(mirar())}`, () => {
      const v = mirar();
      return v && (texto === undefined || v.texto === texto) && (reacciones === undefined || iguales(v.reacciones, reacciones)) && v;
    }).catch((e) => { throw new Error(`${e.message} -> ${JSON.stringify(mirar())}`); });
  },
  async foto({ usuario, png, nombre }) {
    const c = clientes[usuario];
    const { content_uri } = await c.uploadContent(Buffer.from(png, "base64"), { type: "image/png" });
    await c.setAvatarUrl(content_uri);
    await c.setDisplayName(nombre);
    return {};
  },
  async dispositivoVerificado({ usuario, nombre }) {
    const c = clientes[usuario];
    return await hasta("dispositivo verificado", async () => {
      const m = await c.getCrypto().getUserDeviceInfo([c.getUserId()], true);
      for (const d of m.get(c.getUserId())?.values() ?? []) {
        if (d.displayName !== nombre) continue;
        const st = await c.getCrypto().getDeviceVerificationStatus(c.getUserId(), d.deviceId);
        if (st?.signedByOwner) return { verificado: true };
      }
      return null;
    });
  },
  async dispositivos({ usuario }) {
    const r = await clientes[usuario].getDevices();
    return { nombres: r.devices.map((d) => d.display_name ?? "") };
  },
};

for await (const linea of createInterface({ input: process.stdin })) {
  let r;
  try {
    const { orden, ...args } = JSON.parse(linea);
    r = { ok: true, ...(await ordenes[orden](args)) };
  } catch (e) {
    r = { ok: false, error: String(e?.stack ?? e) };
  }
  process.stdout.write(JSON.stringify(r) + "\n");
}
process.exit(0);
