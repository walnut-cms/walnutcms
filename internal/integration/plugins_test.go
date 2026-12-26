package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestBuiltinPluginReconcilesStateChangedByAnotherReplica(t *testing.T) {
	env, fixtures := setupSeed(t)
	var builtin models.Plugin
	if err := env.DB.First(&builtin, "id = ?", plugins.EmailPluginID).Error; err != nil {
		t.Fatalf("load built-in plugin: %v", err)
	}
	if builtin.SiteID != nil {
		t.Fatalf("global built-in plugin must have NULL site_id, got %q", *builtin.SiteID)
	}

	configured := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses/config", map[string]string{
		"region": "us-east-1", "from_email": "noreply@example.com", "from_name": "WalnutCMS",
		"access_key_id": "AKIAINTEGRATION", "secret_access_key": "integration-secret",
	}, &fixtures.SuperAdmin)
	if configured.Code != http.StatusOK {
		t.Fatalf("configure email plugin: %d: %s", configured.Code, configured.Body.String())
	}
	enabled := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses", map[string]bool{"enabled": true}, &fixtures.SuperAdmin)
	if enabled.Code != http.StatusOK {
		t.Fatalf("enable email plugin: %d: %s", enabled.Code, enabled.Body.String())
	}

	if err := env.DB.Model(&models.Plugin{}).Where("id = ?", plugins.EmailPluginID).Updates(map[string]interface{}{
		"enabled": false, "runtime_state": string(models.PluginRuntimeStateDisabled),
		"health_status": string(models.PluginHealthInactive),
	}).Error; err != nil {
		t.Fatalf("simulate remote disable: %v", err)
	}
	manager := plugins.Get()
	if err := manager.Reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile disabled plugin: %v", err)
	}
	disabled, err := manager.Detail(plugins.EmailPluginID)
	if err != nil {
		t.Fatalf("load disabled plugin: %v", err)
	}
	if disabled.Enabled || disabled.RuntimeState != string(models.PluginRuntimeStateDisabled) {
		t.Fatalf("expected reconciled disabled plugin, got enabled=%t state=%s", disabled.Enabled, disabled.RuntimeState)
	}

	if err := env.DB.Model(&models.Plugin{}).Where("id = ?", plugins.EmailPluginID).Update("enabled", true).Error; err != nil {
		t.Fatalf("simulate remote enable: %v", err)
	}
	if err := manager.Reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile enabled plugin: %v", err)
	}
	restarted, err := manager.Detail(plugins.EmailPluginID)
	if err != nil {
		t.Fatalf("load restarted plugin: %v", err)
	}
	if !restarted.Enabled || restarted.RuntimeState != string(models.PluginRuntimeStateRunning) {
		t.Fatalf("expected reconciled running plugin, got enabled=%t state=%s", restarted.Enabled, restarted.RuntimeState)
	}
}

