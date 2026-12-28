// Genera frontend/dist/emojis.json a partir de emojibase-data (MIT), con los nombres en
// español. Uso: npm pack emojibase-data@18.0.0, descomprimir y
//   node build/emojis.mjs <carpeta>/package
import { readFileSync, writeFileSync } from "node:fs";

const datos = JSON.parse(readFileSync(`${process.argv[2]}/es/data.json`, "utf8"));
// Sin componentes (tonos de piel y pelo sueltos). Hasta Emoji 14: los posteriores no se ven
// en todos los sistemas.
const grupos = { 0: "Caras y emociones", 1: "Personas", 3: "Animales y naturaleza", 4: "Comida y bebida", 5: "Viajes y lugares", 6: "Actividades", 7: "Objetos", 8: "Símbolos", 9: "Banderas" };
const plano = (t) => t.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();
const salida = Object.entries(grupos).map(([g, nombre]) => ({
  nombre,
  emojis: datos.filter((e) => e.group === Number(g) && e.version <= 14).sort((a, b) => a.order - b.order)
    .map((e) => [e.emoji, e.label, plano([e.label, ...(e.tags ?? [])].join(" "))]),
}));
writeFileSync("frontend/dist/emojis.json", JSON.stringify(salida));
console.log(salida.map((g) => `${g.nombre}: ${g.emojis.length}`).join("\n"));
