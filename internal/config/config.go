package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"

	"github.com/walnut-cms/walnutcms/internal/logging"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
	"github.com/walnut-cms/walnutcms/internal/security/clientip"
)

type Config struct {
	Port             string
	BindAddress      string
	Env              string
	ProcessRole      string
	WorkerHealthPort string
	// MetricsAddress enables a separate internal metrics listener when nonempty.
	MetricsAddress            string
	InstanceID                string
	DatabaseURL               string
	DBMaxOpenConns            int
	DBMaxIdleConns            int
	DBConnMaxLifetime         time.Duration
	DBConnMaxIdleTime         time.Duration
	LocalResponseCacheEnabled bool
	JWTSecret                 string
	AppEncryptionKey          string

	AppURL string
	// PluginDir is where managed sidecar plugin packages are extracted.
	PluginDir string
	// AuditSpoolDir overrides the durable retry store under PluginDir/.audit.
	AuditSpoolDir string
	// PluginRunnerMode decides where sidecar plugins run: "external" plugin
	// runners connect over the runner API, "embedded" runs a runner inside
	// this process (single-process installs and development), and
	// "disabled" turns sidecar execution off.
	PluginRunnerMode string
	// PluginRunnerSecret authenticates external plugin runners. The runner
	// API stays closed while it is empty; an embedded runner talks to the
	// CMS in process and does not use it.
	PluginRunnerSecret string
	// PluginRunnerDir holds the embedded runner's package cache and run
	// directories.
	PluginRunnerDir string
	// PluginRunnerMemoryMB and PluginRunnerMaxRuns bound the embedded
	// runner's concurrent runs.
	PluginRunnerMemoryMB int
	PluginRunnerMaxRuns  int
	// PluginRunnerDiskMB is the scratch space the embedded runner's
	// concurrent runs may fill together.
	PluginRunnerDiskMB int
	// PluginRunnerConfigError explains why sidecar execution was turned off.
	// Invalid runner settings never stop the core: they disable sidecars and
	// the Plugins page shows this message instead.
	PluginRunnerConfigError string
	// PluginImportMaxSizeMB limits staged sidecar import source files. This is
	// intentionally separate from the much smaller per-asset upload limit.
	PluginImportMaxSizeMB int64
	// LocalStorageDir holds the assets of sites that use the local storage
	// provider. Empty disables that provider. API and worker processes must
	// see the same directory.
	LocalStorageDir string

	// TrustedProxyCIDRs and TrustedProxyHops control how X-Forwarded-For /
	// X-Real-IP are interpreted for client IP resolution. They are mutually
	// exclusive; both empty/zero means ignore forwarding headers.
	TrustedProxyCIDRs []*net.IPNet
	TrustedProxyHops  int

	// GraphQLRateLimitPerMinute caps uncached public GraphQL queries per
	// client IP without a site API key (GRAPHQL_RATE_LIMIT_PER_MINUTE).
	GraphQLRateLimitPerMinute int

	WebhookWorkers            int
	WebhookPollIntervalMS     int
	WebhookRequestTimeoutSecs int
	WebhookDispatchBatchSize  int
	WebhookDeliveryBatchSize  int

	// LogLevel and LogFormat configure the structured server log (LOG_LEVEL,
	// LOG_FORMAT). The format defaults to JSON in production, text otherwise.
	LogLevel  slog.Level
	LogFormat logging.Format
}

