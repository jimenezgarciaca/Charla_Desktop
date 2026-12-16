#!/usr/bin/env bash
# Compila SQLite con cifrado (SQLite3 Multiple Ciphers, licencia MIT) como
# biblioteca estática en .sqlite/<plataforma>. Uso: sqlite.sh linux-amd64|windows-amd64
#
# go-sqlite3 se compila con la etiqueta "libsqlite3" y enlaza esta biblioteca en
# lugar de la que trae dentro, que no cifra.
set -euo pipefail

target="${1:?falta la plataforma}"
version=2.8.0
sqlite=3.54.1
sha256=426d5f6c1800f6da21bb2f6b8c1ec8f7cd219b48bc4d54319859e5c345444c0f
name="sqlite3mc-${version}-sqlite-${sqlite}-amalgamation.zip"
url="https://github.com/utelle/SQLite3MultipleCiphers/releases/download/v${version}/${name}"

root="$(cd "$(dirname "$0")/.." && pwd)"
out="$root/.sqlite/$target"
mark="$out/$version-$(sha256sum < "$0" | cut -c1-12)"
[ -f "$mark" ] && exit 0

case "$target" in
  linux-amd64) cc="${CC:-gcc}"; ar=ar ;;
  windows-amd64)
    if [ "${OS:-}" = Windows_NT ]; then cc="${CC:-gcc}"; ar=ar
    else cc=x86_64-w64-mingw32-gcc; ar=x86_64-w64-mingw32-ar; fi ;;
  *) echo "Plataforma desconocida: $target" >&2; exit 1 ;;
esac

rm -rf "$out"
mkdir -p "$out"
cd "$out" # rutas relativas: las de Git Bash no le valen a Python ni a gcc en Windows
curl -fsSL --retry 3 -o src.zip "$url"
echo "$sha256  src.zip" | sha256sum -c - > /dev/null
py="$(command -v python3 || command -v python)"
"$py" -c 'import sys, zipfile
zipfile.ZipFile("src.zip").extractall(".", sys.argv[1:])' sqlite3mc_amalgamation.c sqlite3mc_amalgamation.h sqlite3.h

# Solo ChaCha20-Poly1305. Los ficheros temporales, siempre en memoria.
flags=(
  -O2 -fPIC -msse4.2 -maes -w
  -DNDEBUG
  -DSQLITE_THREADSAFE=1
  -DSQLITE_TEMP_STORE=3
  -DSQLITE_ENABLE_FTS5
  -DSQLITE_DEFAULT_WAL_SYNCHRONOUS=1
  -DSQLITE_TRACE_SIZE_LIMIT=15
  -DSQLITE_SECURE_DELETE=1
  -DSQLITE_USER_AUTHENTICATION=0
  -DCODEC_TYPE=CODEC_TYPE_CHACHA20
  -DHAVE_CIPHER_AES_128_CBC=0
  -DHAVE_CIPHER_AES_256_CBC=0
  -DHAVE_CIPHER_SQLCIPHER=0
  -DHAVE_CIPHER_RC4=0
  -DHAVE_CIPHER_ASCON128=0
  -DHAVE_CIPHER_AEGIS=0
)
"$cc" "${flags[@]}" -c sqlite3mc_amalgamation.c -o sqlite3.o
"$ar" rcs libsqlite3.a sqlite3.o
rm -f src.zip sqlite3.o sqlite3mc_amalgamation.c
touch "$mark"
