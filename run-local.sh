#!/usr/bin/env bash
# Jalankan Chunk Panel secara lokal tanpa root, memakai data di .local/.
set -Eeuo pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT"

if [[ "${EUID}" -eq 0 ]]; then
  echo "Jalankan sebagai user biasa, bukan root." >&2
  exit 1
fi

export DATA_DIR="${DATA_DIR:-$ROOT/.local/data}"
export HOSTING_ROOT="${HOSTING_ROOT:-$ROOT/.local/hosting}"
export HTTP_ADDR="${HTTP_ADDR:-127.0.0.1:8080}"
export SFTP_ADDR="${SFTP_ADDR:-127.0.0.1:2222}"
export DEV_MODE="${DEV_MODE:-0}"

mkdir -p "$DATA_DIR" "$HOSTING_ROOT"

if (($# == 0)); then
  set -- serve
fi

if [[ "$1" == "serve" && $# -eq 1 ]] && command -v just >/dev/null 2>&1; then
  exec just run
fi

exec go run ./cmd/panel "$@"
