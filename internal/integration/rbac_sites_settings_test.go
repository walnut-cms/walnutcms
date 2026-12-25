package integration

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestAdminSitesRequiresAuthAndReturnsSafeSummary(t *testing.T) {
	env, fixtures := setupSeed(t)

	unauthorized := env.Request(t, http.MethodGet, "/api/admin/sites", nil, nil)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauthorized.Code)
	}

	authorized := env.Request(t, http.MethodGet, "/api/admin/sites", nil, &fixtures.Admin)
	if authorized.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", authorized.Code, authorized.Body.String())
	}

	body := authorized.Body.String()
	if strings.Contains(body, "r2_bucket") || strings.Contains(body, "s3_bucket") || strings.Contains(body, "public_api_base_url") {
		t.Fatalf("expected summary response without storage internals: %s", body)
	}

	scoped := env.Request(t, http.MethodGet, "/api/admin/sites", nil, &fixtures.ScopedEditor)
	if scoped.Code != http.StatusOK {
		t.Fatalf("expected scoped site list, got %d: %s", scoped.Code, scoped.Body.String())
	}
	var payload struct {
		Data []struct {
			ID          string   `json:"id"`
			Role        string   `json:"role"`
			Permissions []string `json:"permissions"`
		} `json:"data"`
	}
	if err := json.NewDecoder(scoped.Body).Decode(&payload); err != nil {
		t.Fatalf("decode scoped site list: %v", err)
	}
	sites := payload.Data
	if len(sites) != 1 || sites[0].ID != fixtures.Site.ID || sites[0].Role != "editor" {
		t.Fatalf("expected selected-site editor access, got %#v", sites)
	}
	if !slices.Contains(sites[0].Permissions, "content:publish") {
		t.Fatalf("expected permissions for effective editor role, got %#v", sites[0].Permissions)
	}
}

func TestSettingsPermissionsAndUpdateByKey(t *testing.T) {
	env, fixtures := setupSeed(t)

	forbidden := env.Request(t, http.MethodPut, "/api/admin/settings/site_name", map[string]string{
		"value": "Nope",
	}, &fixtures.Viewer)
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", forbidden.Code, forbidden.Body.String())
	}

	updated := env.Request(t, http.MethodPut, "/api/admin/settings/site_name", map[string]string{
		"value": "Renamed",
	}, &fixtures.Admin)
	if updated.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", updated.Code, updated.Body.String())
	}

	loaded := env.Request(t, http.MethodGet, "/api/admin/settings", nil, &fixtures.Admin)
	if loaded.Code != http.StatusOK || !strings.Contains(loaded.Body.String(), "Renamed") {
		t.Fatalf("expected updated setting in response, got %d: %s", loaded.Code, loaded.Body.String())
	}

	elevated := env.Request(t, http.MethodPut, "/api/admin/settings/default_user_role", map[string]string{
		"value": "super_admin",
	}, &fixtures.Admin)
	if elevated.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for elevated default_user_role, got %d: %s", elevated.Code, elevated.Body.String())
	}

	okRole := env.Request(t, http.MethodPut, "/api/admin/settings/default_user_role", map[string]string{
		"value": "editor",
	}, &fixtures.Admin)
	if okRole.Code != http.StatusOK {
		t.Fatalf("expected 200 for editor default role, got %d: %s", okRole.Code, okRole.Body.String())
	}

	singleSiteRestriction := env.Request(t, http.MethodPut, "/api/admin/settings/restrict_users_to_single_site", map[string]bool{
		"value": true,
	}, &fixtures.Admin)
	if singleSiteRestriction.Code != http.StatusOK {
		t.Fatalf("expected 200 for restrict_users_to_single_site, got %d: %s", singleSiteRestriction.Code, singleSiteRestriction.Body.String())
	}

	unknown := env.Request(t, http.MethodPut, "/api/admin/settings/arbitrary_key", map[string]string{
		"value": "x",
	}, &fixtures.Admin)
	if unknown.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for unknown setting key, got %d: %s", unknown.Code, unknown.Body.String())
	}
}

func TestSettingsAllowsUnrelatedUpdatesWhenEmailVerificationIsAlreadyEnabled(t *testing.T) {
	env, fixtures := setupSeed(t)

	testsupport.SetSetting(t, "require_email_verification", true)

	updated := env.Request(t, http.MethodPut, "/api/admin/settings/site_name", map[string]string{
		"value": "Still Editable",
	}, &fixtures.Admin)
	if updated.Code != http.StatusOK {
		t.Fatalf("expected unrelated setting update to succeed, got %d: %s", updated.Code, updated.Body.String())
	}
}

func TestSettingsCacheRefreshesChangesFromAnotherReplica(t *testing.T) {
	env, fixtures := setupSeed(t)
	var clockNanos atomic.Int64
	clockNanos.Store(time.Now().UTC().UnixNano())
	restoreClock := services.SetSettingsCacheClockForTests(func() time.Time {
		return time.Unix(0, clockNanos.Load()).UTC()
	})
	t.Cleanup(restoreClock)

	replicaA := services.NewSettingsService(env.DB)
	replicaB := services.NewSettingsService(env.DB)
	if err := replicaA.LoadAll(); err != nil {
		t.Fatalf("load replica A settings: %v", err)
	}
	if err := replicaB.LoadAll(); err != nil {
		t.Fatalf("load replica B settings: %v", err)
	}
	if !replicaB.IsRegistrationEnabled() {
		t.Fatal("expected registration to start enabled")
	}
	if err := replicaA.Set("registration_enabled", false, fixtures.Admin.ID); err != nil {
		t.Fatalf("update settings through replica A: %v", err)
	}
	if !replicaB.IsRegistrationEnabled() {
		t.Fatal("replica B refreshed before its bounded cache lifetime elapsed")
	}

	clockNanos.Add((5*time.Second + time.Nanosecond).Nanoseconds())
	if replicaB.IsRegistrationEnabled() {
		t.Fatal("replica B retained a stale security setting after cache expiry")
	}
}

func TestSiteRoleOverridesGlobalRole(t *testing.T) {
	env, fixtures := setupSeed(t)

	forbidden := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article", map[string]interface{}{
		"slug": "blocked",
		"document": map[string]interface{}{
			"title":   "Blocked",
			"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
		},
	}, &fixtures.Viewer)
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", forbidden.Code, forbidden.Body.String())
	}

	allowed := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article", map[string]interface{}{
		"slug": "allowed",
		"document": map[string]interface{}{
			"title":   "Allowed",
			"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
		},
	}, &fixtures.ScopedEditor)
	if allowed.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", allowed.Code, allowed.Body.String())
	}
}
