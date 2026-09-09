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
# VERSION and COMMIT are what "dropshelf version" reports. They are derived from git here so a local
# build and an image built from the same checkout agree, and both are overridable: the image build
# has no repository to ask, because .dockerignore excludes .git, so it receives them as build args.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
IMAGE   ?= ghcr.io/dropshelf/dropshelf
LDFLAGS := -X github.com/dropshelf/dropshelf/internal/version.Version=$(VERSION) \
           -X github.com/dropshelf/dropshelf/internal/version.Commit=$(COMMIT)

# WEB is the dashboard's own project. Nothing in the Go build depends on the targets below: when
# internal/web/dist holds no build, internal/web serves a committed placeholder page that says to run
# make web, so a checkout where nobody has ever run Node still builds, tests and lints.
#
# Every target here has to be phony, web most of all: a directory of that name exists, so make would
# otherwise decide the target was already up to date and run nothing.
WEB := web

.PHONY: build test test-integration lint run smoke openapi k8s-render image image-push web web-deps web-test web-lint dev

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

# Renders both Kustomize overlays and asserts the spec 13.2 values in the rendered Deployment.
# Rendering alone would pass on a Deployment with no security context and no probes at all, and CI
# runs this target as the only check these manifests get.
#
# cmd/k8srendercheck asserts typed values at YAML paths, not substrings of the rendered text: a
# search for 65532 is satisfied by runAsUser: 655320 and a search for the two probe paths is
# satisfied by two probes pointing at each other's path, which is how the greps this replaced
# accepted four materially wrong Deployments. internal/k8scheck holds the assertions and its tests
# hold the negative cases, so make test checks that this gate still bites. kubectl renders the
# overlays with its built-in kustomize, so there is no separate binary to install.
k8s-render:
	$(GO) run ./cmd/k8srendercheck

run: build
	./bin/dropshelf serve --config deploy/dev/config.yaml

smoke: build
	./scripts/smoke.sh

# image builds for the local platform and loads the result into the daemon, for compose and for
# manual runs. --load takes one platform, which is why this target names none: image-push is the
# multi-architecture build.
image:
	docker buildx build --load -t $(IMAGE):$(VERSION) -t $(IMAGE):dev \
	  --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) .

# image-push builds both architectures and pushes; the release workflow calls this. Every caller has
# to pass VERSION and COMMIT, this target and the release workflow alike: .dockerignore excludes .git,
# so a build that omits them produces an image whose "dropshelf version" reports dev and none.
image-push:
	docker buildx build --platform linux/amd64,linux/arm64 --push -t $(IMAGE):$(VERSION) \
	  --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) .

# Installs the dashboard's dependencies from the lockfile, which pins every package. The Node line
# itself is pinned by package.json's engines entry, which web/.npmrc promotes from a warning to an
# npm ci failure, so this target, the Dockerfile's web stage and CI all run the same major.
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
