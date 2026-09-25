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
# govulncheck is pinned for the same reason the linter is, and it is a sharper one: an unpinned
# @latest makes every CI run depend on whatever was published that morning, so a release of the tool
# can turn a branch red without a line of this repository changing. The pin lives here, beside the
# linter's, because these two lines are the whole of this repository's tool versions and a human
# bumping one will see the other. Dependabot cannot read a "go run" pin; putting govulncheck in
# go.mod as a tool dependency would let it, at the cost of dragging that tool's module graph into
# the Dockerfile's "go mod download" layer, which is not a trade worth making for a monthly bump.
GOVULNCHECK_VERSION ?= v1.7.0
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

# The Compose stack in deploy/compose. Its .env carries the project name and the default profile,
# and Compose loads that file on its own because the project directory is the directory of the first
# -f argument.
#
# The container always listens on 8080 and 9090. The two variables below say only where the host
# publishes them, and DROPSHELF_HOST_PORT also becomes the port in server.publicBaseURL, so a stack
# moved off 8080 still agrees with itself. Their defaults are the spec 13.3 values, and the compose
# file carries the same defaults for a plain docker compose invocation; override them on the command
# line or through the environment on a machine where something already holds 8080.
DROPSHELF_HOST_PORT         ?= 8080
DROPSHELF_METRICS_HOST_PORT ?= 9090
COMPOSE_PORTS := DROPSHELF_HOST_PORT=$(DROPSHELF_HOST_PORT) DROPSHELF_METRICS_HOST_PORT=$(DROPSHELF_METRICS_HOST_PORT)
COMPOSE := $(COMPOSE_PORTS) docker compose -f deploy/compose/docker-compose.yaml
# scripts/compose-wait.sh polls /readyz, because --wait cannot: the app image is distroless and so
# carries no healthcheck. The script's own header says the rest.
COMPOSE_WAIT := $(COMPOSE_PORTS) ./scripts/compose-wait.sh
# Which app service compose-wait polls when it is called on its own. The dex profile's is dropshelf-dex.
COMPOSE_APP_SERVICE ?= dropshelf

# The browser suite in test/e2e. It drives the dex profile of the Compose stack, so its base URL has
# to be the one that stack publishes: E2E_BASE_URL is derived from DROPSHELF_HOST_PORT here, so one
# override moves the stack and the suite together.
E2E_DIR      := test/e2e
E2E_BASE_URL ?= http://drop.localhost:$(DROPSHELF_HOST_PORT)
# WebKit is opt-in in playwright.config.ts (spec 16: on older macOS the *.localhost site names need a
# hosts entry), so one variable decides both what is installed and what runs.
E2E_BROWSERS := chromium firefox$(if $(filter 1,$(E2E_WEBKIT)), webkit,)
# playwright install --with-deps installs system packages with the Linux package manager. That is
# what the CI job needs and not what a macOS laptop wants, so the flag follows the host rather than
# the caller having to remember which machine they are on.
E2E_WITH_DEPS := $(if $(filter Linux,$(shell uname -s)),--with-deps,)

# The k6 acceptance gate in test/load. k6 runs in its own container, spec 15's own arrangement, so
# nobody has to install it, and the two scripts reach the stack on the published host ports.
#
# K6_HOST_MODE decides how the container gets to those ports: on Linux the host's network namespace
# is the container's, so they are on its own loopback, and on Docker Desktop for Mac or Windows the
# host is a separate machine reached through host-gateway. Either way the two names the login chain
# follows have to be in the container's hosts file, because *.localhost is a rule browsers apply and
# neither glibc nor musl implements it: the control plane, and Dex's issuer host, which the redirect
# chain leaves the control plane for.
#
# The site hosts are not mapped and cannot be. Their names are built from a timestamp inside the
# run, so no entry made when the container starts could name them, which is why the scripts dial the
# control plane's address and put the site's own name in the Host header instead, exactly as
# scripts/smoke.sh does with curl --resolve.
K6_IMAGE     ?= grafana/k6:latest
K6_HOST_MODE ?= linux
K6_BASE_URL    ?= http://drop.localhost:$(DROPSHELF_HOST_PORT)
K6_METRICS_URL ?= http://drop.localhost:$(DROPSHELF_METRICS_HOST_PORT)/metrics
ifeq ($(K6_HOST_MODE),linux)
K6_NET := --network host --add-host drop.localhost:127.0.0.1 --add-host auth.drop.localhost:127.0.0.1
else
K6_NET := --add-host drop.localhost:host-gateway --add-host auth.drop.localhost:host-gateway
endif
K6 := docker run --rm -i $(K6_NET) -e BASE_URL=$(K6_BASE_URL) -e METRICS_URL=$(K6_METRICS_URL) \
        -v $(CURDIR)/test/load:/scripts -w /scripts $(K6_IMAGE)

