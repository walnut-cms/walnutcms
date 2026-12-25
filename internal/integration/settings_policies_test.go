package integration

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestSettingsReportPolicyDefaults(t *testing.T) {
	env, fixtures := setupSeed(t)

	loaded := env.Request(t, http.MethodGet, "/api/admin/settings", nil, &fixtures.Admin)
	if loaded.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", loaded.Code, loaded.Body.String())
	}
	var settings map[string]interface{}
	testsupport.DecodeJSON(t, loaded, &settings)

	expected := map[string]interface{}{
		"session_lifetime_days":       float64(services.DefaultSessionLifetimeDays),
		"api_usage_retention_days":    float64(services.DefaultAPIUsageRetentionDays),
		"email_outbox_retention_days": float64(services.DefaultEmailOutboxRetentionDays),
		"audit_log_retention_days":    float64(365),
		"two_factor_requirement":      "off",
	}
	for key, want := range expected {
		if settings[key] != want {
			t.Fatalf("expected %s default %v, got %#v", key, want, settings[key])
		}
	}
	if origins, ok := settings["allowed_origins"].([]interface{}); !ok || len(origins) != 0 {
		t.Fatalf("expected empty allowed_origins default, got %#v", settings["allowed_origins"])
	}
}

func TestSettingsValidatePolicyValues(t *testing.T) {
	env, fixtures := setupSeed(t)

	rejected := []map[string]interface{}{
		{"session_lifetime_days": 0},
		{"session_lifetime_days": services.MaxSessionLifetimeDays + 1},
		{"session_lifetime_days": 1.5},
		{"api_usage_retention_days": services.MinAPIUsageRetentionDays - 1},
		{"email_outbox_retention_days": services.MaxEmailOutboxRetentionDays + 1},
		{"two_factor_requirement": "sometimes"},
		{"allowed_origins": []string{"*"}},
		{"allowed_origins": []string{"https://example.com/path"}},
		{"allowed_origins": []string{"ftp://example.com"}},
		{"allowed_origins": "https://example.com"},
		{"registration_enabled": "yes"},
		{"site_name": "   "},
		{"max_upload_size_mb": 0},
	}
	for _, payload := range rejected {
		response := env.Request(t, http.MethodPut, "/api/admin/settings", payload, &fixtures.Admin)
		if response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for %v, got %d: %s", payload, response.Code, response.Body.String())
		}
	}

	accepted := env.Request(t, http.MethodPut, "/api/admin/settings", map[string]interface{}{
		"session_lifetime_days":       7,
		"api_usage_retention_days":    180,
		"email_outbox_retention_days": 14,
		"two_factor_requirement":      "admins",
		"allowed_origins": []string{
			" HTTPS://Example.com/ ",
			"https://example.com",
			"http://localhost:3000",
			"https://example.com:443",
		},
	}, &fixtures.SuperAdmin)
	if accepted.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", accepted.Code, accepted.Body.String())
	}

	settings := services.GetSettings()
	if got := settings.GetAllowedOrigins(); len(got) != 2 || got[0] != "https://example.com" || got[1] != "http://localhost:3000" {
		t.Fatalf("expected normalized, de-duplicated origins, got %#v", got)
	}
	if got := settings.GetSessionLifetime(); got != 7*24*time.Hour {
		t.Fatalf("expected 7 day session lifetime, got %s", got)
	}
	if got := settings.GetAPIUsageRetention(); got != 180*24*time.Hour {
		t.Fatalf("expected 180 day API usage retention, got %s", got)
	}
	if got := settings.GetEmailOutboxRetention(); got != 14*24*time.Hour {
		t.Fatalf("expected 14 day outbox retention, got %s", got)
	}
}

func TestOutOfRangeStoredPolicyFallsBackToDefault(t *testing.T) {
	setupSeed(t)

	testsupport.SetSetting(t, "session_lifetime_days", 10000)
	if got := services.GetSettings().GetSessionLifetime(); got != services.DefaultSessionLifetimeDays*24*time.Hour {
		t.Fatalf("expected default session lifetime for an out-of-range row, got %s", got)
	}
	testsupport.SetSetting(t, "two_factor_requirement", "bogus")
	if services.GetSettings().TwoFactorRequiredForRole(string(models.RoleSuperAdmin)) {
		t.Fatal("expected an invalid requirement to fall back to off")
	}
}

