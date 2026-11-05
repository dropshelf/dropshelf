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

# The one guard in dropshelf.guards: a values file from before the sqlite shape was removed still
# names the driver or the claim, and either has to fail the render rather than produce a Deployment
# that crash-loops against a URL it cannot parse.
refuse "$CHART" "database.driver sqlite is no longer supported" \
  --set config.database.driver=sqlite
refuse "$CHART" "persistence.enabled is no longer a value" \
  --set persistence.enabled=true
# What a real values file from the sqlite shape carries, since the old guards forced the two
# together: the refusal names the claim as well as the driver.
refuse "$CHART" "persistence.enabled is no longer a value" \
  --set config.database.driver=sqlite --set persistence.enabled=true

# Each ingress-shim annotation the Ingress refuses.
for key in cert-manager.io/cluster-issuer cert-manager.io/issuer kubernetes.io/tls-acme; do
  refuse "$CHART" "ingress.annotations must not carry $key" \
    --set-string "ingress.annotations.${key//./\\.}=x"
done

# demo.install renders the post-install Job only when asked, and never on the fs storage driver,
# whose files would land on the Job's own pod rather than the servers'.
refuse "$CHART" "demo.install needs a shared object store" \
  --set demo.install=true --set config.storage.driver=fs

# demo WANT [HELM TEMPLATE ARGS...] counts the demo Jobs a render carries.
demo() {
  local want=$1
  shift
  checked=$((checked + 1))
  local got
  got="$(helm template "$CHART" "$@" | grep -c '^  name: dropshelf-demo$' || true)"
  if [ "$got" != "$want" ]; then
    echo "chart-refusals: helm template $CHART $* rendered $got demo Jobs; want $want" >&2
    failed=$((failed + 1))
  fi
}
demo 0
demo 1 --set demo.install=true

# The enabled Job is a post-install hook only, never post-upgrade, and runs with what a server pod
# has: the chart's ServiceAccount for the bucket, the release's own ConfigMap, and a spool (design
# section 15).
job="$(helm template "$CHART" --set demo.install=true --show-only templates/demo-job.yaml)"
for want in 'helm.sh/hook: post-install' 'helm.sh/hook-weight: "5"' \
  'helm.sh/hook-delete-policy: before-hook-creation,hook-succeeded' 'serviceAccountName: dropshelf' \
  'name: dropshelf-config' 'args: ["demo", "install"]' 'mountPath: /tmp/dropshelf' \
  'app.kubernetes.io/name: dropshelf-demo'; do
  checked=$((checked + 1))
  if ! grep -qF -- "$want" <<<"$job"; then
    echo "chart-refusals: the demo Job does not carry: $want" >&2
    failed=$((failed + 1))
  fi
done
# The Job migrates an empty database itself when the servers migrate at startup, since Helm does not
# wait for the pods before a post-install hook: that rests on the ConfigMap it mounts carrying
# autoMigrate true in the default migrations.mode.
checked=$((checked + 1))
if ! helm template "$CHART" --set demo.install=true --show-only templates/configmap.yaml | grep -q 'autoMigrate: true'; then
  echo "chart-refusals: with migrations.mode startup the demo Job's ConfigMap must carry autoMigrate: true" >&2
  failed=$((failed + 1))
fi
checked=$((checked + 1))
if grep -q 'post-upgrade' <<<"$job"; then
  echo "chart-refusals: the demo Job must never run on upgrade" >&2
  failed=$((failed + 1))
fi

# Not a refusal but the same kind of render-time promise: a budget on one replica allows no
# disruption at all, so a node drain would wait on it forever. The chart renders a
# PodDisruptionBudget only when the replica floor, replicaCount or autoscaling.minReplicas, is above
# one.
pdb() {
  local want=$1
  shift
  checked=$((checked + 1))
  local got
  got="$(helm template "$CHART" "$@" | grep -c '^kind: PodDisruptionBudget$' || true)"
  if [ "$got" != "$want" ]; then
    echo "chart-refusals: helm template $CHART $* rendered $got PodDisruptionBudgets; want $want" >&2
    failed=$((failed + 1))
  fi
}
pdb 1
pdb 0 --set replicaCount=1
pdb 1 --set autoscaling.enabled=true
pdb 0 --set autoscaling.enabled=true --set autoscaling.minReplicas=1

if [ "$failed" -ne 0 ]; then
  echo "chart-refusals: $failed of $checked checked renders did not do as they should" >&2
  exit 1
fi
echo "chart-refusals: all $checked checked renders did as they should, every refusal with its own message"
