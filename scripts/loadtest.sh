#!/usr/bin/env bash
# T4b 手工压测脚本：对运行中的服务并发提交任务。
#
# 用法：
#   bash scripts/loadtest.sh
#   BASE_URL=http://localhost:8080 CONCURRENCY=200 bash scripts/loadtest.sh
#
# 前置条件：服务已启动，且默认集群为 node-a:4 + node-b:2（共 6 卡）。
# 注册/登录只做一次（接口限流 3 次/分钟）；200 个提交即使排队也都返回 201。
# 数据只会新增（唯一用户名），不会删除任何服务端数据。

set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost:8080}"
CONCURRENCY="${CONCURRENCY:-200}"
GPU_COUNT="${GPU_COUNT:-1}"
PASSWORD="${PASSWORD:-password123}"
# users.name 要求 3–32 位字母、数字或下划线。
USERNAME="${USERNAME:-loadtest_$(date +%s)_$$}"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/compu-loadtest.XXXXXX")"
COOKIE_JAR="$TMP_DIR/cookies.txt"
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

if ! command -v curl >/dev/null 2>&1; then
  echo "错误：未找到 curl" >&2
  exit 1
fi

echo "==> 检查服务 $BASE_URL/api/healthz"
if ! curl -fsS --max-time 5 "$BASE_URL/api/healthz" >/dev/null; then
  echo "错误：服务不可用，请先启动后端" >&2
  exit 1
fi

echo "==> 注册压测用户 $USERNAME"
register_status="$(
  curl -sS --max-time 15 -o "$TMP_DIR/register.json" -w '%{http_code}' \
    -c "$COOKIE_JAR" -X POST "$BASE_URL/api/auth/register" \
    -H 'Content-Type: application/json' \
    --data "{\"username\":\"$USERNAME\",\"password\":\"$PASSWORD\"}"
)" || register_status=000

if [ "$register_status" != "201" ]; then
  echo "错误：注册失败（status=$register_status）" >&2
  cat "$TMP_DIR/register.json" >&2 || true
  exit 1
fi

echo "==> 并发提交 $CONCURRENCY 个 ${GPU_COUNT}-GPU 任务"
if [ "$CONCURRENCY" -lt 1 ]; then
  echo "错误：CONCURRENCY 必须 >= 1" >&2
  exit 1
fi

for i in $(seq 1 "$CONCURRENCY"); do
  (
    code="$(
      curl -sS --max-time 30 -o "$TMP_DIR/body.$i" -w '%{http_code}' \
        -b "$COOKIE_JAR" -X POST "$BASE_URL/api/tasks" \
        -H 'Content-Type: application/json' \
        --data "{\"name\":\"load-$i\",\"gpu_count\":$GPU_COUNT}"
    )" || code=000
    printf '%s\n' "$code" >"$TMP_DIR/status.$i"
  ) &
done
wait

echo "==> 状态码分布"
cat "$TMP_DIR"/status.* | sort | uniq -c | sort -rn

failed=0
for f in "$TMP_DIR"/status.*; do
  code="$(cat "$f")"
  if [ "$code" != "201" ]; then
    failed=$((failed + 1))
  fi
done
if [ "$failed" -ne 0 ]; then
  echo "错误：$failed 个提交未返回 201" >&2
  exit 1
fi

echo "==> 集群汇总（默认 6 卡：预期 running=6，queued=$((CONCURRENCY - 6))）"
curl -sS -b "$COOKIE_JAR" "$BASE_URL/api/cluster"
echo
echo "完成：$CONCURRENCY 个提交全部返回 201。"
