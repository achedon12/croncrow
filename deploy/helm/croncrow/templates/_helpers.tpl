{{/* Chart name, truncated to the 63 characters of a DNS label. */}}
{{- define "croncrow.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Fully qualified name: the release name, with the chart's unless it already contains it. */}}
{{- define "croncrow.fullname" -}}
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

{{- define "croncrow.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "croncrow.labels" -}}
helm.sh/chart: {{ include "croncrow.chart" . }}
{{ include "croncrow.selectorLabels" . }}
app.kubernetes.io/version: {{ .Values.image.tag | default .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{- define "croncrow.selectorLabels" -}}
app.kubernetes.io/name: {{ include "croncrow.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "croncrow.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "croncrow.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{- define "croncrow.image" -}}
{{- if .Values.image.digest }}
{{- printf "%s@%s" .Values.image.repository .Values.image.digest }}
{{- else }}
{{- printf "%s:%s" .Values.image.repository (.Values.image.tag | default .Chart.AppVersion) }}
{{- end }}
{{- end }}

{{- define "croncrow.claimName" -}}
{{- .Values.persistence.existingClaim | default (include "croncrow.fullname" .) }}
{{- end }}

{{/* Name of the Secret read with envFrom, empty when there is none. */}}
{{- define "croncrow.secretName" -}}
{{- if .Values.secrets.existingSecret }}
{{- .Values.secrets.existingSecret }}
{{- else if and .Values.secrets.create .Values.secrets.values }}
{{- include "croncrow.fullname" . }}
{{- end }}
{{- end }}

{{/*
The config map as environment variables: publicUrl is CRONCROW_PUBLIC_URL.
Empty and null values are left out; lists are joined with commas.
*/}}
{{- define "croncrow.configEnv" -}}
{{- range $key, $value := .Values.config }}
{{- if not (or (kindIs "invalid" $value) (and (kindIs "string" $value) (eq $value ""))) }}
- name: {{ printf "CRONCROW_%s" ($key | snakecase | upper) }}
  value: {{ (kindIs "slice" $value) | ternary (join "," $value) (toString $value) | quote }}
{{- end }}
{{- end }}
{{- end }}
