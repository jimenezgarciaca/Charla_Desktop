#!/usr/bin/env bash
# Compila el binario de una plataforma en dist/, con SQLite cifrado enlazado dentro. Uso: build.sh linux-amd64|windows-amd64
set -euo pipefail

target="${1:?falta la plataforma}"
version="$(tr -d '[:space:]' < VERSION)"
commit="$(git rev-parse HEAD)"
pkg="github.com/jimenezgarciaca/Charla_Desktop/internal/appinfo"
ldflags="-w -s -X ${pkg}.Version=${version} -X ${pkg}.Commit=${commit}"

mkdir -p dist
bash build/sqlite.sh "$target"
case "$target" in
  linux-amd64)
    . build/env.sh "$target"
    go build -trimpath -buildvcs=false -tags libsqlite3,desktop,production,webkit2_41 \
      -ldflags "$ldflags" -o dist/charla-desktop-linux-amd64 .
    ;;
  windows-amd64)
    # Icono, manifiesto (DPI y controles comunes) y datos de versión del .exe.
    # El icono va en el recurso 3, que es el que Wails carga para la ventana.
    go run github.com/tc-hib/go-winres@v0.3.3 make --in build/winres.json --arch amd64 \
      --product-version "$version" --file-version "$version"
    . build/env.sh "$target"
    go build -trimpath -buildvcs=false -tags libsqlite3,desktop,production \
      -ldflags "$ldflags -H windowsgui" -o dist/charla-desktop-windows-amd64.exe .
    ;;
  *)
    echo "Plataforma desconocida: $target" >&2
    exit 1
    ;;
esac