func TestPluginManagementRequiresSuperAdminAndPersistsGlobalEmailConfig(t *testing.T) {
	env, fixtures := setupSeed(t)

	forbidden := env.Request(t, http.MethodGet, "/api/admin/plugins", nil, &fixtures.Admin)
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", forbidden.Code, forbidden.Body.String())
	}

	list := env.Request(t, http.MethodGet, "/api/admin/plugins", nil, &fixtures.SuperAdmin)
	listBody := list.Body.String()
	if list.Code != http.StatusOK || !strings.Contains(listBody, "email.aws_ses") {
		t.Fatalf("expected SES email plugin in list, got %d: %s", list.Code, listBody)
	}
	legacyEmailID := "email." + "send" + "grid"
	if strings.Contains(listBody, legacyEmailID) {
		t.Fatalf("expected retired email plugin to be absent, got body: %s", listBody)
	}

	updatedConfig := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses/config", map[string]string{
		"region":            "us-east-1",
		"from_email":        "noreply@example.com",
		"from_name":         "WalnutCMS",
		"reply_to_email":    "support@example.com",
		"access_key_id":     "AKIAINTEGRATION",
		"secret_access_key": "integration-secret",
	}, &fixtures.SuperAdmin)
	configBody := updatedConfig.Body.String()
	if updatedConfig.Code != http.StatusOK ||
		!strings.Contains(configBody, `"region":"us-east-1"`) ||
		!strings.Contains(configBody, `"access_key_id_configured":true`) ||
		!strings.Contains(configBody, `"secret_access_key_configured":true`) {
		t.Fatalf("expected configured SES plugin, got %d: %s", updatedConfig.Code, configBody)
	}
	if strings.Contains(configBody, "AKIAINTEGRATION") || strings.Contains(configBody, "integration-secret") {
		t.Fatalf("expected AWS credentials to be hidden, got body: %s", configBody)
	}

	resavedConfig := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses/config", map[string]string{
		"region":            "ap-south-1",
		"from_email":        "noreply@example.com",
		"from_name":         "WalnutCMS",
		"reply_to_email":    "support@example.com",
		"access_key_id":     "",
		"secret_access_key": "",
	}, &fixtures.SuperAdmin)
	resavedBody := resavedConfig.Body.String()
	if resavedConfig.Code != http.StatusOK ||
		!strings.Contains(resavedBody, `"region":"ap-south-1"`) ||
		!strings.Contains(resavedBody, `"access_key_id_configured":true`) ||
		!strings.Contains(resavedBody, `"secret_access_key_configured":true`) {
		t.Fatalf("expected blank credentials to preserve stored values, got %d: %s", resavedConfig.Code, resavedBody)
	}

	enabled := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses", map[string]bool{
		"enabled": true,
	}, &fixtures.SuperAdmin)
	if enabled.Code != http.StatusOK || !strings.Contains(enabled.Body.String(), `"runtime_state":"running"`) {
		t.Fatalf("expected running plugin, got %d: %s", enabled.Code, enabled.Body.String())
	}

	testsupport.SetSetting(t, "require_email_verification", true)

	disableBlocked := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses", map[string]bool{
		"enabled": false,
	}, &fixtures.SuperAdmin)
	if disableBlocked.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d: %s", disableBlocked.Code, disableBlocked.Body.String())
	}
}

func TestPluginStateUpdateRequiresEnabledField(t *testing.T) {
	env, fixtures := setupSeed(t)

	updatedConfig := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses/config", map[string]string{
		"region":            "us-east-1",
		"from_email":        "noreply@example.com",
		"from_name":         "WalnutCMS",
		"reply_to_email":    "support@example.com",
		"access_key_id":     "AKIAINTEGRATION",
		"secret_access_key": "integration-secret",
	}, &fixtures.SuperAdmin)
	if updatedConfig.Code != http.StatusOK {
		t.Fatalf("expected config update to succeed, got %d: %s", updatedConfig.Code, updatedConfig.Body.String())
	}

	enabled := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses", map[string]bool{
		"enabled": true,
	}, &fixtures.SuperAdmin)
	if enabled.Code != http.StatusOK {
		t.Fatalf("expected plugin enable to succeed, got %d: %s", enabled.Code, enabled.Body.String())
	}

	malformed := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses", map[string]string{}, &fixtures.SuperAdmin)
	if malformed.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing enabled field, got %d: %s", malformed.Code, malformed.Body.String())
	}

	detail := env.Request(t, http.MethodGet, "/api/admin/plugins/email.aws_ses", nil, &fixtures.SuperAdmin)
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `"enabled":true`) {
		t.Fatalf("expected plugin state to remain enabled, got %d: %s", detail.Code, detail.Body.String())
	}
}

