package integration

import (
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/handlers/admin"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

func TestAuditLogsListingAndPermissions(t *testing.T) {
	env, fixtures := setupSeed(t)

	adminCreate := env.Request(t, http.MethodPost, "/api/admin/site-1/assets/folders", map[string]interface{}{
		"name": "Admin-only folder",
	}, &fixtures.Admin)
	if adminCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating admin folder, got %d: %s", adminCreate.Code, adminCreate.Body.String())
	}
	editorCreate := env.Request(t, http.MethodPost, "/api/admin/site-1/assets/folders", map[string]interface{}{
		"name": "Editor-owned folder",
	}, &fixtures.Editor)
	if editorCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating editor folder, got %d: %s", editorCreate.Code, editorCreate.Body.String())
	}

	list := env.Request(t, http.MethodGet, "/api/admin/site-1/audit-logs", nil, &fixtures.Admin)
	if list.Code != http.StatusOK ||
		!strings.Contains(list.Body.String(), "Admin-only folder") ||
		!strings.Contains(list.Body.String(), "Editor-owned folder") {
		t.Fatalf("expected both asset_folder audit entries, got %d: %s", list.Code, list.Body.String())
	}

	superAdminList := env.Request(t, http.MethodGet, "/api/admin/site-1/audit-logs", nil, &fixtures.SuperAdmin)
	if superAdminList.Code != http.StatusOK ||
		!strings.Contains(superAdminList.Body.String(), "Admin-only folder") ||
		!strings.Contains(superAdminList.Body.String(), "Editor-owned folder") {
		t.Fatalf("expected complete super-admin audit trail, got %d: %s", superAdminList.Code, superAdminList.Body.String())
	}

	filtered := env.Request(t, http.MethodGet, "/api/admin/site-1/audit-logs?action=publish", nil, &fixtures.Admin)
	if filtered.Code != http.StatusOK || strings.Contains(filtered.Body.String(), "asset_folder") {
		t.Fatalf("expected publish-filtered list without folder event, got %d: %s", filtered.Code, filtered.Body.String())
	}

	editorList := env.Request(t, http.MethodGet, "/api/admin/site-1/audit-logs", nil, &fixtures.Editor)
	if editorList.Code != http.StatusOK ||
		!strings.Contains(editorList.Body.String(), "Editor-owned folder") ||
		strings.Contains(editorList.Body.String(), "Admin-only folder") {
		t.Fatalf("expected editor-owned audit trail only, got %d: %s", editorList.Code, editorList.Body.String())
	}

	if c := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]interface{}{
		"name":        "No Audit",
		"permissions": []string{"content:view", "assets:view", "assets:upload"},
	}, &fixtures.SuperAdmin); c.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating no-audit role, got %d: %s", c.Code, c.Body.String())
	}
	if upd := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.Author.ID, map[string]interface{}{
		"role": "no_audit",
	}, &fixtures.SuperAdmin); upd.Code != http.StatusOK {
		t.Fatalf("expected 200 assigning no_audit role, got %d: %s", upd.Code, upd.Body.String())
	}
	if siteRole := env.Request(t, http.MethodPost, "/api/admin/users/"+fixtures.Author.ID+"/sites", map[string]interface{}{
		"site_id": "site-1",
		"role":    "no_audit",
	}, &fixtures.SuperAdmin); siteRole.Code != http.StatusOK && siteRole.Code != http.StatusCreated {
		t.Fatalf("expected success assigning no_audit site role, got %d: %s", siteRole.Code, siteRole.Body.String())
	}
	middleware.InvalidatePermissionCache()
	if forbidden := env.Request(t, http.MethodGet, "/api/admin/site-1/audit-logs", nil, &fixtures.Author); forbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without audit permissions, got %d: %s", forbidden.Code, forbidden.Body.String())
	}
}

func TestAdminMutationAuditCoversPreviouslyUninstrumentedRoutesAndFailures(t *testing.T) {
	env, fixtures := setupSeed(t)

	updated := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1", map[string]string{
		"description": "Audited centrally",
	}, &fixtures.SuperAdmin)
	if updated.Code != http.StatusOK {
		t.Fatalf("update site: %d: %s", updated.Code, updated.Body.String())
	}

	failed := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1", map[string]string{
		"api_access_mode": "invalid",
	}, &fixtures.SuperAdmin)
	if failed.Code != http.StatusBadRequest {
		t.Fatalf("expected rejected mutation, got %d: %s", failed.Code, failed.Body.String())
	}

	var logs []models.AuditLog
	if err := env.DB.
		Where("entity_type = ? AND entity_id = ?", "site", "site-1").
		Order("created_at ASC").
		Find(&logs).Error; err != nil {
		t.Fatalf("load mutation audit events: %v", err)
	}
	if len(logs) != 2 {
		t.Fatalf("expected successful and failed mutation events, got %d", len(logs))
	}
	firstValues, _ := logs[0].NewValues.Data.(map[string]interface{})
	if succeeded, _ := firstValues["succeeded"].(bool); !succeeded {
		t.Fatalf("expected first audit event to be successful: %#v", logs[0].NewValues.Data)
	}
	secondValues, _ := logs[1].NewValues.Data.(map[string]interface{})
	if succeeded, _ := secondValues["succeeded"].(bool); succeeded {
		t.Fatalf("expected second audit event to record failure: %#v", logs[1].NewValues.Data)
	}
}

