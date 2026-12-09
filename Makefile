GO ?= go
BIN := bin/server

.PHONY: run build test test-race web-build web-test web-e2e check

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

# 前端纯函数测试（Vitest）
web-test:
	@if [ -d web ]; then cd web && pnpm test; else echo "web/ 尚未创建，跳过前端测试"; fi

# Playwright 主链路（首次需 pnpm exec playwright install chromium）
web-e2e:
	@if [ -d web ]; then cd web && pnpm e2e; else echo "web/ 尚未创建，跳过 E2E"; fi

check:
	$(GO) build ./...
	$(GO) vet ./...
	$(GO) test ./...

.PHONY: coverage loadtest smoke release-check

# 生成跨包覆盖率报告（与 DESIGN §9 的 store/scheduler/service 口径一致）；
# coverage.out 已在 .gitignore 中。
coverage:
	@# 只把有测试文件的包交给 go test；没有测试的包会被 -coverpkg=./... 统计到，
	@# 但 Go 1.26 的 covdata 工具对这类包会报 "no such tool covdata"。
	$(GO) test -coverpkg=./... -coverprofile=coverage.out $$($(GO) list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./...)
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
release-check: check test-race web-build web-test coverage
