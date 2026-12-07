# syntax=docker/dockerfile:1

# ---------- 前端构建 ----------
FROM node:22-alpine AS web-build
WORKDIR /src/web
# 固定 pnpm 版本，避免 corepack 在构建期下载/提示造成不确定性
RUN npm install -g pnpm@10.11.0
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

# ---------- 后端构建 ----------
FROM golang:1.24-alpine AS go-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
# modernc.org/sqlite 为纯 Go 实现，可完全静态编译
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

# ---------- 运行时 ----------
FROM alpine:3.22
RUN apk add --no-cache ca-certificates \
    && addgroup -S -g 10001 app \
    && adduser -S -D -H -u 10001 -G app app \
    && mkdir -p /app /data \
    && chown app:app /data \
    && chmod 0700 /data
WORKDIR /app
COPY --from=go-build /out/server /app/server
# 后端按相对路径 web/dist 托管 SPA，因此必须放在 /app/web/dist
COPY --from=web-build /src/web/dist /app/web/dist
ENV PORT=8080 \
    DB_PATH=/data/platform.db \
    GIN_MODE=release
EXPOSE 8080
VOLUME ["/data"]
USER app
ENTRYPOINT ["/app/server"]
