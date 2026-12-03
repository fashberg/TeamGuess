{{/* Chart name */}}
{{- define "teamguess.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Fully qualified app name: release name, or release-chart when the release name doesn't contain the chart name */}}
{{- define "teamguess.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/* Name of a component: (list $ "api") → <fullname>-api; legacyManifests keeps the plain names "postgres"/"redis" */}}
{{- define "teamguess.componentName" -}}
{{- $ctx := index . 0 }}{{- $comp := index . 1 -}}
{{- if and $ctx.Values.legacyManifests (has $comp (list "postgres" "redis")) }}
{{- $comp }}
{{- else }}
{{- printf "%s-%s" (include "teamguess.fullname" $ctx) $comp | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}

{{/* Selector labels of a component (immutable!): (list $ "api") */}}
{{- define "teamguess.selectorLabels" -}}
{{- $ctx := index . 0 }}{{- $comp := index . 1 -}}
{{- if $ctx.Values.legacyManifests -}}
app: {{ include "teamguess.componentName" (list $ctx $comp) }}
{{- else -}}
app.kubernetes.io/name: {{ include "teamguess.name" $ctx }}
app.kubernetes.io/instance: {{ $ctx.Release.Name }}
app.kubernetes.io/component: {{ $comp }}
{{- end }}
{{- end }}

{{/* Common labels of a component: (list $ "api") */}}
{{- define "teamguess.labels" -}}
{{- $ctx := index . 0 }}{{- $comp := index . 1 -}}
helm.sh/chart: {{ printf "%s-%s" $ctx.Chart.Name $ctx.Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
app.kubernetes.io/name: {{ include "teamguess.name" $ctx }}
app.kubernetes.io/instance: {{ $ctx.Release.Name }}
app.kubernetes.io/component: {{ $comp }}
app.kubernetes.io/version: {{ $ctx.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ $ctx.Release.Service }}
{{- if $ctx.Values.legacyManifests }}
app: {{ include "teamguess.componentName" (list $ctx $comp) }}
{{- end }}
{{- end }}

{{/* Image reference + pull policy: (list $ .Values.api.image) */}}
{{- define "teamguess.image" -}}
{{- $ctx := index . 0 }}{{- $img := index . 1 -}}
{{- $tag := default $ctx.Chart.AppVersion $img.tag -}}
image: {{ printf "%s:%s" $img.repository $tag | quote }}
imagePullPolicy: {{ default (ternary "Always" "IfNotPresent" (eq $tag "latest")) $img.pullPolicy }}
{{- end }}

{{- define "teamguess.secretName" -}}
{{- default (printf "%s-secrets" (include "teamguess.fullname" .)) .Values.secrets.existingSecret }}
{{- end }}

{{- define "teamguess.configName" -}}
{{- printf "%s-api-config" (include "teamguess.fullname" .) }}
{{- end }}

{{- define "teamguess.mediaClaim" -}}
{{- default (printf "%s-media" (include "teamguess.fullname" .)) .Values.api.persistence.existingClaim }}
{{- end }}

{{- define "teamguess.subdomainMode" -}}
{{- if .Values.config.baseDomain }}true{{ end }}
{{- end }}

{{- define "teamguess.publicUrl" -}}
{{- if .Values.config.publicUrl }}
{{- .Values.config.publicUrl | trimSuffix "/" }}
{{- else if .Values.config.baseDomain }}
{{- printf "https://%s" .Values.config.baseDomain }}
{{- else }}
{{- printf "https://%s" .Values.ingress.host }}
{{- end }}
{{- end }}

{{- define "teamguess.tlsSecret" -}}
{{- if .Values.ingress.tls.secretName }}
{{- .Values.ingress.tls.secretName }}
{{- else if .Values.config.baseDomain }}
{{- printf "%s-wildcard-tls" (include "teamguess.fullname" .) }}
{{- else }}
{{- printf "%s-tls" (include "teamguess.fullname" .) }}
{{- end }}
{{- end }}

{{- define "teamguess.imagePullSecrets" -}}
{{- $list := .Values.imagePullSecrets }}
{{- if .Values.registryCredentials.registry }}
{{- $list = append $list (dict "name" (printf "%s-registry" (include "teamguess.fullname" .))) }}
{{- end }}
{{- with $list -}}
imagePullSecrets:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end }}

{{/* Postgres host (bundled service) */}}
{{- define "teamguess.postgresHost" -}}
{{- include "teamguess.componentName" (list . "postgres") }}
{{- end }}

{{/* Redis URL env var */}}
{{- define "teamguess.redisEnv" -}}
{{- if .Values.redis.enabled -}}
- name: REDIS_URL
  value: {{ printf "redis://%s:6379/0" (include "teamguess.componentName" (list . "redis")) | quote }}
{{- else if .Values.externalRedis.existingSecret -}}
- name: REDIS_URL
  valueFrom: { secretKeyRef: { name: {{ .Values.externalRedis.existingSecret | quote }}, key: REDIS_URL } }
{{- else -}}
- name: REDIS_URL
  value: {{ required "externalRedis.url or externalRedis.existingSecret is required when redis.enabled=false" .Values.externalRedis.url | quote }}
{{- end }}
{{- end }}

{{/* Ingress backend: (list $ "api"|"web") */}}
{{- define "teamguess.backend" -}}
{{- $ctx := index . 0 }}{{- $comp := index . 1 -}}
service:
  name: {{ include "teamguess.componentName" (list $ctx $comp) }}
  port:
    number: {{ ternary $ctx.Values.api.service.port $ctx.Values.web.service.port (eq $comp "api") }}
{{- end }}

{{/* Ingress paths of one host */}}
{{- define "teamguess.ingressPaths" -}}
{{- $ctx := . -}}
{{- range list "/api" "/ws" "/.well-known/oauth-protected-resource" "/.well-known/oauth-authorization-server" }}
- path: {{ . }}
  pathType: Prefix
  backend:
    {{- include "teamguess.backend" (list $ctx "api") | nindent 4 }}
{{- end }}
- path: /
  pathType: Prefix
  backend:
    {{- include "teamguess.backend" (list $ctx "web") | nindent 4 }}
{{- end }}
