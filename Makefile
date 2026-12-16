SHELL := /bin/bash

BIN   := bin/liveboard
WEB   := web
NPM   := $(shell command -v npm)

.PHONY: help dev dev-mock dev-chain dev-chain-replay build web deps run run-mock fmt vet test tidy clean backlog image image-run

help:
	@echo "make dev              # Go relay (air hot-reload) + Vite HMR (:5173) — giá thật + on-chain (NOAIR=1 để tắt air)"
	@echo "make dev-mock         # dữ liệu giả, không cần mạng"
	@echo "make dev-chain        # như dev nhưng log on-chain rõ hơn (alias)"
	@echo "make dev-chain-replay # on-chain phát lại block đã capture, không cần mạng"
	@echo "make build            # build frontend -> web/dist, rồi build binary -> bin/liveboard"
	@echo "make run              # build rồi chạy, serve luôn frontend ở :8080"
	@echo "make run-mock         # như run nhưng dùng dữ liệu giả"
	@echo "make web              # chỉ build frontend"
	@echo "make image            # docker build image liveboard (dùng cho deploy)"
	@echo "make image-run        # build + chạy image ở :8080"
	@echo "make backlog     # node scripts/check-backlog.mjs --verify (đối chiếu roadmap với code)"
	@echo "make fmt vet test tidy clean"

dev:
	@./scripts/dev.sh real

dev-mock:
	@./scripts/dev.sh mock

dev-chain:
	@./scripts/dev.sh real

dev-chain-replay:
	@REPLAY=1 ./scripts/dev.sh real

deps: $(WEB)/node_modules

$(WEB)/node_modules: $(WEB)/package.json
	@if [ -z "$(NPM)" ]; then echo "npm không có trong PATH"; exit 1; fi
	cd $(WEB) && (npm ci --no-audit --no-fund || npm install --no-audit --no-fund)

web: deps
	cd $(WEB) && npm run build

build: web
	@mkdir -p bin
	go build -trimpath -ldflags "-s -w" -o $(BIN) ./cmd/relay
	@echo "built $(BIN)"

run: build
	./$(BIN)

run-mock: build
	./$(BIN) -mock

fmt:
	gofmt -l -w $$(find . -name '*.go' -not -path './web/*' -not -path './bin/*')

vet:
	go vet ./...

test:
	go test ./...

tidy:
	go mod tidy

backlog:
	node scripts/check-backlog.mjs --verify

clean:
	rm -rf bin $(WEB)/dist

image:
	docker build -t liveboard .

image-run: image
	docker run --rm -p 8080:8080 -v "$(CURDIR)/data:/app/data" liveboard
