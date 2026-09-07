GO      ?= go
LDFLAGS := -X github.com/dropshelf/dropshelf/internal/version.Version=$(shell git describe --tags --always --dirty 2>/dev/null || echo dev) \
           -X github.com/dropshelf/dropshelf/internal/version.Commit=$(shell git rev-parse --short HEAD 2>/dev/null || echo none)

.PHONY: build test test-integration lint run smoke openapi

build:
	CGO_ENABLED=0 $(GO) build -ldflags "$(LDFLAGS)" -o bin/dropshelf ./cmd/dropshelf

test:
	$(GO) test ./... -race -count=1

# Runs the driver conformance suites against real backends. Set DROPSHELF_TEST_POSTGRES_URL and the
# DROPSHELF_TEST_S3_* variables (see internal/store/postgres and internal/blob/s3) before calling;
# without them the tests for that driver skip.
test-integration:
	$(GO) test ./internal/store/postgres/ ./internal/blob/s3/ -count=1 -v

lint:
	golangci-lint run ./...

# Regenerates the checked-in document from the route table. A test fails when the two disagree.
openapi:
	$(GO) run ./cmd/dropshelf openapi > api/openapi.yaml

run: build
	./bin/dropshelf serve --config deploy/dev/config.yaml

smoke: build
	./scripts/smoke.sh