func TestOpenAIPluginConfigIsSuperAdminOnlyAndHidesSecret(t *testing.T) {
	env, fixtures := setupSeed(t)

	list := env.Request(t, http.MethodGet, "/api/admin/plugins", nil, &fixtures.SuperAdmin)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "ai.openai") {
		t.Fatalf("expected OpenAI plugin in list, got %d: %s", list.Code, list.Body.String())
	}

	forbidden := env.Request(t, http.MethodPut, "/api/admin/plugins/ai.openai/config", map[string]interface{}{
		"model":   "gpt-5.5",
		"api_key": "sk-test",
	}, &fixtures.Admin)
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", forbidden.Code, forbidden.Body.String())
	}

	updatedConfig := env.Request(t, http.MethodPut, "/api/admin/plugins/ai.openai/config", map[string]interface{}{
		"model":             "gpt-5.5",
		"reasoning_effort":  "low",
		"text_verbosity":    "low",
		"max_output_tokens": 1200,
		"timeout_seconds":   45,
		"api_key":           "sk-integration-key",
	}, &fixtures.SuperAdmin)
	body := updatedConfig.Body.String()
	if updatedConfig.Code != http.StatusOK || !strings.Contains(body, `"api_key_configured":true`) {
		t.Fatalf("expected configured OpenAI plugin, got %d: %s", updatedConfig.Code, body)
	}
	if strings.Contains(body, "sk-integration-key") {
		t.Fatalf("expected OpenAI API key to be hidden, got body: %s", body)
	}
}

func TestOpenAIPluginConfigCanBeSavedWhileEnabled(t *testing.T) {
	env, fixtures := setupSeed(t)

	updatedConfig := env.Request(t, http.MethodPut, "/api/admin/plugins/ai.openai/config", map[string]interface{}{
		"model":             "gpt-5.4-mini",
		"reasoning_effort":  "low",
		"text_verbosity":    "low",
		"max_output_tokens": 128000,
		"timeout_seconds":   100,
		"api_key":           "sk-enabled-integration-key",
	}, &fixtures.SuperAdmin)
	if updatedConfig.Code != http.StatusOK {
		t.Fatalf("expected config update to succeed, got %d: %s", updatedConfig.Code, updatedConfig.Body.String())
	}

	enabled := env.Request(t, http.MethodPut, "/api/admin/plugins/ai.openai", map[string]bool{
		"enabled": true,
	}, &fixtures.SuperAdmin)
	if enabled.Code != http.StatusOK || !strings.Contains(enabled.Body.String(), `"runtime_state":"running"`) {
		t.Fatalf("expected running OpenAI plugin, got %d: %s", enabled.Code, enabled.Body.String())
	}

	resavedConfig := env.Request(t, http.MethodPut, "/api/admin/plugins/ai.openai/config", map[string]interface{}{
		"model":             "gpt-5.4-mini",
		"reasoning_effort":  "low",
		"text_verbosity":    "low",
		"max_output_tokens": 128000,
		"timeout_seconds":   100,
		"api_key":           "sk-enabled-integration-key-updated",
	}, &fixtures.SuperAdmin)
	body := resavedConfig.Body.String()
	if resavedConfig.Code != http.StatusOK || !strings.Contains(body, `"runtime_state":"running"`) {
		t.Fatalf("expected enabled OpenAI config save to return running plugin, got %d: %s", resavedConfig.Code, body)
	}
	if !strings.Contains(body, `"max_output_tokens":16000`) {
		t.Fatalf("expected max output tokens to be clamped, got body: %s", body)
	}
	if strings.Contains(body, "sk-enabled-integration-key-updated") {
		t.Fatalf("expected OpenAI API key to be hidden, got body: %s", body)
	}
}

func TestAIGenerationRequiresConfiguredPlugin(t *testing.T) {
	env, fixtures := setupSeed(t)

	response := env.Request(t, http.MethodPost, "/api/admin/site-1/ai/generate", map[string]interface{}{
		"type_key":          "article",
		"operation":         "metadata",
		"document":          map[string]interface{}{"title": "Hello World"},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Editor)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", response.Code, response.Body.String())
	}
}

