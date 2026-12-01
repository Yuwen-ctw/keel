# push-image.sh 與 deploy.sh 共用：讀取根目錄 .env，設定 GCP 相關變數。
# 由呼叫端以 . 載入，呼叫前需先設定 root（repo 根目錄）。
#
# .env 欄位（見 .env.example）：
#   GOOGLE_CLOUD_PROJECT  GCP 專案 ID（必填）
#   GCP_REGION            區域（預設 asia-east1）
#   ARTIFACT_REPOSITORY   Artifact Registry 存放區名稱（預設 keel）
#   IMAGE_NAME            映像名稱（預設 keel）
# 設定後可用：PROJECT_ID REGION REPOSITORY IMAGE_NAME HOST REF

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
  echo "注意：gcloud 預設專案是 $GCLOUD_PROJECT，本次依 .env 使用 $PROJECT_ID" >&2
fi

HOST="${REGION}-docker.pkg.dev"
REF="${HOST}/${PROJECT_ID}/${REPOSITORY}/${IMAGE_NAME}"
