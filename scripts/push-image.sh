#!/usr/bin/env bash
# 建置映像並推送到 Artifact Registry，標籤為目前的 git commit。
# 用法（Git Bash，repo 任意位置）：./scripts/push-image.sh
# 設定讀自根目錄 .env，見 scripts/lib/gcp-env.sh。
# 另可在指令前加 ALLOW_DIRTY=1，允許有未 commit 的變更，標籤加上 -dirty。
# 推送後以 ./scripts/deploy.sh 部署。
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

. "$root/scripts/lib/gcp-env.sh"

if ! gcloud artifacts repositories describe "$REPOSITORY" \
  --project="$PROJECT_ID" --location="$REGION" >/dev/null 2>&1; then
  echo "找不到存放區 $REGION/$REPOSITORY（專案 $PROJECT_ID），或沒有權限：請先依 docs/gcp/gcp-setup.html 第 5 步建立" >&2
  exit 1
fi

# 只檢查會進映像的路徑；有未 commit 的變更時，標籤會對不上程式碼。
TAG="$(git rev-parse --short HEAD)"
if [ -n "$(git status --porcelain -- backend frontend Dockerfile .dockerignore)" ]; then
  if [ "${ALLOW_DIRTY:-}" != "1" ]; then
    echo "backend、frontend 或 Dockerfile 有未 commit 的變更：請先 commit，或以 ALLOW_DIRTY=1 執行" >&2
    exit 1
  fi
  TAG="${TAG}-dirty"
fi

IMAGE="${REF}:${TAG}"

echo "==> 設定 docker 對 ${HOST} 的認證"
gcloud auth configure-docker "$HOST" --quiet

# 建置日期以台北時間計；TZ 用 POSIX 寫法 UTC-8（即 +08:00），Git Bash 不認得 Asia/Taipei 會靜默改用 UTC。
echo "==> 建置 ${IMAGE}"
docker build --platform linux/amd64 \
  --build-arg KEEL_COMMIT="$TAG" \
  --build-arg KEEL_BUILT_AT="$(TZ=UTC-8 date +%F)" \
  -t "$IMAGE" .

echo "==> 推送 ${IMAGE}"
docker push "$IMAGE"

DIGEST="$(docker inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$IMAGE" | grep "^${REF}@" | head -n 1)"

cat <<EOF

完成
  標籤：${IMAGE}
  digest：${DIGEST}

部署（第一次部署請改依 docs/gcp/gcp-setup.html 第 9、10 步建立服務與工作）：
  ./scripts/deploy.sh ${TAG}
EOF
