{{/*
Named templates every object includes. Nothing here is exposed as a value: the pinned-tag rule and
the guards are the chart's, and a value that can be set is a value that will be set wrong.
*/}}

{{- define "dropshelf.selectorLabels" -}}
app.kubernetes.io/name: dropshelf
{{- end -}}

{{- define "dropshelf.labels" -}}
{{ include "dropshelf.selectorLabels" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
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
under postgres holds nothing, and sqlite without the claim writes its file to a read-only root.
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
{{- end -}}

{{/*
dropshelf.tlsSecretName is the Secret the Ingress reads: the operator's own, or the one the
Certificate object writes.
*/}}
{{- define "dropshelf.tlsSecretName" -}}
{{- default "dropshelf-tls" .Values.ingress.tls.existingSecret -}}
{{- end -}}