.PHONY: build test test-integration lint vulncheck run smoke openapi openapi-check k8s-render chart-lint chart-install \
        chart-package chart-push chart-verify \
        image image-push \
        web web-deps web-test web-lint dev \
        compose-up compose-dex compose-recreate compose-backends compose-down compose-wait compose-logs \
        integration-local integration-strict e2e e2e-deps load

build:
	CGO_ENABLED=0 $(GO) build -ldflags "$(LDFLAGS)" -o bin/dropshelf ./cmd/dropshelf

test:
	$(GO) test ./... -race -count=1

# Runs the driver conformance suites and the lifecycle interleaving tests against real backends. Set
# DROPSHELF_TEST_POSTGRES_URL and the DROPSHELF_TEST_S3_* variables (see internal/store/postgres and
# internal/blob/s3) before calling; without them the tests for that driver skip.
#
# The package list is a variable because integration-strict below runs the same packages, and two
# lists that could disagree would make the strict variant check a suite the plain one does not.
INTEGRATION_PKGS := ./internal/store/postgres/ ./internal/blob/s3/

# The packages holding the lifecycle interleaving tests, which live beside the code each finding is
# in rather than in a suite of their own. They are a second variable because they are a different
# kind of check from the conformance suites, and they are run by both targets below because a suite
# CI does not run is a suite that rots.
#
# internal/deploy also holds one interleaving test that needs no backend, so that one runs under make
# test as well. What -v adds here is the only way any of them says what it found: a test that
# reproduces a defect nobody has fixed yet reports through a skip, and go test says nothing at all
# about a skipped test without it. See internal/lifecycletest.KnownFailing.
LIFECYCLE_PKGS := ./internal/deploy/ ./internal/reaper/

test-integration:
	$(GO) test $(INTEGRATION_PKGS) $(LIFECYCLE_PKGS) -count=1 -v

# Installs the pinned linter when it is missing or the wrong version, so this target behaves the
# same on a fresh laptop and in CI. Skipped entirely when GOLANGCI_LINT was overridden (see above).
lint:
	@if [ "$(GOLANGCI_LINT_INSTALL)" = yes ]; then \
		$(GOLANGCI_LINT) --version 2>/dev/null | grep -qF " $(patsubst v%,%,$(GOLANGCI_LINT_VERSION)) " || \
			$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION); \
	fi
	$(GOLANGCI_LINT) run ./...