func TestAdminMutationAuditListsBulkChangedRecords(t *testing.T) {
	env, fixtures := setupSeed(t)
	restoreStorage := admin.SetStorageClientFactoryForTests(func(site *models.Site) storage.Client {
		return &fakeStorageClient{}
	})
	defer restoreStorage()

	folder := models.AssetFolder{SiteID: fixtures.Site.ID, Name: "Photos"}
	if err := env.DB.Create(&folder).Error; err != nil {
		t.Fatal(err)
	}
	formResponse := models.FormResponse{FormID: fixtures.Form.ID, SiteID: fixtures.Site.ID, Payload: models.JSONMap{"name": "Ada"}}
	if err := env.DB.Create(&formResponse).Error; err != nil {
		t.Fatal(err)
	}
	assetID, responseID, unknownID := fixtures.Asset.ID.String(), formResponse.ID.String(), uuid.NewString()
	responses := "/api/admin/site-1/forms/" + fixtures.Form.ID.String() + "/responses"
	for _, change := range []struct {
		method, path, action, id string
		// values are sent with the IDs and expected in the audit event.
		values map[string]any
	}{
		{http.MethodPut, "/api/admin/site-1/assets/bulk/folder", models.AuditActionUpdate, assetID, map[string]any{"folder_id": folder.ID.String()}},
		{http.MethodDelete, "/api/admin/site-1/assets/bulk", models.AuditActionDelete, assetID, nil},
		{http.MethodPut, responses + "/read", models.AuditActionUpdate, responseID, map[string]any{"read": true}},
		{http.MethodDelete, responses + "/bulk", models.AuditActionDelete, responseID, nil},
	} {
		body := map[string]any{"ids": []string{change.id, unknownID}}
		maps.Copy(body, change.values)
		result := env.Request(t, change.method, change.path, body, &fixtures.Admin)
		if result.Code != http.StatusOK {
			t.Fatalf("%s %s: %d: %s", change.method, change.path, result.Code, result.Body.String())
		}
		logs, total, err := services.NewAuditService().GetLogsFiltered(services.AuditLogFilters{
			SiteID: fixtures.Site.ID, Action: change.action, Search: change.id, Limit: 10,
		})
		if err != nil || total != 1 {
			t.Fatalf("%s: found %d events for the record: %v", change.path, total, err)
		}
		values, _ := logs[0].NewValues.Data.(map[string]interface{})
		if ids, _ := values["entity_ids"].([]interface{}); len(ids) != 1 || ids[0] != change.id {
			t.Errorf("%s: entity_ids = %v, want only %s", change.path, values["entity_ids"], change.id)
		}
		for key, want := range change.values {
			if values[key] != want {
				t.Errorf("%s: %s = %v, want %v", change.path, key, values[key], want)
			}
		}
	}
}

func TestAdminMutationAuditNamesTheUploadedAsset(t *testing.T) {
	env, fixtures := setupSeed(t)
	restoreStorage := admin.SetStorageClientFactoryForTests(func(site *models.Site) storage.Client {
		return &fakeStorageClient{}
	})
	defer restoreStorage()

	upload := env.MultipartRequest(t, http.MethodPost, "/api/admin/site-1/assets", "file", "hero.png", "image/png", testPNGBytes(), nil, &fixtures.Admin)
	if upload.Code != http.StatusCreated {
		t.Fatalf("upload asset: %d: %s", upload.Code, upload.Body.String())
	}

	var entry models.AuditLog
	if err := env.DB.Where("entity_type = ? AND action = ?", "asset", models.AuditActionCreate).First(&entry).Error; err != nil {
		t.Fatalf("load asset audit event: %v", err)
	}
	values, _ := entry.NewValues.Data.(map[string]interface{})
	if values["name"] != "hero.png" {
		t.Fatalf("expected the audit entry to name the asset: %#v", entry.NewValues.Data)
	}
}
