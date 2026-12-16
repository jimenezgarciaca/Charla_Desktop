# Variables para compilar o probar con SQLite cifrado. Uso: . build/env.sh <plataforma>
_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
if command -v cygpath > /dev/null; then _root="$(cygpath -m "$_root")"; fi
export CGO_ENABLED=1
export CGO_CFLAGS="-O2 -I$_root/.sqlite/$1"
# --exclude-libs: que WebKitGTK siga usando el SQLite del sistema y no el nuestro.
case "$1" in
  linux-amd64) export CGO_LDFLAGS="-L$_root/.sqlite/$1 -Wl,--exclude-libs,libsqlite3.a -lm" ;;
  windows-amd64) export CGO_LDFLAGS="-L$_root/.sqlite/$1 -static" ;;
esac
