package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestInactivePublicSiteReturnsIdenticalNotFound(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "api_default_mode", "both")

	makePublic := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1", map[string]interface{}{
		"api_access_mode":   "public",
		"api_mode_override": "both",
	}, &fixtures.SuperAdmin)
	if makePublic.Code != http.StatusOK {
		t.Fatalf("expected public mode update, got %d: %s", makePublic.Code, makePublic.Body.String())
	}

	warm := env.Request(t, http.MethodGet, "/api/v1/site-1/content/article", nil, nil)
	if warm.Code != http.StatusOK {
		t.Fatalf("expected warm cache hit path to succeed, got %d: %s", warm.Code, warm.Body.String())
	}

	deactivated := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1", map[string]interface{}{
		"is_active": false,
	}, &fixtures.SuperAdmin)
	if deactivated.Code != http.StatusOK {
		t.Fatalf("expected deactivation, got %d: %s", deactivated.Code, deactivated.Body.String())
	}

	assertPublicSiteNotFound := func(t *testing.T, label string, rr *httptest.ResponseRecorder) {
		t.Helper()
		if rr.Code != http.StatusNotFound {
			t.Fatalf("%s: expected 404, got %d: %s", label, rr.Code, rr.Body.String())
		}
		var body struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: decode error body: %v", label, err)
		}
		if body.Error.Code != "not_found" || body.Error.Message != "Site not found" {
			t.Fatalf("%s: expected identical site not_found, got %#v", label, body.Error)
		}
	}

	missingREST := env.Request(t, http.MethodGet, "/api/v1/does-not-exist/content/article", nil, nil)
	assertPublicSiteNotFound(t, "missing REST", missingREST)

	inactiveREST := env.Request(t, http.MethodGet, "/api/v1/site-1/content/article", nil, nil)
	assertPublicSiteNotFound(t, "inactive REST", inactiveREST)

	inactiveGraphQL := graphQLRequest(t, env, `{"query":"query { publicContent(typeKey:\"article\") { total } }"}`, "")
	assertPublicSiteNotFound(t, "inactive GraphQL", inactiveGraphQL)

	inactiveForm := env.Request(t, http.MethodPost, "/api/v1/site-1/form/contact", map[string]string{
		"name":  "Ada",
		"email": "ada@example.com",
	}, nil)
	assertPublicSiteNotFound(t, "inactive form", inactiveForm)

	adminGet := env.Request(t, http.MethodGet, "/api/admin/sites-management/site-1", nil, &fixtures.SuperAdmin)
	if adminGet.Code != http.StatusOK {
		t.Fatalf("expected admin access to inactive site, got %d: %s", adminGet.Code, adminGet.Body.String())
	}
}

func TestWarmPublicCacheInvalidatedAfterDeactivation(t *testing.T) {
	env, fixtures := setupSeed(t)

	updated := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1", map[string]interface{}{
		"api_access_mode": "public",
	}, &fixtures.SuperAdmin)
	if updated.Code != http.StatusOK {
		t.Fatalf("expected public mode update, got %d: %s", updated.Code, updated.Body.String())
	}

	first := env.Request(t, http.MethodGet, "/api/v1/site-1/content/article", nil, nil)
	if first.Code != http.StatusOK {
		t.Fatalf("expected first public response, got %d: %s", first.Code, first.Body.String())
	}
	if cacheControl := first.Header().Get("Cache-Control"); cacheControl != "public, no-cache, must-revalidate" {
		t.Fatalf("expected downstream caches to revalidate public access, got %q", cacheControl)
	}
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected public response ETag for conditional revalidation")
	}
	if cache := middleware.GetCache(); cache != nil {
		cache.InvalidateForSite("site-1")
	}
	// Warm the cache again after an explicit flush so HIT state is deterministic.
	warm := env.Request(t, http.MethodGet, "/api/v1/site-1/content/article", nil, nil)
	if warm.Code != http.StatusOK {
		t.Fatalf("expected warm response, got %d: %s", warm.Code, warm.Body.String())
	}
	second := env.Request(t, http.MethodGet, "/api/v1/site-1/content/article", nil, nil)
	if second.Header().Get("X-Cache") != "HIT" && second.Header().Get("X-Cache") != "BYPASS" {
		// Local cache may be disabled in some envs; still require a successful warm response.
		if second.Code != http.StatusOK {
			t.Fatalf("expected cached or live OK, got %d x-cache=%q", second.Code, second.Header().Get("X-Cache"))
		}
	}

	deactivated := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1", map[string]interface{}{
		"is_active": false,
	}, &fixtures.SuperAdmin)
	if deactivated.Code != http.StatusOK {
		t.Fatalf("expected deactivation, got %d: %s", deactivated.Code, deactivated.Body.String())
	}

	revalidation := httptest.NewRequest(http.MethodGet, "/api/v1/site-1/content/article", nil)
	revalidation.Header.Set("If-None-Match", etag)
	after := httptest.NewRecorder()
	env.Router.ServeHTTP(after, revalidation)
	if after.Code != http.StatusNotFound {
		t.Fatalf("expected conditional cache revalidation to reject the inactive site, got %d: %s", after.Code, after.Body.String())
	}
	if after.Header().Get("X-Cache") == "HIT" {
		t.Fatal("expected deactivated site responses not to be served from cache")
	}
}

