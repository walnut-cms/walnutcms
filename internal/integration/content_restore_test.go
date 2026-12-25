package integration

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestRestoringAVersionRestoresTheListTitleOnASingleConnectionPool(t *testing.T) {
	env, fixtures := setupSeed(t)

	memoType := services.ContentTypeInput{
		Key: "memo", Name: "Memo", TitleField: "title", SlugField: "title", WorkflowKey: "editorial_default",
		Schema: models.JSONMap{"fields": []interface{}{
			map[string]interface{}{"key": "title", "label": "Title", "type": "text", "required": true},
		}},
	}
	if response := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", memoType, &fixtures.SuperAdmin); response.Code != http.StatusCreated {
		t.Fatalf("expected memo type creation, got %d: %s", response.Code, response.Body.String())
	}

	var entry struct {
		Data struct {
			Entry struct {
				ID string `json:"id"`
			} `json:"entry"`
			DraftVersion struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	create := env.Request(t, http.MethodPost, "/api/admin/site-1/content/memo", map[string]interface{}{
		"slug":              "memo",
		"document":          map[string]interface{}{"title": "First"},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.SuperAdmin)
	if create.Code != http.StatusCreated {
		t.Fatalf("expected memo creation, got %d: %s", create.Code, create.Body.String())
	}
	testsupport.DecodeJSON(t, create, &entry)
	firstVersionID := entry.Data.DraftVersion.ID

	rename := env.Request(t, http.MethodPut, "/api/admin/site-1/content/memo/"+entry.Data.Entry.ID, map[string]interface{}{
		"base_version_id":   firstVersionID,
		"slug":              "memo",
		"document":          map[string]interface{}{"title": "Second"},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.SuperAdmin)
	if rename.Code != http.StatusOK {
		t.Fatalf("expected memo rename, got %d: %s", rename.Code, rename.Body.String())
	}

	// With one pooled connection, any query restore sends outside its own
	// transaction waits for a connection that never frees up. The deadline turns
	// that hang into an error.
	sqlDB, err := env.DB.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	previousMaxOpen := sqlDB.Stats().MaxOpenConnections
	sqlDB.SetMaxOpenConns(1)
	defer sqlDB.SetMaxOpenConns(previousMaxOpen)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := services.NewContentService(env.DB.WithContext(ctx)).RestoreVersion("site-1", "memo", entry.Data.Entry.ID, firstVersionID, fixtures.SuperAdmin.ID); err != nil {
		t.Fatalf("restore with a single-connection pool: %v", err)
	}
	sqlDB.SetMaxOpenConns(previousMaxOpen)

	var restored models.ContentEntry
	if err := env.DB.First(&restored, "id = ?", entry.Data.Entry.ID).Error; err != nil {
		t.Fatalf("load entry: %v", err)
	}
	if restored.DisplayTitle != "First" {
		t.Fatalf("expected the list title to follow the restored version, got %q", restored.DisplayTitle)
	}
}