# Reports known vulnerabilities in this module's dependencies and in the standard library of the
# toolchain that runs it. Source mode, so a finding means the vulnerable symbol is actually reachable
# from this code. It needs the network: the vulnerability database lives at vuln.go.dev.
#
# The standard library half is worth knowing about before it surprises you. Findings here follow the
# toolchain you are on, not this repository: a machine one patch behind gets a page of standard
# library CVEs and no finding about this code at all. That is not a false positive, it is a reason to
# update Go.
#
# Which toolchain that is, here and in CI, is go.mod's toolchain directive: go1.26.8, the same one
# the Dockerfile builds the shipped binary with. So this target scans what ships. A standard-library
# finding is then a real one, and the fix is to raise that directive and the Dockerfile's base image
# together; internal/toolchaincheck fails make test if only one of them moves. Overriding the
# selection (GOTOOLCHAIN=local, say) scans your own toolchain instead and answers a different
# question from the one CI asks.
vulncheck:
	$(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

# Regenerates the checked-in document from the route table. A test fails when the two disagree.
openapi:
	$(GO) run ./cmd/dropshelf openapi > api/openapi.yaml

# The drift gate: regenerate, then fail if the checked-in copy moved. A test already fails when the
# document and the route table disagree, so this catches the other half, a generator change nobody
# committed the output of. The diff itself is the error message.
openapi-check: openapi
	git diff --exit-code -- api/openapi.yaml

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

# helm lint is the chart's syntax and schema check. The values it renders with are the defaults, so
# a default that does not render fails here; the asserted values are make k8s-render's business.
# --quiet prints warnings and errors only, which drops the one standing INFO line, that Chart.yaml
# has no icon: the project has none to name.
#
# scripts/chart-refusals.sh is the other half: the settings the chart refuses, a floating or empty
# image tag, each contradiction dropshelf.guards names and each ingress-shim annotation, each rendered
# once, and a render that succeeds, or fails with some other message, fails this target.
chart-lint:
	helm lint --quiet charts/dropshelf
	./scripts/chart-refusals.sh

# The kind cluster make chart-install installs into. CI's helm/kind-action creates it under this
# name; kind create cluster --name dropshelf is the same cluster on a laptop.
KIND_CLUSTER ?= dropshelf

# chart-install installs the chart for real, once per charts/dropshelf/ci/*-values.yaml file, runs
# helm test against each release and uninstalls it. ct install creates a namespace per install and
# deletes it afterwards, so nothing is left on the cluster and no namespace is named here.
#
# It needs a kind cluster named $(KIND_CLUSTER) as kubectl's current context, and the image make image
# IMAGE=ghcr.io/dropshelf/dropshelf VERSION=ci builds. The kind values ask for the tag ci with
# pullPolicy Never, so the image is loaded onto the cluster's nodes here and is never pulled, and
# IMAGE has to stay the chart's image.repository, which is this file's default. ct lint first, because
# it checks what helm lint does not: Chart.yaml against chart-testing's schema, and the chart's YAML
# files against its yamllint rules.
#
# Those two are files, chart_schema.yaml and lintconf.yaml, that ct reads from ., ~/.ct or /etc/ct,
# and it runs yamllint and yamale beside them. CI's helm/chart-testing-action installs all four,
# the files under /etc/ct. A laptop copies the two files from the etc directory of the
# chart-testing release archive into ~/.ct, or points CT_CHART_YAML_SCHEMA and CT_LINT_CONF at
# them, and installs yamllint and yamale with pip; without them ct lint stops before ct install
# runs. The laptop check that needs none of this is make chart-lint.
chart-install:
	kind load docker-image $(IMAGE):ci --name $(KIND_CLUSTER)
	ct lint --config charts/dropshelf/ci/ct.yaml --all
	ct install --config charts/dropshelf/ci/ct.yaml --all

# chart-package packages the chart with the git tag as both versions, the chart's without the v, so
# a chart version and an image version are one git tag: 0.1.0 names v0.1.0. It packages a staged
# copy under $(CHART_DIST)/chart-stage whose image.repository is $(IMAGE), because the chart has to
# name the image the release pushed, and the release pushes under its own owner; the checkout's
# values.yaml keeps its default. The staged line is read back before packaging, so a values.yaml
# whose repository line moved fails here rather than publishing a chart that names the default.
#
# chart-push pushes that package to the OCI registry beside the image. Only the release workflow
# runs it: VERSION defaults to git describe, which is not a semver on an untagged checkout, and
# helm package refuses it, which is the right answer for a checkout nobody released. chart-package
# alone pushes nothing, so a person can inspect what a release would publish with, for example,
# make chart-package VERSION=v0.0.1 IMAGE=ghcr.io/someone/dropshelf CHART_DIST=/tmp/chart.
CHART_DIST     ?= bin
CHART_REGISTRY ?= oci://ghcr.io/dropshelf/charts
CHART_VERSION   = $(patsubst v%,%,$(VERSION))
chart-package:
	rm -rf $(CHART_DIST)/chart-stage
	mkdir -p $(CHART_DIST)/chart-stage
	cp -R charts/dropshelf $(CHART_DIST)/chart-stage/
	sed 's|^  repository: .*$$|  repository: $(IMAGE)|' charts/dropshelf/values.yaml \
	  > $(CHART_DIST)/chart-stage/dropshelf/values.yaml
	@test "$$(grep -c '^  repository: ' $(CHART_DIST)/chart-stage/dropshelf/values.yaml)" = 1 && \
	  grep -qxF '  repository: $(IMAGE)' $(CHART_DIST)/chart-stage/dropshelf/values.yaml || { \
	    echo "chart-package: the staged values.yaml does not name exactly one image.repository, $(IMAGE)" >&2; \
	    exit 1; }
	helm package $(CHART_DIST)/chart-stage/dropshelf --version $(CHART_VERSION) --app-version $(VERSION) \
	  --destination $(CHART_DIST)

chart-push: chart-package
	helm push $(CHART_DIST)/dropshelf-$(CHART_VERSION).tgz $(CHART_REGISTRY)

# chart-verify reads a chart back and fails unless it is the one chart-package makes for this VERSION
# and IMAGE: its version is the tag without the v, its appVersion is the tag, which is the image tag
# it defaults to, and its image.repository is IMAGE. The release runs it against the registry after
# chart-push, so the published artefact is checked rather than the push trusted. CHART_REF defaults to
# that published chart and can name a local package instead, which is how the checks are run without
# a registry: make chart-verify VERSION=v0.0.1 IMAGE=ghcr.io/someone/dropshelf
# CHART_REF=/tmp/chart/dropshelf-0.0.1.tgz CHART_DIST=/tmp/chart. helm ignores --version for a local
# package, which is why the version line is checked as well. The matches are whole-line and literal,
# so the dots in a version are not wildcards.
CHART_REF ?= $(CHART_REGISTRY)/dropshelf
chart-verify:
	mkdir -p $(CHART_DIST)
	helm show chart $(CHART_REF) --version $(CHART_VERSION) > $(CHART_DIST)/verify-chart.yaml
	helm show values $(CHART_REF) --version $(CHART_VERSION) > $(CHART_DIST)/verify-values.yaml
	@cat $(CHART_DIST)/verify-chart.yaml
	@grep -qxF 'version: $(CHART_VERSION)' $(CHART_DIST)/verify-chart.yaml || { \
	  echo "chart-verify FAILED: $(CHART_REF) has no version $(CHART_VERSION)" >&2; exit 1; }
	@grep -qxF 'appVersion: $(VERSION)' $(CHART_DIST)/verify-chart.yaml || { \
	  echo "chart-verify FAILED: the appVersion of $(CHART_REF) is not $(VERSION)" >&2; exit 1; }
	@grep -qxF '  repository: $(IMAGE)' $(CHART_DIST)/verify-values.yaml || { \
	  echo "chart-verify FAILED: the image.repository of $(CHART_REF) is not $(IMAGE)" >&2; exit 1; }
	@echo "chart-verify OK: $(CHART_REF) $(CHART_VERSION) names $(IMAGE):$(VERSION)"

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
#
# IMAGE_EXTRA_TAGS is what the release adds latest with: spec 13.1 has latest track the newest
# release, and naming both tags on one build is what keeps them the same digest rather than two
# builds of the same commit. Whether to name it is the workflow's decision and not this target's,
# because a pre-release tag must publish its own name alone; release.yml says why. It is empty by
# default, so a manual push publishes the version tag alone and cannot move latest by accident.
IMAGE_EXTRA_TAGS ?=
image-push:
	docker buildx build --platform linux/amd64,linux/arm64 --push -t $(IMAGE):$(VERSION) \
	  $(foreach tag,$(IMAGE_EXTRA_TAGS),-t $(IMAGE):$(tag)) \
	  --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) .

