#!/usr/bin/env bash
# Arranca un Synapse de usar y tirar en https://localhost:<puerto> con dos cuentas
# inventadas y ejecuta la orden dada con las variables que usa la prueba.
# Uso: synapse.sh <directorio con python -m venv y matrix-synapse> orden…
set -euo pipefail
venv="$(cd "${1:?falta el entorno de Python}" && pwd)"; shift
dir="$(mktemp -d)"
port="${PUERTO:-18448}"
pid=
trap '[ -n "$pid" ] && kill "$pid" 2>/dev/null; wait 2>/dev/null; rm -rf "$dir"' EXIT

openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=localhost \
  -addext subjectAltName=DNS:localhost -keyout "$dir/tls.key" -out "$dir/tls.crt" 2>/dev/null
cat > "$dir/homeserver.yaml" <<Y
server_name: localhost:$port
pid_file: $dir/synapse.pid
report_stats: false
signing_key_path: $dir/firma.key
media_store_path: $dir/media
tls_certificate_path: $dir/tls.crt
tls_private_key_path: $dir/tls.key
registration_shared_secret: prueba
suppress_key_server_warning: true
trusted_key_servers: []
listeners:
  - {port: $port, tls: true, type: http, bind_addresses: ['127.0.0.1'], resources: [{names: [client]}]}
database: {name: sqlite3, args: {database: $dir/synapse.db}}
rc_message: {per_second: 1000, burst_count: 10000}
rc_login:
  address: {per_second: 100, burst_count: 100}
  account: {per_second: 100, burst_count: 100}
  failed_attempts: {per_second: 100, burst_count: 100}
rc_invites:
  per_room: {per_second: 100, burst_count: 100}
  per_user: {per_second: 100, burst_count: 100}
  per_issuer: {per_second: 100, burst_count: 100}
Y
"$venv/bin/python" -m synapse.app.homeserver -c "$dir/homeserver.yaml" --generate-keys > /dev/null
"$venv/bin/python" -m synapse.app.homeserver -c "$dir/homeserver.yaml" > "$dir/synapse.log" 2>&1 &
pid=$!
url="https://localhost:$port"
for i in $(seq 60); do
  curl -sf --cacert "$dir/tls.crt" "$url/_matrix/client/versions" > /dev/null && break
  [ "$i" = 60 ] && { tail -30 "$dir/synapse.log"; exit 1; }
  sleep 1
done
for u in ana bea; do
  SSL_CERT_FILE="$dir/tls.crt" REQUESTS_CA_BUNDLE="$dir/tls.crt" CURL_CA_BUNDLE="$dir/tls.crt" "$venv/bin/register_new_matrix_user" -u "$u" -p "clave-$u" --no-admin -k prueba "$url" > /dev/null
done
export CHARLA_PRUEBA_SERVIDOR="localhost:$port" SSL_CERT_FILE="$dir/tls.crt" NODE_EXTRA_CA_CERTS="$dir/tls.crt"
"$@"
