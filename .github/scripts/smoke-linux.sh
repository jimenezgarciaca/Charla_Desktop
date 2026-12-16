#!/usr/bin/env bash
# Prueba de arranque: la app abre la ventana en un X virtual y sigue viva a los 15 s.
set -uo pipefail

export XDG_RUNTIME_DIR
XDG_RUNTIME_DIR="$(mktemp -d)"
timeout 15s xvfb-run -a dbus-run-session -- ./dist/charla-desktop-linux-amd64 > smoke.log 2>&1
rc=$?
if [ "$rc" -ne 124 ]; then
  echo "::error::La app terminó antes de tiempo (código $rc)"
  cat smoke.log
  exit 1
fi
echo "La app arranca y sigue abierta a los 15 s"