func TestUnconfiguredEnabledOpenAIPluginDoesNotFailReconcile(t *testing.T) {
	env, _ := setupSeed(t)

	// Earlier releases allowed this state, so it can exist after an update.
	if err := env.DB.Model(&models.Plugin{}).Where("id = ?", plugins.OpenAIPluginID).Updates(map[string]interface{}{
		"enabled": true, "consecutive_failures": 112, "next_retry_at": time.Now().Add(-time.Minute), "retry_version": "earlier",
	}).Error; err != nil {
		t.Fatalf("enable unconfigured plugin: %v", err)
	}

	manager := plugins.Get()
	if err := manager.Reconcile(context.Background()); err != nil {
		t.Fatalf("reconcile must not fail CMS boot for unconfigured OpenAI plugin: %v", err)
	}

	detail, err := manager.Detail(plugins.OpenAIPluginID)
	if err != nil {
		t.Fatalf("load OpenAI plugin detail: %v", err)
	}
	if !detail.Enabled {
		t.Fatalf("expected OpenAI plugin to remain enabled")
	}
	if detail.RuntimeState != string(models.PluginRuntimeStateFailed) {
		t.Fatalf("expected failed runtime state, got %s", detail.RuntimeState)
	}
	if detail.LastError != "plugin not configured: api_key" {
		t.Fatalf("expected last_error to name api_key once, got %q", detail.LastError)
	}
	if detail.ConsecutiveFailures != 0 || detail.NextRetryAt != nil {
		t.Fatalf("expected missing settings not to count as retries, got failures=%d retry=%v",
			detail.ConsecutiveFailures, detail.NextRetryAt)
	}

	restartCount := func() int {
		var record models.Plugin
		if err := env.DB.Where("id = ?", plugins.OpenAIPluginID).First(&record).Error; err != nil {
			t.Fatalf("load plugin record: %v", err)
		}
		return record.RestartCount
	}
	before := restartCount()

	// Missing settings are reported once, not on every reconcile tick.
	if err := manager.Reconcile(context.Background()); err != nil {
		t.Fatalf("second reconcile: %v", err)
	}
	if got := restartCount(); got != before {
		t.Fatalf("expected no further start attempt, restart_count changed %d -> %d", before, got)
	}

	// Fixing the configuration converges the plugin back to healthy.
	if _, err := manager.UpdateGlobalConfig(context.Background(), plugins.OpenAIPluginID, nil, map[string]string{
		"api_key": "integration-test-key",
	}); err != nil {
		t.Fatalf("configure OpenAI api_key: %v", err)
	}
	recovered, err := manager.Detail(plugins.OpenAIPluginID)
	if err != nil {
		t.Fatalf("load recovered OpenAI plugin: %v", err)
	}
	if recovered.RuntimeState != string(models.PluginRuntimeStateRunning) ||
		recovered.HealthStatus != string(models.PluginHealthHealthy) {
		t.Fatalf("expected recovered running/healthy plugin, got state=%s health=%s",
			recovered.RuntimeState, recovered.HealthStatus)
	}
	if recovered.ConsecutiveFailures != 0 || recovered.NextRetryAt != nil {
		t.Fatalf("expected configuration change to clear retry state, got failures=%d retry=%v",
			recovered.ConsecutiveFailures, recovered.NextRetryAt)
	}
}

func TestApprovalFlowsDoNotRequireEmailPlugin(t *testing.T) {
	env, fixtures := setupSeed(t)

	approveUser := env.Request(t, http.MethodPost, "/api/admin/users/"+fixtures.PendingUser.ID+"/approve", nil, &fixtures.Admin)
	if approveUser.Code != http.StatusOK {
		t.Fatalf("expected direct approval to succeed without email plugin, got %d: %s", approveUser.Code, approveUser.Body.String())
	}

	var approvedUserState bool
	if err := env.DB.Table("users").Where("id = ?", fixtures.PendingUser.ID).Select("is_approved").Scan(&approvedUserState).Error; err != nil {
		t.Fatalf("expected approved user lookup to succeed: %v", err)
	}
	if !approvedUserState {
		t.Fatalf("expected pending user to be approved after approve endpoint")
	}

	if err := env.DB.Model(&fixtures.UnverifiedUser).Update("is_approved", false).Error; err != nil {
		t.Fatalf("expected test setup to mark user pending approval: %v", err)
	}

	updateApproval := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.UnverifiedUser.ID, map[string]bool{
		"is_approved": true,
	}, &fixtures.Admin)
	if updateApproval.Code != http.StatusOK {
		t.Fatalf("expected update approval to succeed without email plugin, got %d: %s", updateApproval.Code, updateApproval.Body.String())
	}
}