# Brings the default stack up: MinIO, its bucket bootstrap, Postgres and one dropshelf container with
# auth.provider none, at http://drop.localhost:8080. Depends on image so the stack always runs the
# current tree. --wait covers the services that have healthchecks, and compose-wait covers the app,
# which cannot have one.
compose-up: image
	$(COMPOSE) up -d --wait
	$(COMPOSE_WAIT) dropshelf

# The same stack with OIDC through Dex. A profile on the command line replaces the .env value rather
# than adding to it, which is what keeps both app services from wanting the same port.
compose-dex: image
	COMPOSE_PROFILES=dex $(COMPOSE) up -d --wait
	COMPOSE_PROFILES=dex $(COMPOSE_WAIT) dropshelf-dex

# Recreates the app container and nothing else. This is the recovery for the tmpfs restart trap the
# runbook's section 6 describes: Docker remounts the spool tmpfs mode 755 on start where it was 1777
# on create, so a stopped and started stack comes back refusing every deploy, and only a create
# re-establishes the mode. --force-recreate is what makes a create happen for a container whose
# configuration has not changed, which a plain up would leave alone, and --no-deps leaves Postgres,
# MinIO and Dex exactly as they are. No volume is named and none is removed, so the database and the
# bucket survive: that is the difference from compose-down, which is the destructive target.
#
# Set COMPOSE_PROFILES=dex and COMPOSE_APP_SERVICE=dropshelf-dex for the dex stack, the same pair
# compose-wait takes. Both reach the recipe from the environment, so the profile Compose selects and
# the service named here cannot disagree. No image dependency, deliberately: this recovers a running
# stack rather than rolling out a new build.
compose-recreate:
	$(COMPOSE) up -d --force-recreate --no-deps $(COMPOSE_APP_SERVICE)
	$(COMPOSE_WAIT) $(COMPOSE_APP_SERVICE)

