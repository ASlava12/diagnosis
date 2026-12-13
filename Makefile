VERSION ?= 0.10.0
BIN ?= bin/agent-diagnostic
GO ?= go

.PHONY: all build test vet fmt linux docker clean smoke

all: build test

build:
	mkdir -p bin
	$(GO) build -o $(BIN) ./cmd/agent-diagnostic
	CGO_ENABLED=0 $(GO) build -o bin/diagnosis-smart ./cmd/smart-collector

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -w ./cmd ./internal

linux:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -buildvcs=false -ldflags "-X main.version=$(VERSION)" -o dist/agent-diagnostic-linux-amd64 ./cmd/agent-diagnostic
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -buildvcs=false -ldflags "-X main.version=$(VERSION)" -o dist/agent-diagnostic-linux-arm64 ./cmd/agent-diagnostic
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -buildvcs=false -o dist/diagnosis-smart-linux-amd64 ./cmd/smart-collector
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -buildvcs=false -o dist/diagnosis-smart-linux-arm64 ./cmd/smart-collector

docker:
	docker build -t agent-diagnostic:dev .

clean:
	rm -rf bin dist

smoke:
	@test -n "$$DIAG_SMOKE_KEY_FILE" || (echo "Set DIAG_SMOKE_KEY_FILE and forward the agent to 127.0.0.1:18443"; exit 1)
	$(GO) test -count=1 -v -run '^TestLiveAgent$$' ./cmd/agent-diagnostic

.PHONY: release
release: linux
	python3 deploy/deb/build.py

.PHONY: rpm
rpm:
	docker build -t diagnosis-rpmbuild:bookworm deploy/rpm
	docker run --rm --network none -v "$(CURDIR):/src:ro" -v "$(CURDIR)/dist/release:/src/dist/release" -e VERSION=$(VERSION) diagnosis-rpmbuild:bookworm python3 -B deploy/rpm/build.py
