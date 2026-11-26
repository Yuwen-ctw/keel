# 基底映像標註版本；正式部署時請改用 digest 固定版本（image@sha256:...）。

# 階段 1：建置前端
FROM node:24-alpine AS web
WORKDIR /src/frontend
RUN corepack enable && corepack prepare pnpm@10.28.0 --activate
COPY frontend/package.json frontend/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY frontend/ ./
RUN pnpm build

# 階段 2：建置後端（API、排程工作與 migration）
FROM golang:1.27 AS server
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/job ./cmd/job \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/migrate ./cmd/migrate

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
