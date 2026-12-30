{{/* SPDX-License-Identifier: Elastic-2.0 */}}

{{- define "calbridge.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "calbridge.fullname" -}}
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

{{- define "calbridge.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/* The name of the resources of a component, at most 63 characters. Argument: dict "root" . "component" "api" */}}
{{- define "calbridge.componentName" -}}
{{- printf "%s-%s" (include "calbridge.fullname" .root | trunc (sub 62 (len .component) | int) | trimSuffix "-") .component }}
{{- end }}

{{/* Selector labels. Argument: dict "root" . "component" "api" */}}
{{- define "calbridge.selectorLabels" -}}
app.kubernetes.io/name: {{ include "calbridge.name" .root }}
app.kubernetes.io/instance: {{ .root.Release.Name | quote }}
app.kubernetes.io/component: {{ .component }}
{{- end }}

{{/* The labels the chart sets itself. Argument: dict "root" . "component" "api" */}}
{{- define "calbridge.chartLabels" -}}
helm.sh/chart: {{ include "calbridge.chart" .root }}
{{ include "calbridge.selectorLabels" . }}
app.kubernetes.io/version: {{ .root.Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
{{- end }}

{{/* Merges maps, a later one wins. Argument: a list of maps. Sprig's `merge` would replace an empty value. */}}
{{- define "calbridge.mergeMaps" -}}
{{- $merged := dict }}
{{- range . }}{{ range $key, $value := . }}{{ $_ := set $merged $key $value }}{{ end }}{{ end }}
{{- with $merged }}{{ toYaml . }}{{ end }}
{{- end }}

{{/*
All labels: `additionalLabels`, then the ones of the pod, then the ones of the chart, which win.
Argument: dict "root" . "component" "api", for a pod also "extra" with the pod labels.
*/}}
{{- define "calbridge.labels" -}}
{{- include "calbridge.mergeMaps" (list .root.Values.additionalLabels .extra (include "calbridge.chartLabels" . | fromYaml)) }}
{{- end }}

{{/*
All annotations: `additionalAnnotations`, then the ones of the pod or resource, which win. Empty without any.
Argument: dict "root" ., with "extra" for the annotations of the pod or resource.
*/}}
{{- define "calbridge.annotations" -}}
{{- include "calbridge.mergeMaps" (list .root.Values.additionalAnnotations .extra) }}
{{- end }}

{{/* The image reference. Argument: dict "root" . "values" the values of the component */}}
{{- define "calbridge.image" -}}
{{- if .values.imageDigest -}}
{{ .values.imageRepository }}@{{ .values.imageDigest }}
{{- else -}}
{{ .values.imageRepository }}:{{ default .root.Chart.AppVersion .values.imageTag }}
{{- end -}}
{{- end }}

{{/* The name of the ServiceAccount. Argument: dict "root" . "component" "api" "values" .Values.api */}}
{{- define "calbridge.serviceAccountName" -}}
{{- if .values.serviceAccountCreate -}}
{{- default (include "calbridge.componentName" .) .values.serviceAccountName }}
{{- else -}}
{{- default "default" .values.serviceAccountName }}
{{- end -}}
{{- end }}

{{/*
The security context of a pod. With `hardeningEnabled` the fixed hardened context, else the value `podSecurityContext`.
The result is empty when that value is empty. Argument: the values of the component.
*/}}
{{- define "calbridge.podSecurityContext" -}}
{{- if .hardeningEnabled -}}
fsGroup: 65532
runAsGroup: 65532
runAsNonRoot: true
runAsUser: 65532
seccompProfile:
  type: RuntimeDefault
{{- else if .podSecurityContext -}}
{{ toYaml .podSecurityContext }}
{{- end -}}
{{- end }}

{{/* The same for a container, from the value `securityContext`. */}}
{{- define "calbridge.securityContext" -}}
{{- if .hardeningEnabled -}}
allowPrivilegeEscalation: false
capabilities:
  drop:
  - ALL
readOnlyRootFilesystem: true
{{- else if .securityContext -}}
{{ toYaml .securityContext }}
{{- end -}}
{{- end }}

{{/* Where a pod runs. Argument: the values of the component. */}}
{{- define "calbridge.scheduling" -}}
{{- with .nodeSelector }}
nodeSelector:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .affinity }}
affinity:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .tolerations }}
tolerations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .topologySpreadConstraints }}
topologySpreadConstraints:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .priorityClassName }}
priorityClassName: {{ . | quote }}
{{- end }}
{{- end }}

