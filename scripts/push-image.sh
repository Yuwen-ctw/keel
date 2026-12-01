#!/usr/bin/env bash
# 建置映像並推送到 Artifact Registry，標籤為目前的 git commit。
# 用法（Git Bash，repo 任意位置）：./scripts/push-image.sh
#
# 設定讀自根目錄 .env（欄位見 .env.example）：
#   GOOGLE_CLOUD_PROJECT  GCP 專案 ID（必填）
#   GCP_REGION            存放區位置（預設 asia-east1）
#   ARTIFACT_REPOSITORY   Artifact Registry 存放區名稱（預設 keel）
#   IMAGE_NAME            映像名稱（預設 keel）
# 另可在指令前加 ALLOW_DIRTY=1，允許有未 commit 的變更，標籤加上 -dirty。
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

if [ ! -f "$root/.env" ]; then
  echo "找不到 $root/.env：請先執行 cp .env.example .env，並填入 GOOGLE_CLOUD_PROJECT" >&2
  exit 1
fi
set -a
. "$root/.env"
set +a

PROJECT_ID="${GOOGLE_CLOUD_PROJECT:-}"
REGION="${GCP_REGION:-asia-east1}"
REPOSITORY="${ARTIFACT_REPOSITORY:-keel}"
IMAGE_NAME="${IMAGE_NAME:-keel}"

if [ -z "$PROJECT_ID" ]; then
  echo ".env 的 GOOGLE_CLOUD_PROJECT 是空的：請填入 GCP 專案 ID" >&2
  exit 1
fi

# gcloud 預設專案與 .env 不同時提醒（推送與部署一律以 .env 為準）。
GCLOUD_PROJECT="$(gcloud config get-value project 2>/dev/null || true)"
if [ -n "$GCLOUD_PROJECT" ] && [ "$GCLOUD_PROJECT" != "$PROJECT_ID" ]; then
  echo "注意：gcloud 預設專案是 $GCLOUD_PROJECT，本次依 .env 推送到 $PROJECT_ID" >&2
fi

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

HOST="${REGION}-docker.pkg.dev"
REF="${HOST}/${PROJECT_ID}/${REPOSITORY}/${IMAGE_NAME}"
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

部署（依序執行，migration 失敗就停止；第一次部署請依 docs/gcp/gcp-setup.html 第 9、10 步帶完整參數）：
  gcloud run jobs update keel-migrate --image=${IMAGE} --region=${REGION} --project=${PROJECT_ID}
  gcloud run jobs execute keel-migrate --region=${REGION} --project=${PROJECT_ID} --wait
  gcloud run deploy keel-api --image=${IMAGE} --region=${REGION} --project=${PROJECT_ID} --update-env-vars=KEEL_ENV=prod
  gcloud artifacts docker tags add ${IMAGE} ${REF}:live --project=${PROJECT_ID}
  gcloud run jobs update keel-job-daily --image=${IMAGE} --region=${REGION} --project=${PROJECT_ID}
EOF