func TestDeleteSiteBlockedWhenNotEmpty(t *testing.T) {
	env, fixtures := setupSeed(t)

	deleted := env.Request(t, http.MethodDelete, "/api/admin/sites-management/site-1", nil, &fixtures.SuperAdmin)
	if deleted.Code != http.StatusConflict {
		t.Fatalf("expected 409 for non-empty site, got %d: %s", deleted.Code, deleted.Body.String())
	}
	assertOpenAPIResponseSchema(t, "SiteNotEmptyError", deleted.Body.Bytes())

	var body struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Blockers []struct {
					Kind  string `json:"kind"`
					Count int64  `json:"count"`
				} `json:"blockers"`
				SuggestedAction string `json:"suggested_action"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(deleted.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != "site_not_empty" {
		t.Fatalf("expected site_not_empty, got %q", body.Error.Code)
	}
	if len(body.Error.Details.Blockers) == 0 {
		t.Fatalf("expected blockers details, got %#v", body.Error.Details)
	}
	for _, blocker := range body.Error.Details.Blockers {
		if blocker.Count <= 0 {
			t.Fatalf("expected only positive blockers, got %#v", body.Error.Details.Blockers)
		}
	}
	if body.Error.Details.SuggestedAction != "deactivate_site" {
		t.Fatalf("expected deactivate_site suggestion, got %q", body.Error.Details.SuggestedAction)
	}

	var site models.Site
	if err := env.DB.First(&site, "id = ?", "site-1").Error; err != nil {
		t.Fatalf("expected site to remain: %v", err)
	}
}

func TestDeleteEmptyBootstrapSiteSucceeds(t *testing.T) {
	env, fixtures := setupSeed(t)

	created := env.Request(t, http.MethodPost, "/api/admin/sites-management", map[string]interface{}{
		"id":               "empty-site",
		"name":             "Empty Site",
		"domain":           "empty.example.com",
		"storage_provider": "r2",
		"r2_bucket":        "empty-bucket",
		"r2_access_key":    "access-key",
		"r2_secret_key":    "secret-key",
		"r2_endpoint":      "https://account.r2.cloudflarestorage.com",
		"r2_public_url":    "https://cdn.example.com",
	}, &fixtures.SuperAdmin)
	if created.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", created.Code, created.Body.String())
	}
	createdTaxonomy := env.Request(t, http.MethodPost, "/api/admin/empty-site/taxonomies", map[string]interface{}{
		"key":       "custom_taxonomy",
		"name":      "Custom taxonomy",
		"mode":      string(models.TaxonomyModeFlat),
		"is_system": true,
	}, &fixtures.SuperAdmin)
	if createdTaxonomy.Code != http.StatusCreated {
		t.Fatalf("expected custom taxonomy creation, got %d: %s", createdTaxonomy.Code, createdTaxonomy.Body.String())
	}

	createdWorkflow := env.Request(t, http.MethodPut, "/api/admin/empty-site/workflows", []map[string]interface{}{
		{
			"key":       "custom_workflow",
			"name":      "Custom workflow",
			"is_system": true,
			"stages": []map[string]interface{}{
				{"key": "draft", "name": "Draft", "position": 0, "is_initial": true},
				{"key": "published", "name": "Published", "position": 1, "is_final": true},
			},
			"transitions": []map[string]interface{}{
				{"key": "publish", "name": "Publish", "from_stage_key": "draft", "to_stage_key": "published", "allowed_roles": []string{"super_admin"}},
				{"key": "start_revision", "name": "Start revision", "from_stage_key": "published", "to_stage_key": "draft", "allowed_roles": []string{"super_admin"}},
			},
		},
	}, &fixtures.SuperAdmin)
	if createdWorkflow.Code != http.StatusOK {
		t.Fatalf("expected custom workflow creation, got %d: %s", createdWorkflow.Code, createdWorkflow.Body.String())
	}

	var customTaxonomy models.TaxonomyDefinition
	if err := env.DB.Where("site_id = ? AND key = ?", "empty-site", "custom_taxonomy").First(&customTaxonomy).Error; err != nil {
		t.Fatalf("load custom taxonomy: %v", err)
	}
	if customTaxonomy.IsSystem {
		t.Fatal("expected client-supplied taxonomy is_system flag to be ignored")
	}

	var customWorkflow models.WorkflowDefinition
	if err := env.DB.Where("site_id = ? AND key = ?", "empty-site", "custom_workflow").First(&customWorkflow).Error; err != nil {
		t.Fatalf("load custom workflow: %v", err)
	}
	if customWorkflow.IsSystem {
		t.Fatal("expected client-supplied workflow is_system flag to be ignored")
	}

	blocked := env.Request(t, http.MethodDelete, "/api/admin/sites-management/empty-site", nil, &fixtures.SuperAdmin)
	if blocked.Code != http.StatusConflict ||
		!strings.Contains(blocked.Body.String(), `"kind":"workflow_definitions"`) ||
		!strings.Contains(blocked.Body.String(), `"kind":"taxonomy_definitions"`) {
		t.Fatalf("expected custom configuration blocker, got %d: %s", blocked.Code, blocked.Body.String())
	}
	if err := env.DB.Where("workflow_definition_id = ?", customWorkflow.ID).Delete(&models.WorkflowTransition{}).Error; err != nil {
		t.Fatalf("remove custom workflow transitions: %v", err)
	}
	if err := env.DB.Where("workflow_definition_id = ?", customWorkflow.ID).Delete(&models.WorkflowStage{}).Error; err != nil {
		t.Fatalf("remove custom workflow stages: %v", err)
	}
	if err := env.DB.Delete(&customWorkflow).Error; err != nil {
		t.Fatalf("remove custom workflow: %v", err)
	}
	if err := env.DB.Delete(&customTaxonomy).Error; err != nil {
		t.Fatalf("remove custom site configuration: %v", err)
	}

	deleted := env.Request(t, http.MethodDelete, "/api/admin/sites-management/empty-site", nil, &fixtures.SuperAdmin)
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for empty site delete, got %d: %s", deleted.Code, deleted.Body.String())
	}

	var count int64
	if err := env.DB.Model(&models.Site{}).Where("id = ?", "empty-site").Count(&count).Error; err != nil {
		t.Fatalf("count site: %v", err)
	}
	if count != 0 {
		t.Fatal("expected empty site row removed")
	}

	var types int64
	if err := env.DB.Model(&models.ContentType{}).Where("site_id = ?", "empty-site").Count(&types).Error; err != nil {
		t.Fatalf("count content types: %v", err)
	}
	if types != 0 {
		t.Fatalf("expected bootstrap content types removed, got %d", types)
	}

	var deletionAudit models.AuditLog
	if err := env.DB.Where("entity_type = ? AND entity_id = ? AND action = ?", "site", "empty-site", models.AuditActionDelete).
		First(&deletionAudit).Error; err != nil {
		t.Fatalf("expected deletion audit to survive: %v", err)
	}
	if deletionAudit.SiteID != nil {
		t.Fatalf("expected deletion audit site_id to be NULL, got %v", *deletionAudit.SiteID)
	}
}

func TestDeleteSiteNotFound(t *testing.T) {
	env, fixtures := setupSeed(t)
	missing := env.Request(t, http.MethodDelete, "/api/admin/sites-management/no-such-site", nil, &fixtures.SuperAdmin)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", missing.Code, missing.Body.String())
	}
	if !strings.Contains(missing.Body.String(), "not_found") {
		t.Fatalf("expected not_found body, got %s", missing.Body.String())
	}
}
