#!/usr/bin/env bash
# 本機啟動 API：啟動 docker 資料庫與 Firebase Auth 模擬器、載入根目錄 .env，再以 go run 執行。
# 用法（Git Bash，repo 任意位置）：./scripts/dev-api.sh
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"

if [ ! -f "$root/.env" ]; then
  echo "找不到 $root/.env：請先執行 cp .env.example .env，再視需要填入 GOOGLE_CLOUD_PROJECT" >&2
  exit 1
fi

docker compose -f "$root/docker-compose.yml" up -d db auth

set -a
. "$root/.env"
set +a

cd "$root/backend"
exec go run ./cmd/api