func sesSettings(extra map[string]string) map[string]string {
	settings := map[string]string{
		"provider": "aws_ses", "region": "us-east-1", "from_email": "noreply@example.com", "from_name": "WalnutCMS",
		"access_key_id": "AKIAINTEGRATION", "secret_access_key": "integration-secret",
	}
	for key, value := range extra {
		settings[key] = value
	}
	return settings
}

func missingSettings(t *testing.T, response *httptest.ResponseRecorder) []string {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Missing []string `json:"missing"`
			} `json:"details"`
		} `json:"error"`
	}
	testsupport.DecodeJSON(t, response, &body)
	if response.Code != http.StatusBadRequest || body.Error.Code != "validation_error" {
		t.Fatalf("expected a validation error, got %d: %s", response.Code, response.Body.String())
	}
	return body.Error.Details.Missing
}

func TestBuiltinPluginsCannotBeEnabledWithoutSettings(t *testing.T) {
	env, fixtures := setupSeed(t)

	for id, field := range map[string]string{
		plugins.EmailPluginID: "secret_access_key", plugins.OpenAIPluginID: "api_key", plugins.BackupPluginID: "bucket",
	} {
		refused := env.Request(t, http.MethodPut, "/api/admin/plugins/"+id, map[string]bool{"enabled": true}, &fixtures.SuperAdmin)
		if missing := missingSettings(t, refused); !slices.Contains(missing, field) {
			t.Fatalf("expected %s to report %s, got %v", id, field, missing)
		}
		detail, err := plugins.Get().Detail(id)
		if err != nil {
			t.Fatalf("load %s: %v", id, err)
		}
		if detail.Enabled || detail.RuntimeState != string(models.PluginRuntimeStateDisabled) || detail.LastError != "" {
			t.Fatalf("expected %s to stay off, got %+v", id, detail.Snapshot)
		}
	}
}

func TestEnabledEmailPluginKeepsCompleteSettings(t *testing.T) {
	env, fixtures := setupSeed(t)
	save := func(settings map[string]string) *httptest.ResponseRecorder {
		return env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses/config", settings, &fixtures.SuperAdmin)
	}

	// Settings can be filled in step by step while the plugin is off.
	if partial := save(map[string]string{"from_email": "noreply@example.com"}); partial.Code != http.StatusOK {
		t.Fatalf("save partial settings: %d: %s", partial.Code, partial.Body.String())
	}
	if invalid := save(sesSettings(map[string]string{"from_email": "WalnutCMS"})); invalid.Code != http.StatusBadRequest ||
		!strings.Contains(invalid.Body.String(), "from_email must be an email address") {
		t.Fatalf("expected an invalid address to be refused, got %d: %s", invalid.Code, invalid.Body.String())
	}
	if saved := save(sesSettings(nil)); saved.Code != http.StatusOK {
		t.Fatalf("save settings: %d: %s", saved.Code, saved.Body.String())
	}
	if enabled := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses", map[string]bool{"enabled": true}, &fixtures.SuperAdmin); enabled.Code != http.StatusOK {
		t.Fatalf("enable email plugin: %d: %s", enabled.Code, enabled.Body.String())
	}

	if missing := missingSettings(t, save(sesSettings(map[string]string{"region": ""}))); !slices.Equal(missing, []string{"region"}) {
		t.Fatalf("unexpected missing settings %v", missing)
	}
	if missing := missingSettings(t, save(sesSettings(map[string]string{"provider": "resend"}))); !slices.Equal(missing, []string{"resend_api_key"}) {
		t.Fatalf("unexpected missing settings %v", missing)
	}
	detail, err := plugins.Get().Detail(plugins.EmailPluginID)
	if err != nil {
		t.Fatalf("load email plugin: %v", err)
	}
	if detail.RuntimeState != string(models.PluginRuntimeStateRunning) || detail.GlobalConfig["region"] != "us-east-1" || detail.GlobalConfig["provider"] != "aws_ses" {
		t.Fatalf("expected refused settings to change nothing, got state=%s config=%v", detail.RuntimeState, detail.GlobalConfig)
	}
}

