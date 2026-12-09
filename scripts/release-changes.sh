#!/bin/sh
# release-changes.sh prints what changed since the newest release, the first thing to read when a
# release is being cut: the commits, then each surface a version promises about (docs/versioning.md)
# with how much of it changed. A surface that changed decides the release: a patch changes none of
# them, a minor adds to them, and a change to what one already means is breaking.
#
# Most surfaces have a generated file under api/ that CI keeps in step with the code, so a diff there
# is the surface's own diff, and an empty one means the surface is as it was.
#
# Usage: scripts/release-changes.sh [SINCE]
#
#   SINCE   the tag to compare with, default the highest release tag (a pre-release is not one).
#           With no release yet, it says so: the first release is the whole product.
set -eu

cd "$(dirname "$0")/.."

since=${1:-}
if [ -z "$since" ]; then
	since=$(git tag --list 'v[0-9]*' --sort=-v:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | head -n 1 || true)
fi
if [ -z "$since" ]; then
	echo "No release yet: the first release is everything on $(git rev-parse --abbrev-ref HEAD)."
	echo "Pre-releases so far: $(git tag --list 'v[0-9]*-*' --sort=-v:refname | tr '\n' ' ')"
	exit 0
fi
git rev-parse --verify --quiet "$since^{commit}" > /dev/null || {
	echo "release-changes: $since is not a tag or a commit" >&2
	exit 1
}

echo "Since $since ($(git log -1 --format=%cs "$since")): $(git rev-list --count "$since..HEAD") commits"
echo
git log --no-merges --format='%h %s' "$since..HEAD"
echo
echo "Surfaces (lines added, lines removed):"
surface() {
	name=$1
	shift
	stat=$(git diff --numstat "$since" HEAD -- "$@" | awk '{a += $1; r += $2} END {if (NR) printf "+%d -%d in %d files", a, r, NR}')
	printf '  %-34s %s\n' "$name" "${stat:-unchanged}"
}
surface "REST API" api/openapi.yaml
surface "MCP tools" api/mcp.json
surface "CLI commands and flags" api/cli.json
surface "Configuration keys" api/config.json
surface "Helm chart values" api/chart.json
surface "Database migrations" internal/store/postgres/migrations
surface "Drop runtime (dropshelf.js)" internal/serve/platform_runtime
surface "Guides agents follow" internal/api/docs skills internal/cli/skill
surface "Minimum CLI (compat.MinCLI)" internal/compat/compat.go
echo
echo "Read a surface's diff with: git diff $since HEAD -- <path>"
