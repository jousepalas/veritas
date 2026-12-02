#!/usr/bin/env bash
# Compila e arranca o Veritas em segundo plano sempre que o contentor inicia.
set -e
cd "$(dirname "$0")/.."
mkdir -p data workspace
go build -o /usr/local/bin/veritas .

# Para a instância anterior e espera que liberte a porta.
pkill -x veritas 2>/dev/null || true
for _ in $(seq 40); do pgrep -x veritas >/dev/null || break; sleep 0.25; done

# O VS Code fecha o terminal quando este script acaba, matando os processos que
# ainda lá estejam. `setsid -f` cria uma sessão própria, e só saímos quando o
# servidor já responde.
setsid -f nohup veritas > data/veritas.log 2>&1 < /dev/null
for _ in $(seq 60); do
  if pgrep -x veritas >/dev/null && curl -fs -m 2 -o /dev/null http://127.0.0.1:8080/; then
    echo "Veritas a correr em http://localhost:8080 (log em data/veritas.log)"
    exit 0
  fi
  sleep 0.5
done

echo "ERRO: o Veritas não respondeu na porta 8080. Log:" >&2
cat data/veritas.log >&2
exit 1
