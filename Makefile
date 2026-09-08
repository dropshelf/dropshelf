GO      ?= go
# The linter is pinned so a fresh clone, a laptop with an older binary already on PATH and CI all
# report the same findings. GOLANGCI_LINT points at the pinned copy in GOPATH/bin, which is where
# go install puts it and which need not be on PATH.
GOLANGCI_LINT_VERSION ?= v2.13.2
GOLANGCI_LINT ?= $(shell $(GO) env GOPATH)/bin/golangci-lint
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

# Installs the pinned linter when it is missing or the wrong version, so this target behaves the
# same on a fresh laptop and in CI.
lint:
	@$(GOLANGCI_LINT) --version 2>/dev/null | grep -qF " $(patsubst v%,%,$(GOLANGCI_LINT_VERSION)) " || \
		$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	$(GOLANGCI_LINT) run ./...

# Regenerates the checked-in document from the route table. A test fails when the two disagree.
openapi:
	$(GO) run ./cmd/dropshelf openapi > api/openapi.yaml

run: build
	./bin/dropshelf serve --config deploy/dev/config.yaml

smoke: build
	./scripts/smoke.sh
