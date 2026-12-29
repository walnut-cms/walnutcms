package config

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

func setRequiredConfig(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost/test")
	t.Setenv("JWT_SECRET", strings.Repeat("j", 32))
	t.Setenv("APP_ENCRYPTION_KEY", strings.Repeat("e", 32))
	t.Setenv("APP_URL", "http://localhost:5173")
	t.Setenv("TRUSTED_PROXY_CIDRS", "")
	t.Setenv("TRUSTED_PROXY_HOPS", "0")
	t.Setenv("TRUST_PROXY_HEADERS", "")
}

func TestLoadRejectsMissingOrUnknownEnvironment(t *testing.T) {
	setRequiredConfig(t)

	t.Setenv("ENV", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "ENV environment variable is required") {
		t.Fatalf("expected missing ENV error, got %v", err)
	}

	t.Setenv("ENV", "staging")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "ENV must be one of") {
		t.Fatalf("expected unknown ENV error, got %v", err)
	}
}

func TestLocalStorageDirDefaultsOnlyInDevelopment(t *testing.T) {
	setRequiredConfig(t)
	unsetEnv := func(t *testing.T, key string) {
		t.Helper()
		// t.Setenv registers the restore; Unsetenv then removes the variable.
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name       string
		env        string
		configured *string
		want       string
	}{
		{name: "development default", env: "development", want: "media"},
		{name: "production has no default", env: "production", want: ""},
		{name: "explicit directory", env: "production", configured: new(" /var/lib/walnutcms/media "), want: "/var/lib/walnutcms/media"},
		{name: "explicit empty disables in development", env: "development", configured: new(""), want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("ENV", test.env)
			if test.configured == nil {
				unsetEnv(t, "LOCAL_STORAGE_DIR")
			} else {
				t.Setenv("LOCAL_STORAGE_DIR", *test.configured)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("load config: %v", err)
			}
			if cfg.LocalStorageDir != test.want {
				t.Fatalf("LocalStorageDir = %q, want %q", cfg.LocalStorageDir, test.want)
			}
		})
	}
}

func TestLoadNormalizesSupportedEnvironmentAliases(t *testing.T) {
	setRequiredConfig(t)

	for input, expected := range map[string]string{
		" Development ": "development",
		"DEV":           "development",
		" Production ":  "production",
		"PROD":          "production",
	} {
		t.Run(input, func(t *testing.T) {
			t.Setenv("ENV", input)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("load config: %v", err)
			}
			if cfg.Env != expected {
				t.Fatalf("expected %q, got %q", expected, cfg.Env)
			}
		})
	}
}

func TestProductionRequiresIndependentStrongSecrets(t *testing.T) {
	setRequiredConfig(t)
	t.Setenv("ENV", "production")

	t.Setenv("JWT_SECRET", "short")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "JWT_SECRET must be at least 32") {
		t.Fatalf("expected short JWT secret error, got %v", err)
	}

	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("APP_ENCRYPTION_KEY", strings.Repeat("x", 32))
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "must be different") {
		t.Fatalf("expected independent secret error, got %v", err)
	}
}

func TestWebhookWorkerConfigurationValidation(t *testing.T) {
	setRequiredConfig(t)
	t.Setenv("ENV", "production")
	t.Setenv("WEBHOOK_WORKERS", "many")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "WEBHOOK_WORKERS must be an integer") {
		t.Fatalf("expected strict production parsing error, got %v", err)
	}

	t.Setenv("WEBHOOK_WORKERS", "0")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "WEBHOOK_WORKERS must be between") {
		t.Fatalf("expected production range error, got %v", err)
	}

	t.Setenv("ENV", "development")
	t.Setenv("WEBHOOK_WORKERS", "many")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("development should fall back to defaults: %v", err)
	}
	if cfg.WebhookWorkers != 4 {
		t.Fatalf("expected development default, got %d", cfg.WebhookWorkers)
	}
}

