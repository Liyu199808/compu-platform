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
