{{- define "walnutcms.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{- define "walnutcms.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name (include "walnutcms.name" .) | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}

{{- define "walnutcms.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
app.kubernetes.io/name: {{ include "walnutcms.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{- define "walnutcms.selectorLabels" -}}
app.kubernetes.io/name: {{ include "walnutcms.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "walnutcms.serviceAccountName" -}}
{{- if .Values.serviceAccount.create }}
{{- default (include "walnutcms.fullname" .) .Values.serviceAccount.name }}
{{- else }}
{{- default "default" .Values.serviceAccount.name }}
{{- end }}
{{- end }}

{{- define "walnutcms.secretName" -}}
{{- default (include "walnutcms.fullname" .) .Values.secrets.existingSecret }}
{{- end }}

{{- define "walnutcms.image" -}}
{{- if .Values.image.digest -}}
{{- if not (regexMatch "^sha256:[a-f0-9]{64}$" .Values.image.digest) -}}{{ fail "image.digest must be an immutable sha256 digest" }}{{- end -}}
{{- printf "%s@%s" .Values.image.repository .Values.image.digest }}
{{- else -}}
{{- printf "%s:%s" .Values.image.repository (default .Chart.AppVersion .Values.image.tag) }}
{{- end -}}
{{- end }}

{{- define "walnutcms.databaseURL" -}}
{{- if .Values.postgresql.enabled -}}
{{- printf "postgres://%s:%s@%s-postgresql:5432/%s?sslmode=disable" (.Values.postgresql.auth.username | urlquery | replace "+" "%20") ((required "postgresql.auth.password is required when bundled PostgreSQL is enabled" .Values.postgresql.auth.password) | urlquery | replace "+" "%20") .Release.Name (.Values.postgresql.auth.database | urlquery | replace "+" "%20") -}}
{{- else -}}
{{- required "externalDatabase.databaseURL or secrets.existingSecret is required" .Values.externalDatabase.databaseURL -}}
{{- end -}}
{{- end }}

{{- define "walnutcms.validateChartManagedSecretChanges" -}}
{{- if .Release.IsUpgrade -}}
{{- /* lookup is empty during helm template; Namespace proves a live cluster. */ -}}
{{- $namespace := lookup "v1" "Namespace" "" .Release.Namespace -}}
{{- if $namespace -}}
{{- $chartManagedSecretName := include "walnutcms.fullname" . -}}
{{- $requestedSecretName := include "walnutcms.secretName" . -}}
{{- $requestedSecret := lookup "v1" "Secret" .Release.Namespace $requestedSecretName -}}
{{- if not $requestedSecret -}}
{{- fail (printf "Secret %q was not found; cannot verify upgrade safety for DATABASE_URL, JWT_SECRET, and APP_ENCRYPTION_KEY" $requestedSecretName) -}}
{{- end -}}
{{- $requestedData := default (dict) $requestedSecret.data -}}
{{- $requiredKeys := list "DATABASE_URL" "JWT_SECRET" "APP_ENCRYPTION_KEY" -}}
{{- range $requiredKeys -}}
{{- if not (get $requestedData .) -}}
{{- fail (printf "Secret %q does not contain %s" $requestedSecretName .) -}}
{{- end -}}
{{- end -}}
{{- if not .Values.secrets.existingSecret -}}
{{- $installedURL := index $requestedData "DATABASE_URL" | b64dec -}}
{{- $requestedURL := include "walnutcms.databaseURL" . -}}
{{- if ne $installedURL $requestedURL -}}
{{- fail "changing the chart-managed database target during upgrade is unsafe; migrate the target separately and use secrets.existingSecret" -}}
{{- end -}}
{{- $installedJWT := index $requestedData "JWT_SECRET" | b64dec -}}
{{- $requestedJWT := required "secrets.jwtSecret or secrets.existingSecret is required" .Values.secrets.jwtSecret -}}
{{- if ne $installedJWT $requestedJWT -}}
{{- fail "changing the chart-managed JWT secret during upgrade is unsafe; preserve secrets.jwtSecret until sessions have been rotated explicitly" -}}
{{- end -}}
{{- $installedEncryptionKey := index $requestedData "APP_ENCRYPTION_KEY" | b64dec -}}
{{- $requestedEncryptionKey := required "secrets.appEncryptionKey or secrets.existingSecret is required" .Values.secrets.appEncryptionKey -}}
{{- if ne $installedEncryptionKey $requestedEncryptionKey -}}
{{- fail "changing the chart-managed application encryption key during upgrade is unsafe; preserve secrets.appEncryptionKey until encrypted data has been rotated explicitly" -}}
{{- end -}}
{{- else if ne $requestedSecretName $chartManagedSecretName -}}
{{- $previousSecret := lookup "v1" "Secret" .Release.Namespace $chartManagedSecretName -}}
{{- if $previousSecret -}}
{{- $previousData := default (dict) $previousSecret.data -}}
{{- range $requiredKeys -}}
{{- $previousValue := get $previousData . -}}
{{- $requestedValue := get $requestedData . -}}
{{- if or (not $previousValue) (ne $previousValue $requestedValue) -}}
{{- fail (printf "switching to secrets.existingSecret during upgrade is unsafe while %s differs from the chart-managed Secret; migrate credentials deliberately before changing secret sources" .) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end }}

{{- define "walnutcms.validateSharedPluginPersistence" -}}
{{- if not .Values.persistence.enabled -}}
{{- fail "persistence.enabled=true is required because API and worker pods share managed plugin packages" -}}
{{- end -}}
{{- end }}

{{- define "walnutcms.validateExtraEnv" -}}
{{- $protected := dict
  "ENV" true
  "DATABASE_URL" true
  "JWT_SECRET" true
  "APP_ENCRYPTION_KEY" true
  "APP_URL" true
  "BIND_ADDRESS" true
  "PORT" true
  "TRUSTED_PROXY_CIDRS" true
  "TRUSTED_PROXY_HOPS" true
  "PLUGIN_DIR" true
  "PLUGIN_RUNNER_SECRET" true
  "PLUGIN_RUNNER_MODE" true
  "DB_MAX_OPEN_CONNS" true
  "DB_MAX_IDLE_CONNS" true
  "WEBHOOK_WORKERS" true
  "PROCESS_ROLE" true
  "INSTANCE_ID" true
  "LOCAL_RESPONSE_CACHE_ENABLED" true
  "WORKER_HEALTH_PORT" true
  "WALNUTCMS_INSTALLATION_MODE" true
-}}
{{- range $index, $entry := .Values.extraEnv }}
{{- if not (kindIs "map" $entry) -}}
{{- fail (printf "extraEnv[%d] must be an object with a name field" $index) -}}
{{- end -}}
{{- if not (hasKey $entry "name") -}}
{{- fail (printf "extraEnv[%d] is missing a name" $index) -}}
{{- end -}}
{{- $name := index $entry "name" | toString -}}
{{- if eq $name "" -}}
{{- fail (printf "extraEnv[%d] is missing a name" $index) -}}
{{- end -}}
{{- if hasKey $protected $name -}}
{{- fail (printf "extraEnv must not set chart-managed variable %q; configure it through chart values or secrets instead" $name) -}}
{{- end -}}
{{- end -}}
{{- end }}

{{- define "walnutcms.commonEnv" -}}
{{- include "walnutcms.validateExtraEnv" . }}
{{- $trustedProxyHops := .Values.config.trustedProxyHops | default 0 -}}
{{- $trustedProxyCIDRs := .Values.config.trustedProxyCIDRs | default "" -}}
{{- if and (eq (int $trustedProxyHops) 0) (eq (toString $trustedProxyCIDRs) "") (hasKey .Values.config "trustProxyHeaders") (eq (lower (toString .Values.config.trustProxyHeaders)) "true") -}}
{{- $trustedProxyHops = 1 -}}
{{- end -}}
- name: ENV
  value: production
- name: WALNUTCMS_INSTALLATION_MODE
  value: kubernetes
- name: DATABASE_URL
  valueFrom:
    secretKeyRef:
      name: {{ default (include "walnutcms.secretName" .) .Values.releaseController.databaseSecret }}
      key: DATABASE_URL
- name: JWT_SECRET
  valueFrom:
    secretKeyRef:
      name: {{ include "walnutcms.secretName" . }}
      key: JWT_SECRET
- name: APP_ENCRYPTION_KEY
  valueFrom:
    secretKeyRef:
      name: {{ include "walnutcms.secretName" . }}
      key: APP_ENCRYPTION_KEY
- name: APP_URL
  value: {{ required "config.appURL is required" .Values.config.appURL | quote }}
- name: BIND_ADDRESS
  value: "0.0.0.0"
- name: TRUSTED_PROXY_HOPS
  value: {{ $trustedProxyHops | quote }}
- name: TRUSTED_PROXY_CIDRS
  value: {{ $trustedProxyCIDRs | quote }}
- name: PLUGIN_DIR
  value: /var/lib/walnutcms/plugins
- name: DB_MAX_OPEN_CONNS
  value: {{ .Values.config.dbMaxOpenConns | quote }}
- name: DB_MAX_IDLE_CONNS
  value: {{ .Values.config.dbMaxIdleConns | quote }}
- name: WEBHOOK_WORKERS
  value: {{ .Values.config.webhookWorkers | quote }}
{{- if .Values.releaseController.url }}
- name: WALNUTCMS_CONTROLLER_URL
  value: {{ .Values.releaseController.url | quote }}
- name: WALNUTCMS_CONTROLLER_CA_FILE
  value: /etc/walnutcms/controller/ca.crt
- name: WALNUTCMS_CONTROLLER_CERT_FILE
  value: /etc/walnutcms/controller/tls.crt
- name: WALNUTCMS_CONTROLLER_KEY_FILE
  value: /etc/walnutcms/controller/tls.key
{{- end }}
{{- if .Values.releaseController.signingKeyConfigMap }}
- name: WALNUTCMS_UPDATE_PUBLIC_KEY_FILE
  value: /etc/walnutcms/signing/update-public-key.pem
{{- end }}
{{- with .Values.extraEnv }}
{{ toYaml . }}
{{- end }}
{{- end }}

{{- define "walnutcms.waitForMigration" -}}
- name: wait-for-migration
  image: {{ include "walnutcms.image" . }}
  imagePullPolicy: {{ .Values.image.pullPolicy }}
  command: ["/bin/sh", "-ec"]
  args: ["until walnutcms schema check >/dev/null 2>&1; do sleep 2; done"]
  env:
{{ include "walnutcms.commonEnv" . | indent 4 }}
  {{- if .Values.releaseController.signingKeyConfigMap }}
  volumeMounts:
    - {name: signing-key, mountPath: /etc/walnutcms/signing, readOnly: true}
  {{- end }}
  securityContext:
    allowPrivilegeEscalation: false
    readOnlyRootFilesystem: true
    capabilities:
      drop: ["ALL"]
{{- end }}
