package integration

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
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
	env, fixtures := setupSeed(t)

	enabled := env.Request(t, http.MethodPut, "/api/admin/plugins/ai.openai", map[string]bool{
		"enabled": true,
	}, &fixtures.SuperAdmin)
	if enabled.Code != http.StatusOK {
		t.Fatalf("expected enable without api_key to succeed as unhealthy plugin, got %d: %s", enabled.Code, enabled.Body.String())
	}
	body := enabled.Body.String()
	if !strings.Contains(body, `"enabled":true`) {
		t.Fatalf("expected plugin to stay enabled, got body: %s", body)
	}
	if !strings.Contains(body, `"runtime_state":"failed"`) && !strings.Contains(body, "api_key") {
		t.Fatalf("expected failed/unconfigured OpenAI plugin detail, got body: %s", body)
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
	if !strings.Contains(detail.LastError, "api_key") {
		t.Fatalf("expected last_error to mention api_key, got %q", detail.LastError)
	}

	restartCount := func() int {
		var record models.Plugin
		if err := env.DB.Where("id = ?", plugins.OpenAIPluginID).First(&record).Error; err != nil {
			t.Fatalf("load plugin record: %v", err)
		}
		return record.RestartCount
	}
	before := restartCount()

	// A failing plugin is retried with backoff, not on every reconcile tick.
	if err := manager.Reconcile(context.Background()); err != nil {
		t.Fatalf("second reconcile: %v", err)
	}
	if got := restartCount(); got != before {
		t.Fatalf("expected backoff to skip retry, restart_count changed %d -> %d", before, got)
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