func Load() (*Config, error) {
	godotenv.Load()

	jwtSecret := strings.TrimSpace(getEnv("JWT_SECRET", ""))
	if jwtSecret == "" {
		return nil, fmt.Errorf("JWT_SECRET environment variable is required")
	}

	databaseURL := getEnv("DATABASE_URL", "")
	if databaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL environment variable is required")
	}

	env, err := normalizeEnvironment(getEnv("ENV", ""))
	if err != nil {
		return nil, err
	}
	appEncryptionKey := strings.TrimSpace(getEnv("APP_ENCRYPTION_KEY", ""))
	if env == "production" {
		if len(jwtSecret) < 32 {
			return nil, fmt.Errorf("JWT_SECRET must be at least 32 characters in production")
		}
		if appEncryptionKey == "" {
			return nil, fmt.Errorf("APP_ENCRYPTION_KEY environment variable is required in production")
		}
		if len(appEncryptionKey) < 32 {
			return nil, fmt.Errorf("APP_ENCRYPTION_KEY must be at least 32 characters in production")
		}
		if appEncryptionKey == jwtSecret {
			return nil, fmt.Errorf("APP_ENCRYPTION_KEY must be different from JWT_SECRET in production")
		}
	}
	if appEncryptionKey == "" {
		appEncryptionKey = jwtSecret
	}
	dbMaxOpen, dbMaxOpenErr := getEnvIntStrict("DB_MAX_OPEN_CONNS", defaultDBMaxOpenConns(runtime.GOMAXPROCS(0)))
	dbMaxIdle, dbMaxIdleErr := getEnvIntStrict("DB_MAX_IDLE_CONNS", min(5, dbMaxOpen))
	dbMaxLifetimeMinutes, dbMaxLifetimeErr := getEnvIntStrict("DB_CONN_MAX_LIFETIME_MINUTES", 30)
	dbMaxIdleMinutes, dbMaxIdleTimeErr := getEnvIntStrict("DB_CONN_MAX_IDLE_TIME_MINUTES", 5)
	processRole := strings.ToLower(strings.TrimSpace(getEnv("PROCESS_ROLE", "all")))
	localResponseCacheEnabled, localResponseCacheErr := getEnvBoolStrict(
		"LOCAL_RESPONSE_CACHE_ENABLED",
		processRole == "all",
	)
	graphQLRateLimit, graphQLRateLimitErr := getEnvIntStrict("GRAPHQL_RATE_LIMIT_PER_MINUTE", 120)
	// Runner settings are checked by applyPluginRunnerConfig, which turns
	// sidecars off rather than failing startup.
	pluginRunnerMemoryMB, pluginRunnerMemoryErr := getEnvIntStrict("PLUGIN_RUNNER_MEMORY_MB", 256)
	pluginRunnerMaxRuns, pluginRunnerMaxRunsErr := getEnvIntStrict("PLUGIN_RUNNER_MAX_RUNS", 2)
	pluginRunnerDiskMB, pluginRunnerDiskErr := getEnvIntStrict("PLUGIN_RUNNER_DISK_MB", runnerproto.DefaultRunnerDiskMB)
	if err := firstError(dbMaxOpenErr, dbMaxIdleErr, dbMaxLifetimeErr, dbMaxIdleTimeErr, localResponseCacheErr, graphQLRateLimitErr); err != nil {
		return nil, err
	}
	defaultRunnerMode := PluginRunnerExternal
	if processRole == "all" {
		defaultRunnerMode = PluginRunnerEmbedded
	}
	pluginRunnerMode := strings.ToLower(strings.TrimSpace(getEnv("PLUGIN_RUNNER_MODE", "")))
	if pluginRunnerMode == "" {
		pluginRunnerMode = defaultRunnerMode
	}
	pluginRunnerDir := strings.TrimSpace(getEnv("PLUGIN_RUNNER_DIR", ""))
	if pluginRunnerDir == "" {
		pluginRunnerDir = "plugin-runner"
	}
	if graphQLRateLimit < 1 || graphQLRateLimit > 100000 {
		return nil, fmt.Errorf("GRAPHQL_RATE_LIMIT_PER_MINUTE must be between 1 and 100000")
	}
	if dbMaxOpen < 1 {
		return nil, fmt.Errorf("DB_MAX_OPEN_CONNS must be at least 1")
	}
	if dbMaxIdle < 0 {
		return nil, fmt.Errorf("DB_MAX_IDLE_CONNS cannot be negative")
	}
	if dbMaxLifetimeMinutes < 1 || dbMaxIdleMinutes < 1 {
		return nil, fmt.Errorf("database connection lifetime and idle time must be at least 1 minute")
	}
	webhookWorkers, webhookWorkersErr := getEnvIntStrict("WEBHOOK_WORKERS", 4)
	webhookPollInterval, webhookPollErr := getEnvIntStrict("WEBHOOK_POLL_INTERVAL_MS", 500)
	webhookTimeout, webhookTimeoutErr := getEnvIntStrict("WEBHOOK_REQUEST_TIMEOUT_SECONDS", 10)
	webhookDispatchBatch, webhookDispatchErr := getEnvIntStrict("WEBHOOK_DISPATCH_BATCH_SIZE", 100)
	webhookDeliveryBatch, webhookDeliveryErr := getEnvIntStrict("WEBHOOK_DELIVERY_BATCH_SIZE", 25)
	webhookParseErr := firstError(
		webhookWorkersErr, webhookPollErr, webhookTimeoutErr, webhookDispatchErr, webhookDeliveryErr,
	)
	if webhookParseErr != nil && env == "production" {
		return nil, webhookParseErr
	}
	if webhookParseErr != nil {
		webhookWorkers, webhookPollInterval, webhookTimeout = 4, 500, 10
		webhookDispatchBatch, webhookDeliveryBatch = 100, 25
	}

	trustedProxyHops, trustedProxyHopsErr := trustedProxyHopsFromEnv()
	if trustedProxyHopsErr != nil {
		return nil, trustedProxyHopsErr
	}
	proxyTrust, err := clientip.ParseTrustConfig(getEnv("TRUSTED_PROXY_CIDRS", ""), trustedProxyHops)
	if err != nil {
		return nil, err
	}

	appURL, err := validateAppURL(getEnv("APP_URL", "http://localhost:5173"), env)
	if err != nil {
		return nil, err
	}
	logLevel, err := logging.ParseLevel(getEnv("LOG_LEVEL", ""))
	if err != nil {
		return nil, err
	}
	logFormat, err := logging.ParseFormat(getEnv("LOG_FORMAT", ""), env)
	if err != nil {
		return nil, err
	}

	cfg := &Config{
		Port:                      getEnv("PORT", "8080"),
		BindAddress:               getEnv("BIND_ADDRESS", "127.0.0.1"),
		Env:                       env,
		ProcessRole:               processRole,
		WorkerHealthPort:          getEnv("WORKER_HEALTH_PORT", "8081"),
		MetricsAddress:            strings.TrimSpace(getEnv("METRICS_ADDRESS", "")),
		InstanceID:                getEnv("INSTANCE_ID", defaultInstanceID()),
		DatabaseURL:               databaseURL,
		DBMaxOpenConns:            dbMaxOpen,
		DBMaxIdleConns:            dbMaxIdle,
		DBConnMaxLifetime:         time.Duration(dbMaxLifetimeMinutes) * time.Minute,
		DBConnMaxIdleTime:         time.Duration(dbMaxIdleMinutes) * time.Minute,
		LocalResponseCacheEnabled: localResponseCacheEnabled,
		JWTSecret:                 jwtSecret,
		AppEncryptionKey:          appEncryptionKey,

		AppURL:                appURL,
		PluginDir:             getEnv("PLUGIN_DIR", "plugins"),
		AuditSpoolDir:         strings.TrimSpace(getEnv("AUDIT_SPOOL_DIR", "")),
		PluginRunnerMode:      pluginRunnerMode,
		PluginRunnerSecret:    strings.TrimSpace(getEnv("PLUGIN_RUNNER_SECRET", "")),
		PluginRunnerDir:       pluginRunnerDir,
		PluginRunnerMemoryMB:  pluginRunnerMemoryMB,
		PluginRunnerMaxRuns:   pluginRunnerMaxRuns,
		PluginRunnerDiskMB:    pluginRunnerDiskMB,
		PluginImportMaxSizeMB: getEnvInt64("PLUGIN_IMPORT_MAX_SIZE_MB", 10240),
		LocalStorageDir:       localStorageDir(env),

		TrustedProxyCIDRs: proxyTrust.TrustedProxyCIDRs,
		TrustedProxyHops:  proxyTrust.TrustedProxyHops,

		GraphQLRateLimitPerMinute: graphQLRateLimit,

		WebhookWorkers:            webhookWorkers,
		WebhookPollIntervalMS:     webhookPollInterval,
		WebhookRequestTimeoutSecs: webhookTimeout,
		WebhookDispatchBatchSize:  webhookDispatchBatch,
		WebhookDeliveryBatchSize:  webhookDeliveryBatch,

		LogLevel:  logLevel,
		LogFormat: logFormat,
	}
	if cfg.ProcessRole != "all" && cfg.ProcessRole != "api" && cfg.ProcessRole != "worker" {
		return nil, fmt.Errorf("PROCESS_ROLE must be one of: all, api, worker")
	}
	applyPluginRunnerConfig(cfg, firstError(pluginRunnerMemoryErr, pluginRunnerMaxRunsErr, pluginRunnerDiskErr))
	if cfg.DBMaxIdleConns > cfg.DBMaxOpenConns {
		return nil, fmt.Errorf("DB_MAX_IDLE_CONNS cannot exceed DB_MAX_OPEN_CONNS")
	}
	if err := validateWebhookConfig(cfg); err != nil {
		if cfg.IsProduction() {
			return nil, err
		}
		cfg.WebhookWorkers = 4
		cfg.WebhookPollIntervalMS = 500
		cfg.WebhookRequestTimeoutSecs = 10
		cfg.WebhookDispatchBatchSize = 100
		cfg.WebhookDeliveryBatchSize = 25
	}
	return cfg, nil
}

