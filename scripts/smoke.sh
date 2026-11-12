#!/usr/bin/env bash
# End-to-end check of the core loop against a freshly started server with the fs driver and a schema of its own on the Compose Postgres.
#
# This is the first thing a person runs to find out whether their build works, so every step asserts
# an exact status code or an exact piece of content, and every failure says which step failed, what
# it expected, what it got, and what the server was logging at the time. Nothing here may pass
# quietly: a curl that cannot connect is fatal on the spot rather than an empty body a later
# assertion has to make sense of.
set -euo pipefail

# Overridable, with the two ports this script has always used as the defaults. They are deliberately
# not 8080 and 9090, so a smoke run does not fight the Compose stack on its defaults; but nothing
# stops an operator whose 8080 is taken from choosing exactly this pair for that stack instead, and
# then the shifted stack and a smoke run collide with no way to separate them. One variable each is
# the way out.
PORT="${PORT:-18080}"
METRICS_PORT="${METRICS_PORT:-19090}"
BASE="http://drop.localhost:$PORT"
ORIGIN="$BASE"
DROP="http://smoke.drop.localhost:$PORT"
BIN=./bin/dropshelf-server

# A schema per run on the Compose stack's Postgres, created before the server starts and dropped on
# exit, so every run meets an empty database and two runs cannot see each other. psql is not
# assumed on the host: the statements run inside the stack's own postgres container, which is why
# the URL is that container's published port and not DROPSHELF_TEST_POSTGRES_URL, which may name
# another server that the statements would never reach.
COMPOSE="${COMPOSE:-docker compose -f deploy/compose/docker-compose.yaml}"
PG_URL="postgres://dropshelf:dropshelf@127.0.0.1:5432/dropshelf?sslmode=disable"
SCHEMA="smoke_$(date +%s)_$$"
pg() { $COMPOSE exec -T postgres psql -v ON_ERROR_STOP=1 -qU dropshelf -d dropshelf -c "$1"; }

# Every path below is relative to the repository root, so the script works from any directory.
cd "$(dirname "${BASH_SOURCE[0]}")/.."

SERVER_PID=""
TMP="$(mktemp -d)"
LOG="$TMP/server.log"
BODY="$TMP/body"
HEADERS="$TMP/headers"
CODE=""

cleanup() {
  if [ -n "$SERVER_PID" ]; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  [ -z "${SCHEMA_MADE:-}" ] || pg "DROP SCHEMA IF EXISTS $SCHEMA CASCADE" >/dev/null 2>&1 || true
  rm -rf "$TMP"
}
trap cleanup EXIT

fail() {
  printf 'smoke FAILED: %s\n' "$*" >&2
  if [ -s "$LOG" ]; then
    printf '\nlast 30 lines of the server log:\n' >&2
    tail -n 30 "$LOG" >&2
  fi
  exit 1
}

# curl does not share the browsers' built-in rule that *.localhost is the loopback address, so every
# name this script uses is resolved explicitly.
RESOLVE=(--resolve "drop.localhost:$PORT:127.0.0.1" --resolve "smoke.drop.localhost:$PORT:127.0.0.1")

# request METHOD URL [curl args...] performs one request, leaving the status code in CODE, the body
# in BODY and the response headers in HEADERS.
request() {
  local method=$1 url=$2 rc=0
  shift 2
  CODE=$(curl -sS -X "$method" -D "$HEADERS" -o "$BODY" -w '%{http_code}' "${RESOLVE[@]}" "$@" "$url") || rc=$?
  [ "$rc" -eq 0 ] || fail "curl exited $rc for $method $url; is the server still listening on port $PORT?"
}

body_head() { head -c 500 "$BODY"; }

expect_status() { # expect_status EXPECTED STEP
  [ "$CODE" = "$1" ] || fail "$2: expected HTTP $1, got $CODE. Body: $(body_head)"
}

expect_body() { # expect_body FIXED-STRING STEP
  grep -qF "$1" "$BODY" || fail "$2: the response body does not contain '$1'. Body: $(body_head)"
}

expect_header() { # expect_header FIXED-STRING STEP
  grep -qiF "$1" "$HEADERS" || fail "$2: no response header matching '$1'. Headers:
$(cat "$HEADERS")"
}

for cmd in curl zip; do
  command -v "$cmd" >/dev/null || fail "$cmd is required but is not on PATH"
done
[ -x "$BIN" ] || fail "$BIN is missing; build it with 'make build'"