# Just the backends the driver conformance suites need, from the same compose file the development
# stack uses, so CI and a laptop test against one definition of Postgres and MinIO rather than two.
# No app service is named, so this starts no dropshelf container and builds no image.
#
# minio-init is a run and not part of --wait because --wait fails on a service it was asked to start
# that then exits, exit code 0 included: it tolerates that only for a service some other service
# waits on with service_completed_successfully, which is how make compose-up gets away with it. run
# gives the same one-shot with its exit code as this target's, so a bucket that could not be created
# fails here rather than as a confusing S3 failure later.
compose-backends:
	$(COMPOSE) up -d --wait minio postgres
	$(COMPOSE) run --rm minio-init

# Both profiles, so one target tears down whichever stack is up, volumes included.
#
# This target deletes data: -v removes the Postgres and MinIO volumes, so every site, every user row
# and every stored object goes with it. The name says down and the command is down -v, which is a
# trap worth naming here. It keeps the name anyway, for two reasons. CI depends on the wipe, since a
# self-hosted runner that kept the volumes would carry one job's rows into the next job's
# conformance suites, and the README plus three CI steps already call it by this name, twice in
# ci.yml and once in nightly.yml. What is not acceptable is a reader reaching for it as a restart:
# compose-recreate above is the non-destructive one, and it is what the runbook prescribes.
compose-down:
	COMPOSE_PROFILES=none,dex $(COMPOSE) down -v

# Every container's log, whichever profile is up, on stdout. CI redirects this into a file it
# attaches to a failed run; a person can read it directly. Both profiles are named for the reason
# compose-down names both.
compose-logs:
	@COMPOSE_PROFILES=none,dex $(COMPOSE) logs --no-color

# Waits for an already running stack, for a caller that did not start it itself. Set
# COMPOSE_APP_SERVICE=dropshelf-dex and COMPOSE_PROFILES=dex for the dex profile.
compose-wait:
	$(COMPOSE_WAIT) $(COMPOSE_APP_SERVICE)

# The environment that points Plan 2's driver suites at the compose stack, on the published ports
# rather than the compose network. The bucket is dropshelf-test, which minio-init creates alongside
# the one the stack serves from, so a conformance run never touches deployed sites. One definition,
# used by both targets below, because a CI run and a local run reaching different backends would
# make each other's results meaningless.
INTEGRATION_ENV := \
	DROPSHELF_TEST_POSTGRES_URL='postgres://dropshelf:dropshelf@127.0.0.1:5432/dropshelf?sslmode=disable' \
	DROPSHELF_TEST_S3_ENDPOINT=http://127.0.0.1:9000 DROPSHELF_TEST_S3_BUCKET=dropshelf-test \
	AWS_ACCESS_KEY_ID=dropshelf AWS_SECRET_ACCESS_KEY=dropshelf-secret AWS_REGION=us-east-1

# integration-local runs those suites against a stack a developer already has up.
integration-local:
	$(INTEGRATION_ENV) $(MAKE) test-integration

