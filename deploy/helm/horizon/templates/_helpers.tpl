{{- define "hz.labels" -}}
app.kubernetes.io/name: horizon
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}
{{- define "hz.meta" -}}
name: horizon
labels: {{- include "hz.labels" . | nindent 2 }}
{{- end }}
{{- define "hz.monitoring" -}}
name: horizon
labels: {{- merge (include "hz.labels" .root | fromYaml) .labels | toYaml | nindent 2 }}
{{- end }}
