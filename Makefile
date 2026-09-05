GO      ?= go
LDFLAGS := -X github.com/dropshelf/dropshelf/internal/version.Version=$(shell git describe --tags --always --dirty 2>/dev/null || echo dev) \
           -X github.com/dropshelf/dropshelf/internal/version.Commit=$(shell git rev-parse --short HEAD 2>/dev/null || echo none)

.PHONY: build test lint run smoke

build:
	CGO_ENABLED=0 $(GO) build -ldflags "$(LDFLAGS)" -o bin/dropshelf ./cmd/dropshelf

test:
	$(GO) test ./... -race -count=1

lint:
	golangci-lint run ./...

run: build
	./bin/dropshelf serve --config deploy/dev/config.yaml

smoke: build
	./scripts/smoke.sh
