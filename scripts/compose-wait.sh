#!/bin/sh
# compose-wait.sh polls the Compose stack until the app answers /readyz, and explains itself when it
# gives up.
#
# Why this exists rather than one curl in one command: docker compose up --wait waits for a healthy
# state only where a healthcheck exists, and the dropshelf image is distroless, with no shell and no
# curl or wget, so it cannot carry one. --wait therefore returns as soon as the process is running,
# while the app is still opening the database, running migrations and reaching the bucket. A single
# curl straight after it is a race. Every caller of this stack needs the wait, not just one command,
# so make compose-up and make compose-dex both end here and the browser and CI suites inherit it by
# starting the stack that way.
#
# Usage: scripts/compose-wait.sh [SERVICE]
#
#   SERVICE                 the compose service to poll and to report on, default dropshelf; the dex
#                           profile's app service is dropshelf-dex
#   DROPSHELF_HOST_PORT      the host port the stack publishes, default 8080
#   DROPSHELF_READY_TIMEOUT  how many seconds to wait, default 120
#
# /readyz is asked on the loopback rather than through drop.localhost on purpose. The router matches
# /healthz and /readyz by path before it looks at the host, so this needs no name resolution at all,
# which a Linux resolver would not give for a *.localhost name anyway.
set -eu

SERVICE=${1:-dropshelf}
PORT=${DROPSHELF_HOST_PORT:-8080}
TIMEOUT=${DROPSHELF_READY_TIMEOUT:-120}
URL="http://127.0.0.1:${PORT}/readyz"
INTERVAL=1
# The longest a single probe may take. curl -m bounds the whole operation, and the loop lowers this
# to whatever is left of the deadline, so a probe cannot outlive the deadline it started under.
PROBE_TIMEOUT=5
# How often to repeat an unchanged status, so a long wait still shows progress without one line per
# second of it.
REPEAT_AFTER=15
LOG_LINES=40
# How many consecutive polls have to find the container stopped before that counts as dead. One is
# not enough: a recreate leaves the old container exited for a moment before it is removed, and a
# wait running alongside one would otherwise call that a crash.
STOPPED_POLLS=3

root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
compose() { docker compose -f "$root/deploy/compose/docker-compose.yaml" "$@"; }

BODY=$(mktemp)
ERR=$(mktemp)
trap 'rm -f "$BODY" "$ERR"' EXIT INT TERM

STATUS=''

# probe sets STATUS to what the app said, or to why nothing could be asked, and returns 0 only when
# the answer was 200. Its argument is how many seconds this one probe may take.
probe() {
	code=''
	rc=0
	code=$(curl -sS -m "$1" -o "$BODY" -w '%{http_code}' "$URL" 2>"$ERR") || rc=$?
	if [ "$rc" -ne 0 ]; then
		STATUS=$(tr -d '\r' <"$ERR" | grep -v '^[[:space:]]*$' | tail -1)
		[ -n "$STATUS" ] || STATUS="curl exited $rc"
		return 1
	fi
	body=$(head -1 "$BODY" | tr -d '\r')
	STATUS="HTTP $code${body:+ $body}"
	[ "$code" = 200 ]
}

# container_id is the app container in this compose project, or empty when there is none. It goes
# through compose rather than docker ps so that the project name comes from deploy/compose/.env
# rather than being repeated here.
container_id() {
	compose ps -a -q "$SERVICE" 2>/dev/null | head -1 || true
}

say() { printf 'compose-wait: %s\n' "$1"; }

# give_up prints what the wait was still waiting for, then the container's state and its last log
# lines, which is where the actual reason lives.
give_up() {
	say "$1" >&2
	say "the last probe of $URL said: ${STATUS:-nothing was asked}" >&2
	id=$(container_id)
	if [ -z "$id" ]; then
		say "no $SERVICE container exists in this project, so the stack is not up; run make compose-up" >&2
		exit 1
	fi
	say "$SERVICE container: $(docker inspect -f '{{.State.Status}}, exit code {{.State.ExitCode}}' "$id" 2>/dev/null || echo unknown)" >&2
	say "last $LOG_LINES log lines from $SERVICE:" >&2
	docker logs --tail "$LOG_LINES" "$id" 2>&1 | sed 's/^/  /' >&2 || true
	exit 1
}

start=$(date +%s)
deadline=$((start + TIMEOUT))
last_status=''
last_said=0
stopped=0

say "waiting up to ${TIMEOUT}s for $SERVICE to answer ready at $URL"
while :; do
	# A probe takes seconds of its own, up to PROBE_TIMEOUT of them, so the deadline is decided
	# here, before the probe, against a clock read here. Checking it only after the probe, against
	# a timestamp sampled before it, lets the loop start a probe it has no time left for and then
	# report a readiness that arrived after the deadline as ready. Three later tasks rely on this
	# wait meaning what it says, the browser suite most of all: it runs with retries at zero partly
	# because this polling exists. A failed probe falls through to the sleep and is judged by this
	# same check on the next pass.
	now=$(date +%s)
	remaining=$((deadline - now))
	if [ "$remaining" -le 0 ]; then
		give_up "$SERVICE did not answer ready within ${TIMEOUT}s"
	fi
	# This probe gets PROBE_TIMEOUT seconds or the time that is left, whichever is smaller.
	budget=$PROBE_TIMEOUT
	[ "$budget" -le "$remaining" ] || budget=$remaining
	ready=0
	if probe "$budget"; then
		ready=1
	fi
	# Re-read the clock: the probe above consumed some of the wait.
	now=$(date +%s)
	elapsed=$((now - start))
	if [ "$ready" -eq 1 ]; then
		if [ "$now" -lt "$deadline" ]; then
			say "$SERVICE is ready after ${elapsed}s ($STATUS)"
			exit 0
		fi
		# curl honours its own -m, so reaching here means the answer overran the budget it was
		# given. A readiness that arrives after the deadline is refused rather than reported as
		# ready, because a caller that is told ready acts immediately.
		give_up "$SERVICE answered ready only after ${elapsed}s, past its ${TIMEOUT}s deadline"
	fi
	if [ "$STATUS" != "$last_status" ] || [ $((now - last_said)) -ge "$REPEAT_AFTER" ]; then
		printf 'compose-wait:   %4ss not ready yet: %s\n' "$elapsed" "$STATUS"
		last_status=$STATUS
		last_said=$now
	fi
	# A container that has stopped for good is never going to answer, so say so now instead of at
	# the deadline. An empty state means compose knows of no container, which the deadline covers.
	state=$(docker inspect -f '{{.State.Status}}' "$(container_id)" 2>/dev/null || true)
	case $state in
	'' | created | running | restarting | removing) stopped=0 ;;
	*)
		stopped=$((stopped + 1))
		if [ "$stopped" -ge "$STOPPED_POLLS" ]; then
			give_up "the $SERVICE container is $state, so it will never answer ready"
		fi
		;;
	esac
	sleep "$INTERVAL"
done