{{- define "calbridge.apiUrl" -}}
{{- if .Values.apiUrl -}}
{{- .Values.apiUrl -}}
{{- else -}}
https://{{ required "set apiUrl or api.ingressHost" .Values.api.ingressHost }}
{{- end -}}
{{- end }}

{{- define "calbridge.appUrl" -}}
{{- if .Values.appUrl -}}
{{- .Values.appUrl -}}
{{- else -}}
https://{{ required "set appUrl or app.ingressHost" .Values.app.ingressHost }}
{{- end -}}
{{- end }}

{{/* Name resolution, the first egress rule of the API and the migration. */}}
{{- define "calbridge.egressDns" -}}
- ports:
    - port: 53
      protocol: UDP
    - port: 53
      protocol: TCP
{{- end }}

{{/* PostgreSQL, for the API and the migration. */}}
{{- define "calbridge.egressDatabase" -}}
- ports:
    - port: {{ .Values.networkPolicyDatabasePort }}
      protocol: TCP
  {{- with .Values.networkPolicyDatabaseTo }}
  to:
    {{- toYaml . | nindent 4 }}
  {{- end }}
{{- end }}

{{/* The public address of the landing page. Never the default of its image, which is the address of the project. */}}
{{- define "calbridge.landingUrl" -}}
{{- if .Values.landing.publicUrl -}}
{{- .Values.landing.publicUrl -}}
{{- else -}}
https://{{ required "set landing.publicUrl or landing.ingressHost" .Values.landing.ingressHost }}
{{- end -}}
{{- end }}

{{- define "calbridge.docsUrl" -}}
{{- if .Values.docs.publicUrl -}}
{{- .Values.docs.publicUrl -}}
{{- else -}}
https://{{ required "set docs.publicUrl or docs.ingressHost" .Values.docs.ingressHost }}
{{- end -}}
{{- end }}

{{/* "true" when the values are set without which the legal pages show no text, else empty. */}}
{{- define "calbridge.operatorComplete" -}}
{{- with .Values.operator -}}
{{- if and .name .street .postalCode .city .email }}true{{ end -}}
{{- end -}}
{{- end }}

{{/*
The addresses of the imprint and the privacy policy, as a YAML map with `imprint` and `privacy`: the own
addresses, else the pages of the landing page once the operator is complete, else empty.
*/}}
{{- define "calbridge.legalAddresses" -}}
{{- $pages := "" -}}
{{- if and .Values.landing.enabled (include "calbridge.operatorComplete" .) -}}
{{- $pages = include "calbridge.landingUrl" . | trimSuffix "/" -}}
{{- end -}}
{{- $imprint := .Values.imprintUrl -}}
{{- if and (not $imprint) $pages -}}{{- $imprint = printf "%s/imprint" $pages -}}{{- end -}}
{{- $privacy := .Values.privacyUrl -}}
{{- if and (not $privacy) $pages -}}{{- $privacy = printf "%s/privacy" $pages -}}{{- end -}}
{{- dict "imprint" $imprint "privacy" $privacy | toYaml -}}
{{- end }}

{{/* The links to the imprint and the privacy policy, for the three static sites. */}}
{{- define "calbridge.legalLinks" -}}
{{- $legal := include "calbridge.legalAddresses" . | fromYaml -}}
{{- with $legal.imprint }}
- name: STATIC_SERVER_VAR_IMPRINT_URL
  value: {{ . | quote }}
{{- end }}
{{- with $legal.privacy }}
- name: STATIC_SERVER_VAR_PRIVACY_URL
  value: {{ . | quote }}
{{- end }}
{{- end }}