func TestRuntimeRoleAndDatabasePoolValidation(t *testing.T) {
	setRequiredConfig(t)
	t.Setenv("ENV", "production")
	t.Setenv("PROCESS_ROLE", "frontend")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "PROCESS_ROLE must be one of") {
		t.Fatalf("expected process role validation error, got %v", err)
	}

	t.Setenv("PROCESS_ROLE", "worker")
	t.Setenv("DB_MAX_OPEN_CONNS", "5")
	t.Setenv("DB_MAX_IDLE_CONNS", "6")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "DB_MAX_IDLE_CONNS cannot exceed") {
		t.Fatalf("expected database pool validation error, got %v", err)
	}

	t.Setenv("DB_MAX_IDLE_CONNS", "2")
	t.Setenv("BIND_ADDRESS", "0.0.0.0")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load worker config: %v", err)
	}
	if cfg.ProcessRole != "worker" || cfg.BindAddress != "0.0.0.0" || cfg.DBMaxOpenConns != 5 || cfg.DBMaxIdleConns != 2 {
		t.Fatalf("unexpected runtime config: %#v", cfg)
	}

	t.Setenv("DB_MAX_OPEN_CONNS", "3")
	t.Setenv("DB_MAX_IDLE_CONNS", "")
	if cfg, err = Load(); err != nil || cfg.DBMaxIdleConns != 3 {
		t.Fatalf("idle connections do not follow a small pool: %+v, %v", cfg, err)
	}
	t.Setenv("DB_MAX_OPEN_CONNS", "")
	if cfg, err = Load(); err != nil || cfg.DBMaxOpenConns != defaultDBMaxOpenConns(runtime.GOMAXPROCS(0)) {
		t.Fatalf("an empty value did not select the default pool size: %+v, %v", cfg, err)
	}
}

func TestDefaultPoolSizeFollowsTheProcessorCores(t *testing.T) {
	for cores, want := range map[int]int{1: 8, 2: 8, 4: 16, 12: 25} {
		if got := defaultDBMaxOpenConns(cores); got != want {
			t.Errorf("%d cores = %d connections, want %d", cores, got, want)
		}
	}
}

func TestLocalResponseCacheDefaultsToSingleProcessMode(t *testing.T) {
	setRequiredConfig(t)
	t.Setenv("ENV", "development")

	t.Setenv("PROCESS_ROLE", "all")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load all-in-one config: %v", err)
	}
	if !cfg.LocalResponseCacheEnabled {
		t.Fatal("expected local response cache for all-in-one process")
	}

	t.Setenv("PROCESS_ROLE", "api")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load API config: %v", err)
	}
	if cfg.LocalResponseCacheEnabled {
		t.Fatal("expected independently scalable API process to disable local response cache by default")
	}

	t.Setenv("LOCAL_RESPONSE_CACHE_ENABLED", "true")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load explicit local response cache config: %v", err)
	}
	if !cfg.LocalResponseCacheEnabled {
		t.Fatal("expected explicit local response cache opt-in")
	}

	t.Setenv("LOCAL_RESPONSE_CACHE_ENABLED", "sometimes")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "LOCAL_RESPONSE_CACHE_ENABLED must be true or false") {
		t.Fatalf("expected strict local response cache validation error, got %v", err)
	}
}

func TestAppURLValidation(t *testing.T) {
	setRequiredConfig(t)
	t.Setenv("ENV", "development")

	t.Setenv("APP_URL", "https://cms.example.com/")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load app url: %v", err)
	}
	if cfg.AppURL != "https://cms.example.com" {
		t.Fatalf("expected trimmed APP_URL, got %q", cfg.AppURL)
	}

	t.Setenv("APP_URL", "ftp://cms.example.com")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "http or https") {
		t.Fatalf("expected scheme error, got %v", err)
	}

	t.Setenv("APP_URL", "https://user:pass@cms.example.com")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "userinfo") {
		t.Fatalf("expected userinfo error, got %v", err)
	}

	t.Setenv("ENV", "production")
	t.Setenv("APP_URL", "http://cms.example.com")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("expected production https error, got %v", err)
	}

	t.Setenv("APP_URL", "http://localhost:8080")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("localhost http should be allowed in production: %v", err)
	}
	if cfg.AppURL != "http://localhost:8080" {
		t.Fatalf("unexpected APP_URL %q", cfg.AppURL)
	}
}

