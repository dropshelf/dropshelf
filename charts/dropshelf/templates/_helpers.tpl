{{/*
Named templates every object includes. Nothing here is exposed as a value: the pinned-tag rule and
the guards are the chart's, and a value that can be set is a value that will be set wrong.
*/}}

{{- define "dropshelf.selectorLabels" -}}
app.kubernetes.io/name: dropshelf
{{- end -}}

{{- define "dropshelf.labels" -}}
{{ include "dropshelf.selectorLabels" . }}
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

{{/* dropshelf.sqlite is true for the single-replica shape on a PersistentVolumeClaim. */}}
{{- define "dropshelf.sqlite" -}}
{{- if .Values.persistence.enabled -}}true{{- end -}}
{{- end -}}

{{/*
dropshelf.guards fails the render on settings that contradict each other. Included once, at the top
of deployment.yaml, so every render runs it. The claim and the sqlite driver go together: a claim
under postgres holds nothing, and sqlite without the claim writes its file to a read-only root. And
the migration Job is the postgres shape's alone: its hook cannot reach the sqlite claim on either
install or upgrade, so the sqlite shape migrates at startup.
*/}}
{{- define "dropshelf.guards" -}}
{{- if and .Values.persistence.enabled .Values.autoscaling.enabled -}}
{{- fail "persistence.enabled and autoscaling.enabled cannot both be true: the sqlite shape is one replica on a ReadWriteOnce claim" -}}
{{- end -}}
{{- $sqliteDriver := eq .Values.config.database.driver "sqlite" -}}
{{- if and .Values.persistence.enabled (not $sqliteDriver) -}}
{{- fail (printf "persistence.enabled needs config.database.driver sqlite, not %q: the claim at /data holds the sqlite file and nothing else" .Values.config.database.driver) -}}
{{- end -}}
{{- if and $sqliteDriver (not .Values.persistence.enabled) -}}
{{- fail "config.database.driver sqlite needs persistence.enabled: the root filesystem is read-only, so the database file lives on the claim at /data" -}}
{{- end -}}
{{- if and .Values.persistence.enabled (eq .Values.migrations.mode "job") -}}
{{- fail "migrations.mode job needs the postgres shape, not persistence.enabled: startup is the sqlite shape's migration path, because the hook cannot mount the ReadWriteOnce claim, which does not exist yet on a first install and is still held by the old pod on an upgrade, so the Job's pod never starts and the hook times out" -}}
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
server's and the migration Job's. Fixed here and never a value, because k8scheck asserts it.
*/}}
{{- define "dropshelf.podSecurityContext" -}}
runAsNonRoot: true
runAsUser: 65532
runAsGroup: 65532
# Makes every mounted volume group-owned by 65532 and group-writable, which is
# what lets the sqlite shape's claim be written by a process that is not root.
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
