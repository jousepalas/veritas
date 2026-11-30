#!/usr/bin/env bash
# Compila e arranca o Veritas em segundo plano sempre que o contentor inicia.
set -e
cd "$(dirname "$0")/.."
mkdir -p data workspace
go build -o /usr/local/bin/veritas .
pkill -x veritas 2>/dev/null || true
nohup setsid veritas > data/veritas.log 2>&1 < /dev/null &
echo "Veritas a correr em http://localhost:8080 (log em data/veritas.log)"
