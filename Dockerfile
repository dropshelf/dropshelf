# syntax=docker/dockerfile:1.7

# Stage 1: the dashboard. Built on the build platform, because the output is static files that no
# target architecture changes.
#
# Node 26 is this repository's pinned line. web/package.json's engines entry names it and web/.npmrc
# turns a mismatch into an npm ci failure, so this stage, CI's web job and a developer's machine
# cannot drift apart quietly.
FROM --platform=$BUILDPLATFORM node:26-alpine AS web
WORKDIR /src/web
# .npmrc travels with the manifests: it is what carries engine-strict, and without it the engines
# entry would be a warning here rather than a failure.
COPY web/package.json web/package-lock.json web/.npmrc ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
# The site hosts' client module lives in the Go tree, where it is embedded, and the dashboard's type
# check reaches it: web/src/platform tests the module the site hosts serve rather than a copy.
COPY internal/serve/platform_runtime/ /src/internal/serve/platform_runtime/
# vite.config.ts writes to ../internal/web/dist and empties it first, so the directory has to exist
# under /src rather than under the Vite root.
RUN mkdir -p /src/internal/web/dist && npm run build

# Stage 2: the binary. Cross-compiled for the target platform with CGO off.
#
# The tag is a full patch version and matches go.mod's toolchain directive exactly, which
# internal/toolchaincheck asserts, so this image, every CI job and govulncheck all build with one
# toolchain and a bump to one of them without the other fails "make test" rather than being noticed
# by nobody. It was golang:1.26 before, a line rather than a version, which is unpinned in the
# direction that matters: whatever patch that tag pointed at was what shipped, and nothing compared
# it with what the vulnerability gate had scanned.
FROM --platform=$BUILDPLATFORM golang:1.26.11 AS build
WORKDIR /src
COPY go.mod go.sum ./
# Modules belong in a layer: CI can restore it directly instead of copying the entire module
# tree into and out of a cache mount on every runner. Source changes leave this layer reusable.
RUN go mod download
COPY . .
# This COPY is what creates internal/web/dist. .dockerignore excludes internal/web/dist/*, and the
# committed .gitkeep is the only file under it, so the build context carries no dist directory at all
# and //go:embed all:dist has nothing to match until the line below runs. It also has to stay after
# the context copy above: if that ignore rule were ever dropped, copying the context second would
# lay a developer's stale local build over the one this image just built.
COPY --from=web /src/internal/web/dist ./internal/web/dist
# Keep stamping arguments after the dependency layer so a new commit does not invalidate it.
# .dockerignore excludes .git; omitted arguments intentionally report dev and none.
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=none
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X github.com/dropshelf/dropshelf/internal/version.Version=$VERSION -X github.com/dropshelf/dropshelf/internal/version.Commit=$COMMIT" \
    -o /out/dropshelf-server ./cmd/dropshelf-server

# Stage 3: nothing but the binary, as a non-root user, with no shell. The base carries a CA bundle,
# which OIDC discovery and S3 over HTTPS both need.
#
# The root filesystem is read-only in every deployment this plan ships, so server.spoolDir
# (/tmp/dropshelf by default) and cache.dir (/var/cache/dropshelf by default) have to be writable mounts.
FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/dropshelf-server /dropshelf-server
USER 65532:65532
EXPOSE 8080 9090
ENTRYPOINT ["/dropshelf-server"]
CMD ["serve"]
