{{- define "k8s-cleanup.name" -}}
{{- .Chart.Name -}}
{{- end -}}

{{- define "k8s-cleanup.fullname" -}}
{{- printf "%s-%s" .Release.Name (include "k8s-cleanup.name" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "k8s-cleanup.labels" -}}
app.kubernetes.io/name: {{ include "k8s-cleanup.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion }}
app.kubernetes.io/managed-by: Helm
{{- end -}}


{{- define "k8s-cleanup.serviceAccountName" -}}
{{- default (include "k8s-cleanup.fullname" .) .Values.serviceAccount.name -}}
{{- end -}}

{{/* Job spec shared by the CronJob and the one-shot Job. */}}
{{- define "k8s-cleanup.jobSpec" -}}
backoffLimit: {{ .Values.backoffLimit }}
{{- if not (kindIs "invalid" .Values.ttlSecondsAfterFinished) }}
ttlSecondsAfterFinished: {{ .Values.ttlSecondsAfterFinished }}
{{- end }}
template:
  metadata:
    labels:
      {{- include "k8s-cleanup.labels" . | nindent 6 }}
      {{- with .Values.podLabels }}
      {{- toYaml . | nindent 6 }}
      {{- end }}
    {{- with .Values.podAnnotations }}
    annotations:
      {{- toYaml . | nindent 6 }}
    {{- end }}
  spec:
    {{- include "k8s-cleanup.podSpec" . | nindent 4 }}
{{- end -}}

{{- define "k8s-cleanup.podSpec" -}}
serviceAccountName: {{ include "k8s-cleanup.serviceAccountName" . }}
restartPolicy: Never
{{- with .Values.imagePullSecrets }}
imagePullSecrets:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.podSecurityContext }}
securityContext:
  {{- toYaml . | nindent 2 }}
{{- end }}
containers:
- name: k8s-cleanup
  image: "{{ .Values.image.repository }}:{{ default .Chart.AppVersion .Values.image.tag }}"
  imagePullPolicy: {{ .Values.image.pullPolicy }}
  {{- with .Values.securityContext }}
  securityContext:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  args:
  {{- include "k8s-cleanup.args" . | nindent 2 }}
  {{- if .Values.webhook.existingSecret }}
  env:
  - name: K8S_CLEANUP_WEBHOOK_URL
    valueFrom:
      secretKeyRef:
        name: {{ .Values.webhook.existingSecret }}
        key: {{ .Values.webhook.secretKey }}
  {{- end }}
  {{- with .Values.resources }}
  resources:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  volumeMounts:
  - name: tmp
    mountPath: /tmp
  {{- with .Values.extraVolumeMounts }}
  {{- toYaml . | nindent 2 }}
  {{- end }}
volumes:
- name: tmp
  emptyDir: {}
{{- with .Values.extraVolumes }}
{{- toYaml . | nindent 0 }}
{{- end }}
{{- with .Values.nodeSelector }}
nodeSelector:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.tolerations }}
tolerations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.affinity }}
affinity:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{- define "k8s-cleanup.args" -}}
{{- $a := .Values.args -}}
- run
- {{ printf "--dry-run=%t" $a.dryRun | quote }}
- {{ printf "--older-than=%s" $a.olderThan | quote }}
{{- with $a.completedOlderThan }}
- {{ printf "--completed-older-than=%s" . | quote }}
{{- end }}
{{- with $a.failedOlderThan }}
- {{ printf "--failed-older-than=%s" . | quote }}
{{- end }}
{{- with $a.evictedOlderThan }}
- {{ printf "--evicted-older-than=%s" . | quote }}
{{- end }}
- {{ printf "--kind=%s" (join "," $a.kinds) | quote }}
{{- if $a.allNamespaces }}
- "--all-namespaces"
{{- else if $a.namespace }}
- {{ printf "--namespace=%s" $a.namespace | quote }}
{{- end }}
{{- with $a.excludeNamespaces }}
- {{ printf "--exclude-ns=%s" (join "," .) | quote }}
{{- end }}
{{- with $a.labelSelector }}
- {{ printf "--label-selector=%s" . | quote }}
{{- end }}
{{- with $a.fieldSelector }}
- {{ printf "--field-selector=%s" . | quote }}
{{- end }}
- {{ printf "--completed=%t" $a.completed | quote }}
- {{ printf "--failed=%t" $a.failed | quote }}
- {{ printf "--evicted=%t" $a.evicted | quote }}
{{- with $a.protect }}
- {{ printf "--protect=%s" . | quote }}
{{- end }}
- "--concurrency={{ $a.concurrency }}"
- "--max-deletions={{ $a.maxDeletions }}"
- {{ printf "--output=%s" $a.output | quote }}
{{- with $a.auditFile }}
- {{ printf "--audit-file=%s" . | quote }}
{{- end }}
{{- if $a.exitNonZeroOnChanges }}
- "--exit-nonzero-on-changes"
{{- end }}
- {{ printf "--log-level=%s" $a.logLevel | quote }}
{{- if .Values.webhook.existingSecret }}
- {{ printf "--webhook-format=%s" .Values.webhook.format | quote }}
- {{ printf "--webhook-on=%s" .Values.webhook.on | quote }}
{{- end }}
{{- range $a.extra }}
- {{ . | quote }}
{{- end }}
{{- end -}}