// defaultDBMaxOpenConns follows the processor cores. More connections than the
// server can work on only make every query slower.
func defaultDBMaxOpenConns(cores int) int {
	return min(25, max(8, 4*cores))
}

// localStorageDir reads LOCAL_STORAGE_DIR. Development falls back to ./media
// so local storage works without setup. Production has no fallback: the
// directory must be a deliberate, persistent path, because a default inside a
// container's writable layer would lose every upload when it is replaced.
func localStorageDir(env string) string {
	if value, configured := os.LookupEnv("LOCAL_STORAGE_DIR"); configured {
		return strings.TrimSpace(value)
	}
	if env == "development" {
		return "media"
	}
	return ""
}

func trustedProxyHopsFromEnv() (int, error) {
	trustedProxyHops, err := getEnvIntStrict("TRUSTED_PROXY_HOPS", 0)
	if err != nil {
		return 0, err
	}
	_, hopsConfigured := os.LookupEnv("TRUSTED_PROXY_HOPS")
	if hopsConfigured || strings.TrimSpace(getEnv("TRUSTED_PROXY_CIDRS", "")) != "" {
		return trustedProxyHops, nil
	}

	// Before TRUSTED_PROXY_HOPS/CIDRS were introduced, installer-managed and
	// Helm deployments used TRUST_PROXY_HEADERS. Preserve their one-proxy trust
	// behavior on upgrade instead of silently collapsing all clients into the
	// ingress address. Explicit new settings always take precedence.
	legacyTrust, legacyConfigured := os.LookupEnv("TRUST_PROXY_HEADERS")
	if !legacyConfigured {
		return trustedProxyHops, nil
	}
	switch strings.ToLower(strings.TrimSpace(legacyTrust)) {
	case "true":
		return 1, nil
	case "false", "":
		return 0, nil
	default:
		return 0, fmt.Errorf("TRUST_PROXY_HEADERS must be true or false")
	}
}

