GO      ?= go
# The linter is pinned so a fresh clone, a laptop with an older binary already on PATH and CI all
# report the same findings. GOLANGCI_LINT is an absolute path, not a bare command name, so make
# invokes the pinned copy directly instead of resolving "golangci-lint" through PATH.
#
# GOLANGCI_LINT's default mirrors go install's own placement rule (GOBIN if set, else GOPATH/bin),
# so the directory the lint target installs into and the one it runs from can never disagree, even
# on a machine where GOBIN is set to something other than GOPATH/bin. If GOLANGCI_LINT is overridden
# instead (on the command line or in the environment), it names a binary the caller already manages:
# the lint target runs it as given and skips the install step, rather than guessing where a binary
# it did not place there should be (re)installed.
GOLANGCI_LINT_VERSION ?= v2.13.2
_GOLANGCI_LINT_GOBIN := $(shell $(GO) env GOBIN)
ifeq ($(strip $(_GOLANGCI_LINT_GOBIN)),)
_GOLANGCI_LINT_GOBIN := $(shell $(GO) env GOPATH)/bin
endif
GOLANGCI_LINT ?= $(_GOLANGCI_LINT_GOBIN)/golangci-lint
# yes only when GOLANGCI_LINT is still the computed default above (origin "file"); anything else
# means the caller overrode it.
GOLANGCI_LINT_INSTALL := $(if $(filter file,$(origin GOLANGCI_LINT)),yes,no)
LDFLAGS := -X github.com/dropshelf/dropshelf/internal/version.Version=$(shell git describe --tags --always --dirty 2>/dev/null || echo dev) \
           -X github.com/dropshelf/dropshelf/internal/version.Commit=$(shell git rev-parse --short HEAD 2>/dev/null || echo none)

# WEB is the dashboard's own project. Nothing in the Go build depends on the targets below: when
# internal/web/dist holds no build, internal/web serves a committed placeholder page that says to run
# make web, so a checkout where nobody has ever run Node still builds, tests and lints.
#
# Every target here has to be phony, web most of all: a directory of that name exists, so make would
# otherwise decide the target was already up to date and run nothing.
WEB := web

.PHONY: build test test-integration lint run smoke openapi web web-deps web-test web-lint dev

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
# same on a fresh laptop and in CI. Skipped entirely when GOLANGCI_LINT was overridden (see above).
lint:
	@if [ "$(GOLANGCI_LINT_INSTALL)" = yes ]; then \
		$(GOLANGCI_LINT) --version 2>/dev/null | grep -qF " $(patsubst v%,%,$(GOLANGCI_LINT_VERSION)) " || \
			$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION); \
	fi
	$(GOLANGCI_LINT) run ./...

# Regenerates the checked-in document from the route table. A test fails when the two disagree.
openapi:
	$(GO) run ./cmd/dropshelf openapi > api/openapi.yaml

run: build
	./bin/dropshelf serve --config deploy/dev/config.yaml

smoke: build
	./scripts/smoke.sh

# Installs the dashboard's dependencies from the lockfile, which is the pin: nothing else names a
# version of Node or of a package.
web-deps:
	cd $(WEB) && npm ci

# Vite writes into internal/web/dist, which it empties first, .gitkeep included. A plugin in
# vite.config.ts puts that file back after every build, however the build was started, so the embed
# pattern still has something to match in a checkout whose build is later removed.
web:
	cd $(WEB) && npm run build

web-test:
	cd $(WEB) && npm test

web-lint:
	cd $(WEB) && npm run lint

# dev runs the Go server on 8080 and Vite on 5173; open http://drop.localhost:5173. Vite proxies the
# API to the Go server, so both hot reload and real responses are available. Stop with Ctrl-C.
dev: build
	@trap 'kill 0' EXIT; ./bin/dropshelf serve --config deploy/dev/config.yaml & cd $(WEB) && npm run dev
