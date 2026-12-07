#!/usr/bin/env bash
# CompuPlatform 容器验收脚本。
# 使用独立 Compose 项目与宿主机端口，避免影响正在运行的正式栈。
set -euo pipefail

cd "$(dirname "$0")"

PROJECT="${SMOKE_PROJECT:-compu-platform-smoke}"
export BIND_ADDR="${SMOKE_BIND_ADDR:-127.0.0.1}"
export HOST_PORT="${SMOKE_HOST_PORT:-18080}"
KEEP="${KEEP:-0}"
BASE_URL="http://${BIND_ADDR}:${HOST_PORT}"

compose() {
  docker compose -p "$PROJECT" "$@"
}

cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    echo "--- app 日志（最后 100 行）---" >&2
    compose logs --tail=100 app >&2 || true
  fi
  if [ "$KEEP" != "1" ]; then
    compose down -v --remove-orphans >/dev/null 2>&1 || true
  fi
  exit "$status"
}
trap cleanup EXIT

echo "==> 构建并启动（项目 ${PROJECT}，地址 ${BASE_URL}）"
compose up --build -d

echo "==> 等待 /api/healthz 就绪（最多 60 秒）"
ready=0
for _ in $(seq 1 60); do
  if curl -fsS "${BASE_URL}/api/healthz" 2>/dev/null | grep -q '"status":"ok"'; then
    ready=1
    break
  fi
  sleep 1
done
if [ "$ready" != "1" ]; then
  echo "healthz 未在 60 秒内就绪" >&2
  exit 1
fi

echo "==> 校验 SPA 首页由容器托管"
curl -fsS "${BASE_URL}/" | grep -q 'id="root"'

echo "==> 校验进程为非 root（uid 10001）"
uid="$(compose exec -T app id -u | tr -d '\r')"
if [ "$uid" != "10001" ]; then
  echo "期望 uid 10001，实际 ${uid}" >&2
  exit 1
fi

echo "==> 校验镜像内没有 .env"
compose exec -T app sh -c 'test ! -e /app/.env'

echo "==> 校验 /data 可写"
compose exec -T app sh -c 'test -w /data'

compose ps
echo "==> 全部通过"