func TestEmailPluginSwitchesProviderAndKeepsBothSettings(t *testing.T) {
	env, fixtures := setupSeed(t)
	save := func(settings map[string]string) map[string]interface{} {
		t.Helper()
		response := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses/config", settings, &fixtures.SuperAdmin)
		if response.Code != http.StatusOK {
			t.Fatalf("save settings: %d: %s", response.Code, response.Body.String())
		}
		if strings.Contains(response.Body.String(), "re_integration") {
			t.Fatalf("expected the API key to be hidden, got %s", response.Body.String())
		}
		var detail plugins.Detail
		testsupport.DecodeJSON(t, response, &detail)
		if detail.Enabled && detail.RuntimeState != string(models.PluginRuntimeStateRunning) {
			t.Fatalf("expected a running plugin, got %s: %s", detail.RuntimeState, detail.LastError)
		}
		return detail.GlobalConfig
	}

	save(sesSettings(nil))
	if enabled := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses", map[string]bool{"enabled": true}, &fixtures.SuperAdmin); enabled.Code != http.StatusOK {
		t.Fatalf("enable email plugin: %d: %s", enabled.Code, enabled.Body.String())
	}

	resend := save(map[string]string{
		"provider": "resend", "from_email": "hello@example.com", "from_name": "WalnutCMS", "resend_api_key": "re_integration",
	})
	if resend["provider"] != "resend" || resend["resend_api_key_configured"] != true ||
		resend["region"] != "us-east-1" || resend["secret_access_key_configured"] != true {
		t.Fatalf("expected Resend with the Amazon SES settings kept, got %v", resend)
	}
	// A client that predates providers must not switch the provider back.
	if unnamed := save(map[string]string{"from_email": "hello@example.com", "from_name": "News"}); unnamed["provider"] != "resend" || unnamed["from_name"] != "News" {
		t.Fatalf("expected the provider to stay, got %v", unnamed)
	}
	if ses := save(sesSettings(map[string]string{"access_key_id": "", "secret_access_key": ""})); ses["provider"] != "aws_ses" || ses["resend_api_key_configured"] != true {
		t.Fatalf("expected Amazon SES with the stored credentials, got %v", ses)
	}
}

func TestBuiltinPluginFromNewerReleaseIsIgnored(t *testing.T) {
	env, fixtures := setupSeed(t)
	newer := models.Plugin{
		ID: "search.newer_release", Name: "Search", Kind: string(models.PluginKindBuiltin), Source: "core", Version: "9.0.0",
		Enabled: true, RuntimeState: string(models.PluginRuntimeStateRunning), HealthStatus: string(models.PluginHealthHealthy),
	}
	if err := env.DB.Create(&newer).Error; err != nil {
		t.Fatalf("create plugin of a newer release: %v", err)
	}

	manager := plugins.Get()
	if err := manager.SyncRegistry(); err != nil {
		t.Fatalf("sync registry: %v", err)
	}
	if err := manager.Reconcile(context.Background()); err != nil {
		t.Fatalf("an unknown built-in plugin must not stop the CMS: %v", err)
	}
	list := env.Request(t, http.MethodGet, "/api/admin/plugins", nil, &fixtures.SuperAdmin)
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), newer.ID) || !strings.Contains(list.Body.String(), plugins.EmailPluginID) {
		t.Fatalf("expected only the plugins of this release, got %d: %s", list.Code, list.Body.String())
	}
	path := "/api/admin/plugins/" + newer.ID
	for method, body := range map[string]interface{}{http.MethodGet: nil, http.MethodPut: map[string]bool{"enabled": false}} {
		if response := env.Request(t, method, path, body, &fixtures.SuperAdmin); response.Code != http.StatusNotFound {
			t.Fatalf("%s expected 404, got %d: %s", method, response.Code, response.Body.String())
		}
	}

	var stored models.Plugin
	if err := env.DB.First(&stored, "id = ?", newer.ID).Error; err != nil {
		t.Fatalf("load plugin of a newer release: %v", err)
	}
	if !stored.Enabled || stored.RuntimeState != newer.RuntimeState || stored.Version != newer.Version || stored.LastError != nil {
		t.Fatalf("expected the row to be left for the newer release, got %+v", stored)
	}
}

