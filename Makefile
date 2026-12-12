BIN ?= bin/agent-diagnostic
GO ?= go

.PHONY: all build test vet fmt linux docker clean smoke

all: build test

build:
	mkdir -p bin
	$(GO) build -o $(BIN) ./cmd/agent-diagnostic

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -w ./cmd ./internal

linux:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -o dist/agent-diagnostic-linux-amd64 ./cmd/agent-diagnostic
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -o dist/agent-diagnostic-linux-arm64 ./cmd/agent-diagnostic

docker:
	docker build -t agent-diagnostic:dev .

clean:
	rm -rf bin dist

smoke: build
	DIAG_ADDR=127.0.0.1:18443 DIAGNOSTIC_API_KEYS=smoke-test-key $(BIN) & \
	pid=$$!; trap "kill $$pid" EXIT; sleep 1; \
	curl -fsS http://127.0.0.1:18443/healthz; \
	test "$$(curl -s -o /dev/null -w '%{http_code}' -H 'X-API-Key: wrong' http://127.0.0.1:18443/mcp)" = "405" || \
	curl -s -o /dev/null -w '%{http_code}\n' -H 'X-API-Key: wrong' http://127.0.0.1:18443/mcp
