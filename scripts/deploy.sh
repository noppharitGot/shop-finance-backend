#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

if [[ ! -f .env ]]; then
  echo ".env not found. Copy .env.example to .env and adjust values first." >&2
  exit 1
fi

mkdir -p logs

docker compose --env-file .env up -d --build

echo "Shop Finance Manager stack is starting."
echo "Frontend: http://localhost:${SHOP_FINANCE_PUBLIC_PORT:-3000}"
echo "Backend:  http://localhost:${SHOP_FINANCE_PORT:-8080}"