func (c *Config) ClientIPTrust() clientip.TrustConfig {
	if c == nil {
		return clientip.TrustConfig{}
	}
	return clientip.TrustConfig{
		TrustedProxyCIDRs: c.TrustedProxyCIDRs,
		TrustedProxyHops:  c.TrustedProxyHops,
	}
}

func validateAppURL(raw, env string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("APP_URL environment variable is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("APP_URL is invalid: %w", err)
	}
	if !parsed.IsAbs() {
		return "", fmt.Errorf("APP_URL must be an absolute URL")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("APP_URL must use http or https")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("APP_URL must not include userinfo")
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("APP_URL must include a host")
	}
	host := strings.ToLower(parsed.Hostname())
	isLoopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if (env == "production" || env == "prod") && scheme != "https" && !isLoopback {
		return "", fmt.Errorf("APP_URL must use https in production unless the host is localhost")
	}
	return strings.TrimRight(trimmed, "/"), nil
}

func validateWebhookConfig(cfg *Config) error {
	if cfg.WebhookWorkers < 1 || cfg.WebhookWorkers > 64 {
		return fmt.Errorf("WEBHOOK_WORKERS must be between 1 and 64")
	}
	if cfg.WebhookPollIntervalMS < 100 || cfg.WebhookPollIntervalMS > 60000 {
		return fmt.Errorf("WEBHOOK_POLL_INTERVAL_MS must be between 100 and 60000")
	}
	if cfg.WebhookRequestTimeoutSecs < 1 || cfg.WebhookRequestTimeoutSecs > 60 {
		return fmt.Errorf("WEBHOOK_REQUEST_TIMEOUT_SECONDS must be between 1 and 60")
	}
	if cfg.WebhookDispatchBatchSize < 1 || cfg.WebhookDispatchBatchSize > 500 {
		return fmt.Errorf("WEBHOOK_DISPATCH_BATCH_SIZE must be between 1 and 500")
	}
	if cfg.WebhookDeliveryBatchSize < 1 || cfg.WebhookDeliveryBatchSize > 100 {
		return fmt.Errorf("WEBHOOK_DELIVERY_BATCH_SIZE must be between 1 and 100")
	}
	return nil
}

