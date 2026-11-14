#!/usr/bin/env bash
# Postkeep Cloud Agent start: serve postkeepd on :8080 with the example config.
set -euo pipefail

export PATH="/usr/local/bin:${PATH}"
export GOTOOLCHAIN=local

if [[ -f go.mod ]]; then
  repo=.
elif [[ -f repos/postkeep/go.mod ]]; then
  repo=repos/postkeep
else
  echo "postkeep checkout not found from $(pwd)" >&2
  exit 1
fi
cd "$repo"

if curl -fsS --max-time 2 http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
  echo "postkeepd already listening on :8080"
  exit 0
fi

if [[ ! -x bin/postkeepd ]]; then
  make build
fi

mkdir -p "${HOME}/.local/share/postkeep"
export POSTKEEP_DB="${HOME}/.local/share/postkeep/postkeep.db"
export POSTKEEP_LISTEN=":8080"
exec ./bin/postkeepd -config postkeepd.example.yaml