func TestTrustedProxySettings(t *testing.T) {
	setRequiredConfig(t)
	t.Setenv("ENV", "development")

	t.Setenv("TRUSTED_PROXY_HOPS", "1")
	t.Setenv("TRUSTED_PROXY_CIDRS", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load hops: %v", err)
	}
	if cfg.TrustedProxyHops != 1 || len(cfg.TrustedProxyCIDRs) != 0 {
		t.Fatalf("unexpected proxy config: hops=%d cidrs=%d", cfg.TrustedProxyHops, len(cfg.TrustedProxyCIDRs))
	}

	t.Setenv("TRUSTED_PROXY_HOPS", "0")
	t.Setenv("TRUSTED_PROXY_CIDRS", "10.0.0.0/8,127.0.0.1")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load cidrs: %v", err)
	}
	if cfg.TrustedProxyHops != 0 || len(cfg.TrustedProxyCIDRs) != 2 {
		t.Fatalf("unexpected cidr config: %#v", cfg.ClientIPTrust())
	}

	t.Setenv("TRUSTED_PROXY_HOPS", "1")
	t.Setenv("TRUSTED_PROXY_CIDRS", "10.0.0.0/8")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("expected mutual exclusion error, got %v", err)
	}

	t.Setenv("TRUSTED_PROXY_HOPS", "0")
	t.Setenv("TRUSTED_PROXY_CIDRS", "not-a-cidr")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "TRUSTED_PROXY_CIDRS") {
		t.Fatalf("expected invalid cidr error, got %v", err)
	}
}

func TestLegacyTrustedProxySettingMigration(t *testing.T) {
	setRequiredConfig(t)
	t.Setenv("ENV", "development")
	os.Unsetenv("TRUSTED_PROXY_HOPS")
	t.Setenv("TRUSTED_PROXY_CIDRS", "")
	t.Setenv("TRUST_PROXY_HEADERS", "true")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load legacy proxy trust: %v", err)
	}
	if cfg.TrustedProxyHops != 1 {
		t.Fatalf("expected legacy proxy trust to migrate to one hop, got %d", cfg.TrustedProxyHops)
	}

	t.Setenv("TRUSTED_PROXY_HOPS", "0")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load explicit proxy trust: %v", err)
	}
	if cfg.TrustedProxyHops != 0 {
		t.Fatalf("expected explicit new setting to take precedence, got %d", cfg.TrustedProxyHops)
	}
}

func TestInvalidPluginRunnerSettingsDisableSidecarsWithoutFailingStartup(t *testing.T) {
	cases := map[string]map[string]string{
		"unknown mode":          {"PLUGIN_RUNNER_MODE": "sandbox"},
		"embedded off all":      {"PROCESS_ROLE": "api", "PLUGIN_RUNNER_MODE": "embedded"},
		"short secret":          {"PLUGIN_RUNNER_SECRET": "short"},
		"secret reuses jwt":     {"PLUGIN_RUNNER_SECRET": strings.Repeat("j", 32)},
		"memory not a number":   {"PLUGIN_RUNNER_MEMORY_MB": "lots"},
		"max runs out of range": {"PLUGIN_RUNNER_MAX_RUNS": "0"},
		"disk below minimum":    {"PLUGIN_RUNNER_DISK_MB": "10"},
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			setRequiredConfig(t)
			t.Setenv("ENV", "production")
			for key, value := range env {
				t.Setenv(key, value)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("a runner setting must not stop the core: %v", err)
			}
			if cfg.PluginRunnerMode != PluginRunnerDisabled || cfg.PluginRunnerSecret != "" || cfg.PluginRunnerConfigError == "" {
				t.Fatalf("mode=%q secret set=%v error=%q", cfg.PluginRunnerMode, cfg.PluginRunnerSecret != "", cfg.PluginRunnerConfigError)
			}
		})
	}

	setRequiredConfig(t)
	t.Setenv("ENV", "production")
	t.Setenv("PLUGIN_RUNNER_SECRET", strings.Repeat("r", 32))
	cfg, err := Load()
	if err != nil || cfg.PluginRunnerConfigError != "" || cfg.PluginRunnerSecret == "" {
		t.Fatalf("valid runner settings: err=%v config error=%q", err, cfg.PluginRunnerConfigError)
	}
}
