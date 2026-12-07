GO ?= go
BIN := bin/server

.PHONY: run build test test-race web-build check

build:
	$(GO) build -o $(BIN) ./cmd/server

run:
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; $(GO) run ./cmd/server

test:
	$(GO) test ./...

test-race:
	$(GO) test -race ./...

web-build:
	@if [ -d web ]; then cd web && pnpm install && pnpm build; else echo "web/ 尚未创建，跳过前端构建"; fi

check:
	$(GO) build ./...
	$(GO) vet ./...
	$(GO) test ./...

.PHONY: coverage loadtest smoke release-check

# 生成跨包覆盖率报告（与 DESIGN §9 的 store/scheduler/service 口径一致）；
# coverage.out 已在 .gitignore 中。
coverage:
	$(GO) test -coverpkg=./... -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out | tail -1

# 对运行中的服务执行 200 并发提交，并断言集群不超卖（used_gpus <= total_gpus）。
# 前置：服务已启动（可用 BASE_URL / CONCURRENCY 覆盖），python3 可用。
loadtest:
	@set -e; out="$${TMPDIR:-/tmp}/compu-loadtest.out"; \
	bash scripts/loadtest.sh >"$$out"; \
	python3 -c 'import json,sys; lines=[l for l in open(sys.argv[1],encoding="utf-8") if l.lstrip().startswith("{")]; assert lines, "未找到 cluster JSON"; c=json.loads(lines[-1]); assert c["used_gpus"] <= c["total_gpus"], c; print("OK: used_gpus=%d <= total_gpus=%d" % (c["used_gpus"], c["total_gpus"]))' "$$out"; \
	cat "$$out"

# 容器验收：独立 compose 项目与端口，结束自动清理。
smoke:
	bash deploy/smoke-test.sh

# 发布前本地门禁：构建、vet、全量测试、race、前端构建与覆盖率。
release-check: check test-race web-build coverage