func TestSessionLifetimeSettingAppliesToNewSessions(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "session_lifetime_days", 3)

	device := testsupport.NewTestDeviceKey(t)
	before := time.Now()
	session, err := services.CreateUserSessionWithDB(env.DB,
		fixtures.Author.ID,
		string(device.PublicJWK),
		device.Thumbprint,
		"lifetime test",
		"192.0.2.1",
	)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	want := before.Add(3 * 24 * time.Hour)
	if session.ExpiresAt.Before(want.Add(-time.Minute)) || session.ExpiresAt.After(want.Add(time.Minute)) {
		t.Fatalf("expected session to expire about %s, got %s", want, session.ExpiresAt)
	}
}

func TestCORSAllowedOriginsApplyWithoutRestart(t *testing.T) {
	env, _ := setupSeed(t)

	preflight := func(origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodOptions, "/api/settings/public", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", http.MethodGet)
		rr := httptest.NewRecorder()
		env.Router.ServeHTTP(rr, req)
		return rr
	}

	if got := preflight("https://app.example.com").Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected unknown origin to be refused, got %q", got)
	}

	testsupport.SetSetting(t, "allowed_origins", []string{"https://app.example.com"})

	if got := preflight("https://app.example.com").Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
		t.Fatalf("expected configured origin to be allowed, got %q", got)
	}
	if got := preflight("https://other.example.com").Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected other origin to stay refused, got %q", got)
	}
}

func TestTwoFactorRequirementGatesAdminAPIUntilEnrollment(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "two_factor_requirement", "admins")

	gated := env.Request(t, http.MethodGet, "/api/admin/sites", nil, &fixtures.Admin)
	if gated.Code != http.StatusForbidden {
		t.Fatalf("expected admin without 2FA to be gated, got %d: %s", gated.Code, gated.Body.String())
	}
	var gateError struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	testsupport.DecodeJSON(t, gated, &gateError)
	if gateError.Error.Code != "two_factor_setup_required" {
		t.Fatalf("expected two_factor_setup_required, got %q", gateError.Error.Code)
	}

	me := env.Request(t, http.MethodGet, "/api/auth/me", nil, &fixtures.Admin)
	if me.Code != http.StatusOK {
		t.Fatalf("expected /auth/me to stay available, got %d: %s", me.Code, me.Body.String())
	}
	var profile struct {
		TwoFactorEnabled  bool `json:"two_factor_enabled"`
		TwoFactorRequired bool `json:"two_factor_required"`
	}
	testsupport.DecodeJSON(t, me, &profile)
	if !profile.TwoFactorRequired || profile.TwoFactorEnabled {
		t.Fatalf("expected required and not enabled, got %+v", profile)
	}

	status := env.Request(t, http.MethodGet, "/api/auth/two-factor", nil, &fixtures.Admin)
	if status.Code != http.StatusOK {
		t.Fatalf("expected enrollment status to stay available, got %d: %s", status.Code, status.Body.String())
	}

	author := env.Request(t, http.MethodGet, "/api/admin/sites", nil, &fixtures.Author)
	if author.Code != http.StatusOK {
		t.Fatalf("expected author to be outside the admins requirement, got %d: %s", author.Code, author.Body.String())
	}

	enableTOTPForTest(t, env, fixtures.Admin)
	allowed := env.Request(t, http.MethodGet, "/api/admin/sites", nil, &fixtures.Admin)
	if allowed.Code != http.StatusOK {
		t.Fatalf("expected enrolled admin to pass the gate, got %d: %s", allowed.Code, allowed.Body.String())
	}

	disabled := env.Request(t, http.MethodDelete, "/api/auth/two-factor", nil, &fixtures.Admin)
	if disabled.Code != http.StatusConflict {
		t.Fatalf("expected required 2FA to refuse disabling, got %d: %s", disabled.Code, disabled.Body.String())
	}

	testsupport.SetSetting(t, "two_factor_requirement", "everyone")
	everyone := env.Request(t, http.MethodGet, "/api/admin/sites", nil, &fixtures.Author)
	if everyone.Code != http.StatusForbidden {
		t.Fatalf("expected author to be gated when everyone needs 2FA, got %d: %s", everyone.Code, everyone.Body.String())
	}
}

func enableTOTPForTest(t *testing.T, env *testsupport.TestEnv, user models.User) {
	t.Helper()
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Settings policy test", AccountName: user.Email})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := env.DB.Create(&models.UserTOTPCredential{UserID: user.ID, Secret: key.Secret(), EnabledAt: &now}).Error; err != nil {
		t.Fatal(err)
	}
}
