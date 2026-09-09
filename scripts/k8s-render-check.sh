#!/usr/bin/env bash
# Renders both Kustomize overlays and asserts that the spec 13.2 values are in what came out.
#
# This is the only automated check these manifests ever get, in CI included, and rendering alone
# proves almost nothing: a Deployment with no security context, no probes and no resource requests
# is valid YAML and would render happily. So every value spec 13.2 fixes is asserted here by name,
# and a missing one fails with a message saying which overlay, which value, and what was looked for.
#
# The assertions are greps over the rendered text rather than a YAML query, so this needs nothing
# beyond the kubectl that does the rendering. kubectl's kustomize output is deterministic: one
# document per resource, two-space indentation, keys sorted.
set -euo pipefail

# Every path below is relative to the repository root, so the script works from any directory.
cd "$(dirname "${BASH_SOURCE[0]}")/.."

OVERLAYS="deploy/k8s/overlays/postgres deploy/k8s/overlays/sqlite"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

overlay=""      # the overlay being checked, named in every failure
deployment=""   # its rendered Deployment, the file require() reads
checks=0

fail() {
  printf 'k8s-render FAILED: %s: %s\n' "$overlay" "$*" >&2
  exit 1
}

# require <extended regexp> <what the value is>
require() {
  checks=$((checks + 1))
  grep -qE "$1" "$deployment" || fail "the rendered Deployment is missing $2 (no line matching /$1/)"
}

if ! command -v kubectl >/dev/null 2>&1; then
  printf 'k8s-render FAILED: kubectl is not on PATH. It renders these overlays with its built-in kustomize, so no separate binary is needed, but kubectl itself is.\n' >&2
  exit 1
fi

for overlay in $OVERLAYS; do
  checks=0
  render="$TMP/render.yaml"
  kubectl kustomize "$overlay" > "$render"

  # One document per resource, so a kind's document runs from its own kind: line to the next
  # separator, or to the end for the last one. Every kind here appears exactly once, and the anchor
  # keeps a nested kind (issuerRef.kind, indented) from matching.
  doc() { sed -n "/^kind: $1\$/,/^---\$/p" "$render"; }

  deployment="$TMP/deployment.yaml"
  doc Deployment > "$deployment"
  [ -s "$deployment" ] || fail "the render contains no Deployment"

  # spec 13.2, value by value.
  require 'path: /healthz' 'the liveness probe path /healthz'
  require 'path: /readyz' 'the readiness probe path /readyz'
  require 'terminationGracePeriodSeconds: 60' 'terminationGracePeriodSeconds: 60, which has to cover timeouts.shutdown'
  require 'runAsNonRoot: true' 'runAsNonRoot: true'
  require 'runAsUser: 65532' 'runAsUser: 65532, the UID the distroless image runs as'
  require 'runAsGroup: 65532' 'runAsGroup: 65532'
  require 'fsGroup: 65532' 'fsGroup: 65532, which is what makes a mounted volume writable by that UID'
  require 'type: RuntimeDefault' 'the RuntimeDefault seccomp profile'
  require 'readOnlyRootFilesystem: true' 'readOnlyRootFilesystem: true'
  require 'allowPrivilegeEscalation: false' 'allowPrivilegeEscalation: false'
  require 'cpu: 250m' 'the 250m CPU request'
  require 'memory: 256Mi' 'the 256Mi memory request'
  require 'memory: 512Mi' 'the 512Mi memory limit'
  require 'mountPath: /tmp/dropshelf' 'the spool mount at /tmp/dropshelf, which is server.spoolDir'
  require 'prometheus.io/scrape: "true"' 'the metrics scrape annotation, without which nothing discovers the metrics port'
  require 'prometheus.io/port: "9090"' 'the metrics port annotation, which must name the metrics listener and not 8080'

  # The only drop: in a Deployment is the capability list, and ALL is the entry spec 13.2 requires
  # under it.
  checks=$((checks + 1))
  grep -A1 -E '^ +drop:$' "$deployment" | grep -qE '^ +- ALL$' ||
    fail 'the rendered Deployment does not drop ALL capabilities'

  # spec 13.2 fixes a CPU request and deliberately no CPU limit, so the request is the only cpu:
  # line a correct Deployment can carry. A second one is a limit, however it is spelled.
  checks=$((checks + 1))
  cpus="$(grep -cE '^ +cpu:' "$deployment" || true)"
  [ "$cpus" = 1 ] ||
    fail "expected exactly one cpu: line, the 250m request, and found $cpus: spec 13.2 sets no CPU limit, because throttling the deploy workers buys nothing"

  # The spool has to be an emptyDir of 2Gi, not a mount that survives a restart: the server empties
  # that directory at every startup.
  checks=$((checks + 1))
  grep -B1 -E '^ +sizeLimit: 2Gi$' "$deployment" | grep -qE '^ +- emptyDir:$' ||
    fail 'the spool volume is not an emptyDir with sizeLimit: 2Gi'

  # No route from outside the cluster may reach the metrics listener, so the Ingress names the http
  # port rather than a number.
  checks=$((checks + 1))
  ingress="$TMP/ingress.yaml"
  doc Ingress > "$ingress"
  [ -s "$ingress" ] || fail 'the render contains no Ingress'
  grep -qE '^ +name: http$' "$ingress" || fail 'the Ingress names no http backend port'
  ! grep -qE '^ +number:' "$ingress" ||
    fail 'the Ingress routes to a numbered service port; name the http port instead, so no route can reach the metrics listener on 9090'

  # Every namespaced object has to carry the namespace, the ones an overlay adds included. A
  # kustomization namespace applies to the resources that kustomization declares, and an overlay
  # includes the base's rendered output rather than its resource list, so an overlay that forgets
  # its own namespace: renders a PersistentVolumeClaim or a PodDisruptionBudget with none. Those
  # land wherever kubectl's current context points, while the Deployment lands in dropshelf.
  for kind in $(grep -E '^kind: ' "$render" | awk '{print $2}'); do
    if [ "$kind" = Namespace ]; then
      continue
    fi
    checks=$((checks + 1))
    doc "$kind" | grep -qE '^  namespace: dropshelf$' ||
      fail "the rendered $kind carries no namespace: dropshelf"
  done

  printf '%s: renders, %d checks pass\n' "$overlay" "$checks"
done

printf 'both overlays render\n'
