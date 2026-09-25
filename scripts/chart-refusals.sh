#!/usr/bin/env bash
# Renders charts/dropshelf with each setting the chart refuses and fails if any of those renders
# succeeds. helm lint only renders the defaults, so without this a guard that stopped firing, a
# floating tag dropped from the list or an ingress-shim annotation let through would pass make
# chart-lint and ship.
#
# A refusal counts only when helm fails with the message that refusal is meant to print. A render
# that fails for some other reason, a typo in a template say, proves nothing about the guard, so it
# fails this script too, with helm's own error shown.
set -euo pipefail

# Every path below is relative to the repository root, so the script works from any directory.
cd "$(dirname "${BASH_SOURCE[0]}")/.."

CHART=charts/dropshelf
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

checked=0
failed=0

# refuse CHART WANT [HELM TEMPLATE ARGS...] expects helm template to fail with WANT in its error.
refuse() {
  local chart=$1 want=$2
  shift 2
  checked=$((checked + 1))
  local cmd="helm template $chart${*:+ $*}" err
  if err="$(helm template "$chart" "$@" 2>&1 >/dev/null)"; then
    echo "chart-refusals: $cmd rendered; want a failure naming: $want" >&2
    failed=$((failed + 1))
  elif [[ $err != *"$want"* ]]; then
    echo "chart-refusals: $cmd failed, but not with: $want" >&2
    echo "$err" >&2
    failed=$((failed + 1))
  fi
}

# Every floating tag the image helper names, each one by name.
for tag in latest dev edge stable main master nightly; do
  refuse "$CHART" "image.tag \"$tag\" is a floating tag" --set image.tag="$tag"
done

# The empty tag. image.tag defaults to the chart's appVersion, so an empty image.tag renders the
# appVersion and only a chart with an empty appVersion reaches it: a staged copy with one.
cp -R "$CHART" "$TMP/"
sed 's/^appVersion:.*/appVersion: ""/' "$CHART/Chart.yaml" > "$TMP/dropshelf/Chart.yaml"
refuse "$TMP/dropshelf" 'image.tag "" is a floating tag'

# Each guard in dropshelf.guards. The first and the last start from the sqlite shape the render
# gate uses, so the only contradiction in each is the autoscaler or the migration Job.
refuse "$CHART" "persistence.enabled and autoscaling.enabled cannot both be true" \
  -f "$CHART/render-values/sqlite.yaml" --set autoscaling.enabled=true
refuse "$CHART" "persistence.enabled needs config.database.driver sqlite" \
  --set persistence.enabled=true
refuse "$CHART" "config.database.driver sqlite needs persistence.enabled" \
  --set config.database.driver=sqlite
refuse "$CHART" "migrations.mode job needs the postgres shape, not persistence.enabled" \
  -f "$CHART/render-values/sqlite.yaml" --set migrations.mode=job

# Each ingress-shim annotation the Ingress refuses.
for key in cert-manager.io/cluster-issuer cert-manager.io/issuer kubernetes.io/tls-acme; do
  refuse "$CHART" "ingress.annotations must not carry $key" \
    --set-string "ingress.annotations.${key//./\\.}=x"
done

if [ "$failed" -ne 0 ]; then
  echo "chart-refusals: $failed of $checked refused renders did not fail as they should" >&2
  exit 1
fi
echo "chart-refusals: all $checked refused renders failed with their own message"
