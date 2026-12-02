{{/*
Expand the name of the chart.
*/}}
{{- define "nimbus.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* Operator object names and credentials. */}}
{{- define "nimbus.operatorName" -}}
{{- printf "%s-operator" (include "nimbus.fullname" .) | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "nimbus.operatorServiceAccountName" -}}
{{- if .Values.operator.serviceAccount.create }}
{{- default (include "nimbus.operatorName" .) .Values.operator.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.operator.serviceAccount.name }}
{{- end }}
{{- end }}

{{- define "nimbus.operatorCredentialsSecretName" -}}
{{- if .Values.operator.credentials.existingSecret }}
{{- .Values.operator.credentials.existingSecret }}
{{- else }}
{{- printf "%s-credentials" (include "nimbus.operatorName" .) }}
{{- end }}
{{- end }}

{{/*
Create a default fully qualified app name.
Truncated at 63 chars because some Kubernetes name fields are limited to this
(by the DNS naming spec).
*/}}
{{- define "nimbus.fullname" -}}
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

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "nimbus.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels.
*/}}
{{- define "nimbus.labels" -}}
helm.sh/chart: {{ include "nimbus.chart" . }}
{{ include "nimbus.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels.
*/}}
{{- define "nimbus.selectorLabels" -}}
app.kubernetes.io/name: {{ include "nimbus.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Name of the ServiceAccount to use.
*/}}
{{- define "nimbus.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "nimbus.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{/*
Name of the Secret holding DATABASE_URL when postgres.external is enabled:
the user's own Secret when existingSecret is set, otherwise the
chart-managed one.
*/}}
{{- define "nimbus.databaseSecretName" -}}
{{- if .Values.postgres.external.existingSecret }}
{{- .Values.postgres.external.existingSecret }}
{{- else }}
{{- printf "%s-database" (include "nimbus.fullname" .) }}
{{- end }}
{{- end }}

{{/*
Secret key within the database Secret that holds the connection URL.
*/}}
{{- define "nimbus.databaseSecretKey" -}}
{{- if .Values.postgres.external.existingSecret }}
{{- .Values.postgres.external.existingSecretKey }}
{{- else }}
{{- print "database-url" }}
{{- end }}
{{- end }}
