#!/usr/bin/env bash
# 本機啟動 API：啟動 docker 資料庫與 Firebase Auth 模擬器、載入根目錄 .env，
# 先以 MIGRATE_DATABASE_URL（keel_owner）執行 migration，再以 go run 啟動 API。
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

# 後端使用實驗性的 encoding/json/v2，go run 與 go test 都需要此旗標。
export GOEXPERIMENT=jsonv2

cd "$root/backend"
go run ./cmd/migrate
# API 不需要也不應持有擁有者的連線字串。
unset MIGRATE_DATABASE_URL
exec go run ./cmd/api