# integration-strict is what CI runs, and it distrusts a green result. Every suite here skips when
# its backend variables are unset, and a skipped test is a passing test, so a job whose Postgres or
# MinIO never arrived, or whose bucket was never created, would report success having checked
# nothing. So the log is read back: no skip may be unaccounted for, and both drivers' conformance
# suites must have passed by name. TestConformance is the entry point of storetest and of blobtest
# alike, once per package, which is why two is the number.
#
# The skip check counts rather than forbidding, because one kind of skip is expected. A lifecycle
# interleaving test that reproduces a defect nobody has fixed yet reports through a skip carrying
# the marker internal/lifecycletest.KnownFailing writes, exactly once per test, which is what tells
# it apart from a backend that was never configured. So the two counts have to match: an unmarked
# skip is still a failure here, and a defect the next dispatch fixes takes its marked skip away with
# it, which leaves both counts at zero and this check saying the same thing.
#
# The status goes through a file because the run is piped into tee, so a person watching CI sees the
# output as it happens rather than after; pipefail would do instead, and is not in POSIX sh.
integration-strict:
	@log=$$(mktemp) status=$$(mktemp); \
	trap 'rm -f "$$log" "$$status"' EXIT INT TERM; \
	{ $(INTEGRATION_ENV) $(GO) test $(INTEGRATION_PKGS) $(LIFECYCLE_PKGS) -count=1 -v; echo $$? >"$$status"; } | tee "$$log"; \
	if [ "$$(cat "$$status")" != 0 ]; then exit 1; fi; \
	skipped=$$(grep -c -- '--- SKIP' "$$log" || true); \
	known=$$(grep -c 'KNOWN FAILING' "$$log" || true); \
	if [ "$$skipped" != "$$known" ]; then \
		echo "integration FAILED: $$skipped tests skipped and $$known of them are recorded known failures, so a backend was not configured or not reachable" >&2; \
		exit 1; \
	fi; \
	ran=$$(grep -c '^--- PASS: TestConformance ' "$$log" || true); \
	if [ "$$ran" != 2 ]; then \
		echo "integration FAILED: expected both driver conformance suites to pass, saw $$ran" >&2; \
		exit 1; \
	fi; \
	echo "integration OK: the Postgres and S3 conformance suites both ran, and the only skips were $$known recorded known failures"

# Installs the browser suite's dependencies from its lockfile, and the browsers themselves.
e2e-deps:
	cd $(E2E_DIR) && npm ci && npx playwright install $(E2E_WITH_DEPS) $(E2E_BROWSERS)

# Runs the browser suite against a stack that is already up, on the local host ports; it is not run
# from make test, which stays hermetic.
#
# The profile is checked rather than assumed. Every sign-in case needs real OIDC and the default
# stack is auth.provider none, where there is no sign-in screen at all, and the two profiles publish
# the same host port, so a readiness probe cannot tell them apart: with the wrong stack up the wait
# would pass and every assertion about signing in would fail for a reason that is nowhere on screen.
#
# Then the wait, which is Task 12's own polling rather than a second waiting mechanism. docker
# compose up --wait returns as soon as the app's process exists, because the image is distroless and
# carries no healthcheck, so a suite that started on that would meet a server still running
# migrations. A caller who came through make compose-dex has already waited, and this returns at once.
e2e:
	@$(COMPOSE) ps --services --status running | grep -qx dropshelf-dex || { \
		echo 'make e2e needs the dex stack: run make compose-dex first, with the same DROPSHELF_HOST_PORT.' >&2; \
		exit 1; \
	}
	COMPOSE_PROFILES=dex $(COMPOSE_WAIT) dropshelf-dex
	cd $(E2E_DIR) && E2E_BASE_URL=$(E2E_BASE_URL) E2E_WEBKIT=$(E2E_WEBKIT) npm test

# The 50 MB fixture the deploy scenario uploads. It is generated rather than committed, and the
# generator borrows fflate from the browser suite's dependencies, so make e2e-deps has to have run.
test/load/fixture-50mb.zip:
	node test/load/gen-fixture.mjs

# load is spec 15's acceptance gate, and it fails on any threshold the specification states. It runs
# against a stack that is already up, like make e2e, and it is not part of make test, which stays
# hermetic.
#
# The dex profile is checked rather than assumed, for the reason make e2e gives, and one more of its
# own: spec 15 measures with a visitor cookie on the path, so the auth branch is part of what is
# being measured, and the default stack is auth.provider none, where there is no login to perform at
# all. Then Task 12's wait, so a run cannot start against a server still opening its database; a
# caller who came through make compose-dex has already waited and this returns at once.
load: test/load/fixture-50mb.zip
	@$(COMPOSE) ps --services --status running | grep -qx dropshelf-dex || { \
		echo 'make load needs the dex stack: run make compose-dex first, with the same DROPSHELF_HOST_PORT.' >&2; \
		exit 1; \
	}
	COMPOSE_PROFILES=dex $(COMPOSE_WAIT) dropshelf-dex
	$(K6) run serve.js
	$(K6) run deploy.js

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