func TestStartupStoresEmailVerificationDefault(t *testing.T) {
	const key = "require_email_verification"
	configureEmail := func(*testsupport.TestEnv) {
		if _, err := plugins.Get().UpdateGlobalConfig(context.Background(), plugins.EmailPluginID, map[string]interface{}{
			"region": "us-east-1", "from_email": "noreply@example.com", "from_name": "WalnutCMS",
		}, map[string]string{"access_key_id": "AKIAINTEGRATION", "secret_access_key": "integration-secret"}); err != nil {
			t.Fatalf("configure email: %v", err)
		}
	}
	runEmail := func(env *testsupport.TestEnv) {
		configureEmail(env)
		if _, err := plugins.Get().SetEnabled(context.Background(), plugins.EmailPluginID, true); err != nil {
			t.Fatalf("enable email: %v", err)
		}
	}
	execute := func(env *testsupport.TestEnv, statement string) {
		if err := env.DB.Exec(statement, plugins.EmailPluginID).Error; err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	for name, testCase := range map[string]struct {
		prepare func(*testsupport.TestEnv)
		want    bool
	}{
		"new installation": {func(*testsupport.TestEnv) {}, false},
		"email enabled without settings": {func(env *testsupport.TestEnv) {
			execute(env, "UPDATE plugins SET enabled = true, enabled_at = now() WHERE id = ?")
		}, false},
		"email configured but never enabled": {configureEmail, false},
		"email running":                      {runEmail, true},
		"email ran before a rollback turned it off": {func(env *testsupport.TestEnv) {
			runEmail(env)
			execute(env, "UPDATE plugins SET enabled = false WHERE id = ?")
		}, true},
		"email ran before its settings were cleared": {func(env *testsupport.TestEnv) {
			runEmail(env)
			execute(env, "UPDATE plugin_configs SET config_json = '{}' WHERE plugin_id = ?")
		}, true},
		"turned off by an administrator": {func(env *testsupport.TestEnv) {
			runEmail(env)
			testsupport.SetSetting(t, key, false)
		}, false},
		"turned on without a working provider": {func(*testsupport.TestEnv) { testsupport.SetSetting(t, key, true) }, true},
	} {
		t.Run(name, func(t *testing.T) {
			env := testsupport.Setup(t)
			env.Reset(t)
			testCase.prepare(env)
			start := func() {
				t.Helper()
				if err := (services.SharedInitializer{
					EnsureSystemRoles: func(*gorm.DB) error { return nil },
					SyncPlugins:       plugins.Get().SyncRegistry,
				}).Run(env.DB, env.DB); err != nil {
					t.Fatalf("start: %v", err)
				}
				if err := services.GetSettings().LoadAll(); err != nil {
					t.Fatalf("load settings: %v", err)
				}
			}
			check := func() {
				t.Helper()
				policy, err := services.ReadAccountAccessPolicy(env.DB)
				if err != nil {
					t.Fatalf("read policy: %v", err)
				}
				if policy.RequireEmailVerification != testCase.want || services.GetSettings().RequireEmailVerification() != testCase.want {
					t.Fatalf("expected verification required = %t, got %t", testCase.want, policy.RequireEmailVerification)
				}
			}
			start()
			check()

			// Setting up email later must not change the stored choice.
			runEmail(env)
			start()
			check()
		})
	}
}