{{/*
What the legal pages of the landing page show. The image takes any text of a privacy switch as on,
also `false`, so a switch that is off gives no variable. A number of days that is `0` gives no
variable either.
*/}}
{{- define "calbridge.legalVariables" -}}
{{- if .Values.privacySelfHosting }}
- name: STATIC_SERVER_VAR_PRIVACY_SELF_HOSTING
  value: "true"
{{- end }}
{{- if .Values.privacyHetznerHosting }}
- name: STATIC_SERVER_VAR_PRIVACY_HETZNER_HOSTING
  value: "true"
{{- end }}
{{- if .Values.privacyCloudflare }}
- name: STATIC_SERVER_VAR_PRIVACY_CLOUDFLARE
  value: "true"
{{- end }}
{{- if .Values.privacyHetznerMail }}
- name: STATIC_SERVER_VAR_PRIVACY_HETZNER_MAIL
  value: "true"
{{- end }}
{{- with .Values.privacyHetznerDatabaseBackupDays }}
- name: STATIC_SERVER_VAR_PRIVACY_HETZNER_DATABASE_BACKUP_DAYS
  value: {{ . | int | quote }}
{{- end }}
{{- range $key, $value := .Values.operator }}
{{- with $value }}
- name: STATIC_SERVER_VAR_OPERATOR_{{ $key | snakecase | upper }}
  value: {{ . | quote }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Fails the rendering where the server would refuse to start, with the names of the values.
*/}}
{{- define "calbridge.validate" -}}
{{- $api := mergeOverwrite (deepCopy .Values.api) (include "calbridge.oidc" . | fromYaml) -}}
{{- range $pair := list
  (list "googleClientId" "googleClientSecretName")
  (list "oidcIssuer" "oidcClientId")
  (list "oidcClientId" "oidcClientSecretName")
  (list "signinMicrosoftClientId" "signinMicrosoftClientSecretName")
  (list "googleCalendarClientId" "googleCalendarClientSecretName")
  (list "microsoftClientId" "microsoftClientSecretName")
  (list "encryptionKeysSecretName" "encryptionKeyId")
  (list "smtpUsername" "smtpPasswordSecretName") -}}
{{- $first := index $pair 0 -}}
{{- $second := index $pair 1 -}}
{{- if ne (empty (index $api $first)) (empty (index $api $second)) -}}
{{- fail (printf "set api.%s and api.%s together" $first $second) -}}
{{- end -}}
{{- end -}}
{{- $apple := list $api.appleServiceId $api.appleTeamId $api.appleKeyId $api.applePrivateKeySecretName -}}
{{- if and (compact $apple) (ne (len (compact $apple)) 4) -}}
{{- fail "set api.appleServiceId, api.appleTeamId, api.appleKeyId and api.applePrivateKeySecretName together" -}}
{{- end -}}
{{- if and (or $api.googleCalendarClientId $api.microsoftClientId) (not $api.encryptionKeysSecretName) -}}
{{- fail "a calendar connector needs api.encryptionKeysSecretName and api.encryptionKeyId" -}}
{{- end -}}
{{- if and $api.signinMicrosoftClientId (eq $api.signinMicrosoftClientId $api.microsoftClientId) -}}
{{- fail "api.signinMicrosoftClientId must differ from api.microsoftClientId: the sign-in and the calendar connector are separate app registrations" -}}
{{- end -}}
{{- $https := hasPrefix "https://" (include "calbridge.apiUrl" .) -}}
{{- if and $api.googlePush (not (and $api.googleCalendarClientId $https)) -}}
{{- fail "api.googlePush needs api.googleCalendarClientId and an https apiUrl" -}}
{{- end -}}
{{- if and $api.microsoftPush (not (and $api.microsoftClientId $https)) -}}
{{- fail "api.microsoftPush needs api.microsoftClientId and an https apiUrl" -}}
{{- end -}}
{{- if not $api.smtpHost -}}
{{- if or $api.smtpFrom $api.smtpUsername $api.smtpPasswordSecretName (and $api.smtpPort (ne (int $api.smtpPort) 587)) -}}
{{- fail "set api.smtpHost, another SMTP value is set" -}}
{{- end -}}
{{- else if not $api.smtpFrom -}}
{{- fail "set api.smtpFrom, api.smtpHost is set" -}}
{{- end -}}
{{- end }}

{{/* Resolve deprecated OpenID Connect values until 1.0.0. */}}
{{- define "calbridge.oidc" -}}
{{- $api := .Values.api -}}
{{- $warnings := list -}}
{{- $resolved := dict "oidcIcon" $api.oidcIcon -}}
{{- range $old, $key := dict "signinOidcIssuer" "oidcIssuer" "signinOidcClientId" "oidcClientId" "signinOidcClientSecretName" "oidcClientSecretName" "signinOidcClientSecretKey" "oidcClientSecretKey" "signinOidcButtonName" "oidcName" -}}
  {{- $legacy := index $api $old -}}
  {{- if $legacy -}}
    {{- $warnings = append $warnings (printf "api.%s is deprecated. Use api.%s before 1.0.0." $old $key) -}}
  {{- end -}}
  {{- $_ := set $resolved $key (default $legacy (index $api $key)) -}}
{{- end -}}
{{- if not $api.oidcClientSecretName -}}
  {{- $_ := set $resolved "oidcClientSecretKey" (default $api.oidcClientSecretKey $api.signinOidcClientSecretKey) -}}
{{- end -}}
{{- $_ := set $resolved "warnings" $warnings -}}
{{- toYaml $resolved -}}
{{- end -}}
