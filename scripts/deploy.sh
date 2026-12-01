#!/usr/bin/env bash
# 部署已推送的映像到正式環境，並把 live 標記移到這個映像（清理政策靠它保留線上版本）。
# 用法（Git Bash，repo 任意位置）：./scripts/deploy.sh [標籤] [-y]
#   標籤  省略時用目前的 git commit（需先以 push-image.sh 推送）
#   -y    略過確認
# 設定讀自根目錄 .env，見 scripts/lib/gcp-env.sh。
# 順序：更新並執行 keel-migrate（失敗就停止）→ 部署 keel-api → 移動 live 標記 → 更新 keel-job-daily。
# 每一步都可以重複執行，中途失敗修正後重跑即可。
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

TAG=""
YES=0
for arg in "$@"; do
  case "$arg" in
    -y) YES=1 ;;
    -*) echo "不認得的選項：$arg（用法：./scripts/deploy.sh [標籤] [-y]）" >&2; exit 1 ;;
    *)
      if [ -n "$TAG" ]; then
        echo "只能指定一個標籤（用法：./scripts/deploy.sh [標籤] [-y]）" >&2
        exit 1
      fi
      TAG="$arg"
      ;;
  esac
done

. "$root/scripts/lib/gcp-env.sh"

TAG="${TAG:-$(git rev-parse --short HEAD)}"
IMAGE="${REF}:${TAG}"

if ! gcloud artifacts docker images describe "$IMAGE" --project="$PROJECT_ID" >/dev/null 2>&1; then
  echo "找不到映像 ${IMAGE}，或沒有權限：請先執行 ./scripts/push-image.sh" >&2
  exit 1
fi

cat <<EOF
部署到正式環境
  專案：${PROJECT_ID}
  區域：${REGION}
  映像：${IMAGE}
EOF
if [ "$YES" != "1" ]; then
  read -r -p "確定部署？輸入 y 繼續：" answer || answer=""
  if [ "$answer" != "y" ]; then
    echo "已取消，沒有變更"
    exit 0
  fi
fi

echo "==> 更新 keel-migrate"
gcloud run jobs update keel-migrate --image="$IMAGE" --region="$REGION" --project="$PROJECT_ID"

echo "==> 執行 keel-migrate（等待完成）"
gcloud run jobs execute keel-migrate --region="$REGION" --project="$PROJECT_ID" --wait

echo "==> 部署 keel-api"
gcloud run deploy keel-api --image="$IMAGE" --region="$REGION" --project="$PROJECT_ID" --update-env-vars=KEEL_ENV=prod

echo "==> 把 live 標記移到 ${TAG}"
gcloud artifacts docker tags add "$IMAGE" "${REF}:live" --project="$PROJECT_ID"

echo "==> 更新 keel-job-daily"
gcloud run jobs update keel-job-daily --image="$IMAGE" --region="$REGION" --project="$PROJECT_ID"

echo
echo "完成：${TAG} 已部署"
