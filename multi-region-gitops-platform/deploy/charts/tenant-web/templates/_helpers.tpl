{{- define "tenant.ns" -}}tenant-{{ required "tenant is required" .Values.tenant }}{{- end -}}
{{- define "tenant.labels" -}}
app.kubernetes.io/part-of: multi-region-gitops-platform
app.kubernetes.io/managed-by: argocd
platform-labs.dev/tenant: {{ .Values.tenant }}
platform-labs.dev/region: {{ required "region is required" .Values.region }}
{{- end -}}
