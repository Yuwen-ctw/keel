# 基底映像標註版本；正式部署時請改用 digest 固定版本（image@sha256:...）。

# 階段 1：建置前端
FROM node:24-alpine AS web
WORKDIR /src/frontend
RUN corepack enable && corepack prepare pnpm@10.28.0 --activate
COPY frontend/package.json frontend/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY frontend/ ./
# 版本資訊由 scripts/push-image.sh 以 --build-arg 傳入；未傳入時為空，畫面顯示「開發版」。
# ARG 在 RUN 中即為環境變數，vite.config.ts 由 process.env 讀取。
ARG KEEL_COMMIT=""
ARG KEEL_BUILT_AT=""
RUN pnpm build

# 階段 2：建置後端（API、排程工作與 migration）
FROM golang:1.27 AS server
# 後端使用實驗性的 encoding/json/v2；建置與測試都需要此旗標。
ENV GOEXPERIMENT=jsonv2
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
ARG KEEL_COMMIT=""
ARG KEEL_BUILT_AT=""
RUN LDFLAGS="-s -w -X keel/internal/platform/version.Commit=${KEEL_COMMIT} -X keel/internal/platform/version.BuiltAt=${KEEL_BUILT_AT}" \
 && CGO_ENABLED=0 go build -trimpath -ldflags="$LDFLAGS" -o /out/api ./cmd/api \
 && CGO_ENABLED=0 go build -trimpath -ldflags="$LDFLAGS" -o /out/job ./cmd/job \
 && CGO_ENABLED=0 go build -trimpath -ldflags="$LDFLAGS" -o /out/migrate ./cmd/migrate

# 階段 3：執行映像（前後端只在此合併）
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=server /out/api /app/api
COPY --from=server /out/job /app/job
COPY --from=server /out/migrate /app/migrate
COPY --from=web /src/frontend/dist /app/web
ENV KEEL_STATIC_DIR=/app/web
USER nonroot
ENTRYPOINT ["/app/api"]
