{{/*
Named templates every object includes. Nothing here is exposed as a value: the pinned-tag rule and
the guards are the chart's, and a value that can be set is a value that will be set wrong.
*/}}

{{- define "dropshelf.selectorLabels" -}}
app.kubernetes.io/name: dropshelf
{{- end -}}

{{- define "dropshelf.labels" -}}
{{ include "dropshelf.selectorLabels" . }}
{{ include "dropshelf.commonLabels" . }}
{{- end -}}

{{/*
dropshelf.commonLabels is dropshelf.labels without app.kubernetes.io/name, for an object that must
carry a name of its own, such as the helm test pod, which the server selector must never match.
*/}}
{{- define "dropshelf.commonLabels" -}}
app.kubernetes.io/instance: {{ .Release.Name | quote }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service | quote }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | quote }}
{{- end -}}

{{/*
dropshelf.image is the container image reference. A digest wins over a tag. The tag defaults to
the chart's appVersion, and a floating or empty tag fails the render with the tag named, for the
reason values.yaml gives under image.tag.
*/}}
{{- define "dropshelf.image" -}}
{{- if .Values.image.digest -}}
{{- printf "%s@%s" .Values.image.repository .Values.image.digest -}}
{{- else -}}
{{- $tag := default .Chart.AppVersion .Values.image.tag -}}
{{- $floating := list "latest" "dev" "edge" "stable" "main" "master" "nightly" -}}
{{- if or (eq $tag "") (has $tag $floating) -}}
{{- fail (printf "image.tag %q is a floating tag; name a release, because a moving tag turns a node reschedule into a mixed-version rollout" $tag) -}}
{{- end -}}
{{- printf "%s:%s" .Values.image.repository $tag -}}
{{- end -}}
{{- end -}}

{{/*
dropshelf.guards fails the render on settings this chart no longer has. Included once, at the top of
deployment.yaml, so every render runs it. The sqlite shape was removed on 2026-09-29; a values file
from before that still names the driver or the claim, and rendering it would produce a Deployment
that crash-loops against a URL the postgres driver cannot parse, or orphan a kept claim. Such a file
names both, since the old guards kept them together, so both are named in one message rather than
the second only after the first is fixed.
*/}}
{{- define "dropshelf.guards" -}}
{{- $driver := eq (toString .Values.config.database.driver) "sqlite" -}}
{{- $claim := (default (dict) .Values.persistence).enabled -}}
{{- if and $driver $claim -}}
{{- fail "config.database.driver sqlite is no longer supported, and persistence.enabled is no longer a value: the sqlite shape is gone and dropshelf runs on Postgres, see https://dropshelf.ai/docs/self-host/install/requirements" -}}
{{- else if $driver -}}
{{- fail "config.database.driver sqlite is no longer supported; dropshelf runs on Postgres, see https://dropshelf.ai/docs/self-host/install/requirements" -}}
{{- else if $claim -}}
{{- fail "persistence.enabled is no longer a value: the sqlite shape is gone and dropshelf runs on Postgres, see https://dropshelf.ai/docs/self-host/install/requirements" -}}
{{- end -}}
{{- if and .Values.demo.install (eq (toString .Values.config.storage.driver) "fs") -}}
{{- fail "demo.install needs a shared object store: with storage.driver fs the demo Job's files would land on its own pod, see https://dropshelf.ai/docs/self-host/install/helm" -}}
{{- end -}}
{{- end -}}

{{/*
dropshelf.tlsSecretName is the Secret the Ingress reads: the operator's own, or the one the
Certificate object writes.
*/}}
{{- define "dropshelf.tlsSecretName" -}}
{{- default "dropshelf-tls" .Values.ingress.tls.existingSecret -}}
{{- end -}}

{{/*
dropshelf.config is the body of config.yaml, .Values.config rendered verbatim with one override:
migrations.mode job turns database.autoMigrate off, because the hook Job is then the migrator and a
replica that also migrated at startup would race it for nothing. The release ConfigMap and the
migration Job's hooked copy both include this, so the two files cannot differ.
*/}}
{{- define "dropshelf.config" -}}
{{- $cfg := deepCopy .Values.config -}}
{{- if eq .Values.migrations.mode "job" -}}
{{- $_ := set (index $cfg "database") "autoMigrate" false -}}
{{- end -}}
{{- toYaml $cfg -}}
{{- end -}}

{{/*
dropshelf.podSecurityContext is the pod-level securityContext of every pod the chart runs, the
server's and the migration Job's. Fixed here and never a value, because charts/render_test.go asserts it.
*/}}
{{- define "dropshelf.podSecurityContext" -}}
runAsNonRoot: true
runAsUser: 65532
runAsGroup: 65532
# Makes every mounted volume group-owned by 65532 and group-writable. Harmless on the two
# emptyDirs and what any volume added later needs, so it stays fixed here; charts/render_test.go asserts it.
fsGroup: 65532
seccompProfile:
  type: RuntimeDefault
{{- end -}}

{{/*
dropshelf.containerSecurityContext is the container-level securityContext of every container the
chart runs. Fixed for the same reason as the pod-level one.
*/}}
{{- define "dropshelf.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: ["ALL"]
{{- end -}}