export DROPSHELF_SERVER_BASE_DOMAIN=drop.localhost
export DROPSHELF_SERVER_PUBLIC_BASE_URL="$BASE"
export DROPSHELF_SERVER_LISTEN=":$PORT"
export DROPSHELF_SERVER_METRICS_LISTEN=":$METRICS_PORT"
export DROPSHELF_SERVER_SPOOL_DIR="$TMP/spool"
export DROPSHELF_CACHE_DIR="$TMP/cache"
export DROPSHELF_DATABASE_DRIVER=postgres
export DROPSHELF_DATABASE_URL="${PG_URL}&search_path=$SCHEMA"
export DROPSHELF_STORAGE_DRIVER=fs
export DROPSHELF_STORAGE_FS_ROOT="$TMP/blobs"
export DROPSHELF_AUTH_PROVIDER=none
export DROPSHELF_LOG_LEVEL=warn

echo "create schema $SCHEMA"
pg "CREATE SCHEMA $SCHEMA" >/dev/null || fail "could not create schema $SCHEMA on the Compose Postgres; is the stack up? Run: make compose-backends"
SCHEMA_MADE=yes

# An empty --config means defaults plus the environment above, so the run cannot pick up a stray
# DROPSHELF_CONFIG or a developer's own file.
"$BIN" serve --config "" >"$LOG" 2>&1 &
SERVER_PID=$!

echo "wait for readiness"
ready=""
for _ in $(seq 1 100); do
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    SERVER_PID=""
    fail "the server exited before it became ready"
  fi
  if curl -fs "http://127.0.0.1:$PORT/readyz" -o /dev/null; then
    ready=yes
    break
  fi
  sleep 0.1
done
[ -n "$ready" ] || fail "the server did not answer /readyz on port $PORT within 10 seconds"

(cd test/fixtures/site && zip -qr "$TMP/site.zip" .) || fail "could not zip test/fixtures/site"

echo "deploy"
request POST "$BASE/api/v1/drops?type=site&slug=smoke&retention=1d" \
  -H "Origin: $ORIGIN" -H "Content-Type: application/zip" --data-binary "@$TMP/site.zip"
expect_status 202 "deploy"
DEPLOY_ID=$(sed -n 's/^{"deploy":{"id":"\([^"]*\)".*/\1/p' "$BODY")
[ -n "$DEPLOY_ID" ] || fail "deploy: no deploy id in the 202 body. Body: $(body_head)"

echo "wait for live"
request GET "$BASE/api/v1/deploys/$DEPLOY_ID?wait=30s"
expect_status 200 "wait for live"
STATUS=$(sed -n 's/^{"id":"[^"]*","status":"\([a-z]*\)".*/\1/p' "$BODY")
[ "$STATUS" = "live" ] || fail "wait for live: deploy $DEPLOY_ID is '$STATUS', not 'live'. Body: $(body_head)"

echo "serve index"
request GET "$DROP/"
expect_status 200 "serve index"
expect_body "dropshelf fixture" "serve index"
expect_header "Cache-Control: private, no-cache" "serve index"
ETAG=$(sed -n 's/^[Ee][Tt]ag: *//p' "$HEADERS" | tr -d '\r')
[ -n "$ETAG" ] || fail "serve index: no ETag header. Headers:
$(cat "$HEADERS")"

echo "304 on revalidation"
request GET "$DROP/" -H "If-None-Match: $ETAG"
expect_status 304 "304 on revalidation"

echo "asset"
request GET "$DROP/assets/app.js"
expect_status 200 "asset"
expect_body 'document.body.dataset.loaded = "true";' "asset"

echo "clean url and custom 404"
request GET "$DROP/about"
expect_status 200 "clean url"
expect_body "<h1>About</h1>" "clean url"
request GET "$DROP/nope"
expect_status 404 "custom 404"
expect_body "Custom 404" "custom 404"
# The reserved prefix is never served from the deploy. Every path under it belongs to the platform
# routes, which answer a problem rather than a page (design 2026-09-29 section 5.1), so the manifest
# a deploy keeps there is a 404 problem and not the file, nor the deploy's own 404 page.
request GET "$DROP/_dropshelf/manifest.json"
expect_status 404 "reserved prefix"
expect_header "Content-Type: application/problem+json" "reserved prefix"
expect_body '"title":"Not found"' "reserved prefix"

echo "retention change"
request PATCH "$BASE/api/v1/drops/smoke" -H "Origin: $ORIGIN" -H "Content-Type: application/json" \
  -d '{"retention":"forever"}'
expect_status 200 "retention change"
expect_body '"retention":"forever"' "retention change"

echo "csrf rejected without origin"
request PATCH "$BASE/api/v1/drops/smoke" -H "Content-Type: application/json" -d '{"retention":"7d"}'
expect_status 403 "csrf rejected without origin"

echo "delete"
request DELETE "$BASE/api/v1/drops/smoke" -H "Origin: $ORIGIN"
expect_status 204 "delete"
request GET "$DROP/"
expect_status 404 "delete"

echo "metrics"
request GET "http://127.0.0.1:$METRICS_PORT/metrics"
expect_status 200 "metrics"
expect_body 'dropshelf_deploys_total{source="web",status="live"} 1' "metrics"

echo "smoke ok"
