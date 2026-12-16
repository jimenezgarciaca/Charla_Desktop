#!/usr/bin/env bash
# Comprueba el binario final: compilado en modo producción, sin herramientas de
# depuración y, en Linux, enlazado con WebKitGTK 4.1.
set -euo pipefail

target="${1:?falta la plataforma}"
case "$target" in
  linux-amd64) bin=dist/charla-desktop-linux-amd64 ;;
  windows-amd64) bin=dist/charla-desktop-windows-amd64.exe ;;
  *) echo "Plataforma desconocida: $target" >&2; exit 1 ;;
esac

fail() { echo "::error::$1"; exit 1; }

[ -s "$bin" ] || fail "No existe $bin"
info="$(go version -m "$bin")"
tags="$(printf '%s\n' "$info" | awk '$1=="build" && $2 ~ /^-tags=/ {sub(/^-tags=/, "", $2); print $2}')"

case ",$tags," in *,libsqlite3,*) ;; *) fail "Falta la etiqueta libsqlite3: los datos no se cifrarían" ;; esac
grep -aq 'SQLite3 Multiple Ciphers\|sqlite3mc' "$bin" || fail "El binario no lleva el SQLite con cifrado"
case ",$tags," in *,production,*) ;; *) fail "Falta la etiqueta production (etiquetas: $tags)" ;; esac
for t in dev debug devtools bindings; do
  case ",$tags," in *,"$t",*) fail "Etiqueta de depuración en la release: $t" ;; esac
done

# Con -trimpath Go no guarda -ldflags en el binario: se mira el fichero.
if [ "$target" = linux-amd64 ]; then
  file "$bin" | grep -q ', stripped' || fail "El binario conserva la tabla de símbolos"
  ldd "$bin" | grep -q 'libwebkit2gtk-4.1' || fail "No enlaza con WebKitGTK 4.1"
  # WebKitGTK usa el SQLite del sistema: el nuestro no debe taparlo.
  if nm -D --defined-only "$bin" | grep -q ' sqlite3_'; then fail "El binario exporta los símbolos de SQLite"; fi
else
  # Subsistema del ejecutable PE: 2 es GUI (sin consola), 3 es consola.
  py="$(command -v python3 || command -v python)"
  subsystem="$("$py" -c 'import struct,sys
d=open(sys.argv[1],"rb").read(4096)
pe=struct.unpack_from("<I",d,0x3c)[0]
print(struct.unpack_from("<H",d,pe+0x5c)[0])' "$bin")"
  [ "$subsystem" = 2 ] || fail "El .exe no es de subsistema GUI (valor $subsystem)"
  # Wails carga el icono de la ventana del grupo de iconos con ID 3.
  "$py" .github/scripts/pe_icon_ids.py "$bin" | grep -qx 3 || fail "El .exe no tiene el grupo de iconos 3 que usa Wails"
fi

echo "Binario correcto: $bin (etiquetas: $tags)"