func getEnvIntStrict(key string, fallback int) (int, error) {
	value := strings.TrimSpace(getEnv(key, ""))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return parsed, nil
}

func getEnvBoolStrict(key string, fallback bool) (bool, error) {
	value := strings.ToLower(strings.TrimSpace(getEnv(key, "")))
	if value == "" {
		return fallback, nil
	}
	switch value {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be true or false", key)
	}
}

func firstError(errors ...error) error {
	for _, err := range errors {
		if err != nil {
			return err
		}
	}
	return nil
}

func getEnvInt64(key string, fallback int64) int64 {
	value := getEnv(key, "")
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

func getEnv(key, fallback string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return fallback
}

func defaultInstanceID() string {
	hostname, err := os.Hostname()
	if err != nil || strings.TrimSpace(hostname) == "" {
		return "walnutcms"
	}
	return hostname
}

const (
	PluginRunnerExternal = "external"
	PluginRunnerEmbedded = "embedded"
	PluginRunnerDisabled = "disabled"
)

// applyPluginRunnerConfig validates the sidecar runner settings. Sidecars
// are optional, so a bad setting never stops the core: it turns sidecar
// execution off, closes the runner API, and records why for the Plugins page.
func applyPluginRunnerConfig(cfg *Config, parseErr error) {
	if err := pluginRunnerConfigProblem(cfg, parseErr); err != nil {
		cfg.PluginRunnerMode = PluginRunnerDisabled
		cfg.PluginRunnerSecret = ""
		cfg.PluginRunnerConfigError = err.Error()
	}
}

func pluginRunnerConfigProblem(cfg *Config, parseErr error) error {
	if parseErr != nil {
		return parseErr
	}
	switch cfg.PluginRunnerMode {
	case PluginRunnerExternal, PluginRunnerDisabled:
	case PluginRunnerEmbedded:
		if cfg.ProcessRole != "all" {
			return fmt.Errorf("PLUGIN_RUNNER_MODE=embedded requires PROCESS_ROLE=all; use an external plugin-runner with separate api and worker processes")
		}
	default:
		return fmt.Errorf("PLUGIN_RUNNER_MODE must be one of: external, embedded, disabled")
	}
	if cfg.PluginRunnerSecret != "" {
		if len(cfg.PluginRunnerSecret) < runnerproto.MinSecretLength {
			return fmt.Errorf("PLUGIN_RUNNER_SECRET must be at least %d characters", runnerproto.MinSecretLength)
		}
		if cfg.PluginRunnerSecret == cfg.JWTSecret || cfg.PluginRunnerSecret == cfg.AppEncryptionKey {
			return fmt.Errorf("PLUGIN_RUNNER_SECRET must differ from JWT_SECRET and APP_ENCRYPTION_KEY")
		}
	}
	if !runnerproto.RunnerMemoryInRange(cfg.PluginRunnerMemoryMB) {
		return fmt.Errorf("PLUGIN_RUNNER_MEMORY_MB must be between %d and %d", runnerproto.MinMemoryMB, runnerproto.MaxRunnerMemoryMB)
	}
	if !runnerproto.RunnerRunsInRange(cfg.PluginRunnerMaxRuns) {
		return fmt.Errorf("PLUGIN_RUNNER_MAX_RUNS must be between 1 and %d", runnerproto.MaxRunnerRuns)
	}
	if !runnerproto.RunnerDiskInRange(cfg.PluginRunnerDiskMB) {
		return fmt.Errorf("PLUGIN_RUNNER_DISK_MB must be between %d and %d", runnerproto.MinRunnerDiskMB, runnerproto.MaxRunnerDiskMB)
	}
	return nil
}

func (c *Config) RunsAPI() bool {
	return c.ProcessRole == "all" || c.ProcessRole == "api"
}

func (c *Config) RunsWorkers() bool {
	return c.ProcessRole == "all" || c.ProcessRole == "worker"
}

func (c *Config) IsDevelopment() bool {
	value := strings.ToLower(strings.TrimSpace(c.Env))
	return value == "development" || value == "dev"
}

func (c *Config) IsProduction() bool {
	value := strings.ToLower(strings.TrimSpace(c.Env))
	return value == "production" || value == "prod"
}

func normalizeEnvironment(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "development", "dev":
		return "development", nil
	case "production", "prod":
		return "production", nil
	case "":
		return "", fmt.Errorf("ENV environment variable is required (development or production)")
	default:
		return "", fmt.Errorf("ENV must be one of: development, dev, production, prod")
	}
}
