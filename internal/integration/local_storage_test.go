package integration

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/services/storage"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

// enableLocalStorage points the local provider at a temporary directory for
// one test and disables it again afterwards.
func enableLocalStorage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := storage.ConfigureLocal(dir, "https://cms.example.com"); err != nil {
		t.Fatalf("configure local storage: %v", err)
	}
	t.Cleanup(func() { _ = storage.ConfigureLocal("", "") })
	return dir
}

func TestLocalStorageSiteStoresAndServesAssets(t *testing.T) {
	env, fixtures := setupSeed(t)
	dir := enableLocalStorage(t)

	created := env.Request(t, http.MethodPost, "/api/admin/sites-management", map[string]any{
		"id":               "local-site",
		"name":             "Local Site",
		"storage_provider": "local",
	}, &fixtures.SuperAdmin)
	if created.Code != http.StatusCreated {
		t.Fatalf("create local site: %d %s", created.Code, created.Body.String())
	}
	var site struct {
		StorageProvider string `json:"storage_provider"`
	}
	testsupport.DecodeJSON(t, created, &site)
	if site.StorageProvider != "local" {
		t.Fatalf("storage_provider = %q, want local", site.StorageProvider)
	}

	image := testPNGBytes()
	upload := env.MultipartRequest(t, http.MethodPost, "/api/admin/local-site/assets", "file", "photo.png", "image/png", image, nil, &fixtures.SuperAdmin)
	if upload.Code != http.StatusCreated {
		t.Fatalf("upload to local site: %d %s", upload.Code, upload.Body.String())
	}
	var asset struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	testsupport.DecodeJSON(t, upload, &asset)
	wantURL := "https://cms.example.com/api/media/local-site/uploads/" + asset.ID + "/original.png"
	if asset.URL != wantURL {
		t.Fatalf("asset url = %q, want %q", asset.URL, wantURL)
	}
	stored, err := os.ReadFile(filepath.Join(dir, "local-site", "uploads", asset.ID, "original.png"))
	if err != nil || !bytes.Equal(stored, image) {
		t.Fatalf("stored file does not match the upload: %v", err)
	}

	// The media route is public: no session and no site API key.
	mediaPath := strings.TrimPrefix(asset.URL, "https://cms.example.com")
	served := env.Request(t, http.MethodGet, mediaPath, nil, nil)
	if served.Code != http.StatusOK || !bytes.Equal(served.Body.Bytes(), image) {
		t.Fatalf("serve asset: %d, %d bytes", served.Code, served.Body.Len())
	}
	if got := served.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", got)
	}
	if got := served.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}

	// Another site's path never reaches this site's files.
	foreign := env.Request(t, http.MethodGet, "/api/media/site-1/uploads/"+asset.ID+"/original.png", nil, nil)
	if foreign.Code != http.StatusNotFound {
		t.Fatalf("foreign site path: %d, want 404", foreign.Code)
	}

	deleted := env.Request(t, http.MethodDelete, "/api/admin/local-site/assets/"+asset.ID, nil, &fixtures.SuperAdmin)
	if deleted.Code != http.StatusNoContent && deleted.Code != http.StatusOK && deleted.Code != http.StatusAccepted {
		t.Fatalf("delete asset: %d %s", deleted.Code, deleted.Body.String())
	}
	gone := env.Request(t, http.MethodGet, mediaPath, nil, nil)
	if gone.Code != http.StatusNotFound {
		t.Fatalf("deleted asset is still served: %d", gone.Code)
	}
}

func TestLocalStorageIsRejectedWhenNotConfigured(t *testing.T) {
	env, fixtures := setupSeed(t)
	if err := storage.ConfigureLocal("", ""); err != nil {
		t.Fatal(err)
	}

	created := env.Request(t, http.MethodPost, "/api/admin/sites-management", map[string]any{
		"id":               "local-site",
		"name":             "Local Site",
		"storage_provider": "local",
	}, &fixtures.SuperAdmin)
	if created.Code != http.StatusBadRequest || !strings.Contains(created.Body.String(), "LOCAL_STORAGE_DIR") {
		t.Fatalf("create without local storage: %d %s, want 400 naming LOCAL_STORAGE_DIR", created.Code, created.Body.String())
	}
	var count int64
	if err := env.DB.Table("sites").Where("id = ?", "local-site").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("rejected site was created: count %d, err %v", count, err)
	}

	switched := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1", map[string]any{
		"storage_provider": "local",
	}, &fixtures.SuperAdmin)
	if switched.Code != http.StatusBadRequest || !strings.Contains(switched.Body.String(), "LOCAL_STORAGE_DIR") {
		t.Fatalf("switch without local storage: %d %s, want 400 naming LOCAL_STORAGE_DIR", switched.Code, switched.Body.String())
	}
}

// The edit form always resends the current provider. Unrelated edits to a
// local-storage site must keep working when local storage is unavailable.
func TestLocalSiteStaysEditableWhenLocalStorageIsUnavailable(t *testing.T) {
	env, fixtures := setupSeed(t)
	enableLocalStorage(t)

	created := env.Request(t, http.MethodPost, "/api/admin/sites-management", map[string]any{
		"id":               "local-site",
		"name":             "Local Site",
		"storage_provider": "local",
	}, &fixtures.SuperAdmin)
	if created.Code != http.StatusCreated {
		t.Fatalf("create local site: %d %s", created.Code, created.Body.String())
	}

	if err := storage.ConfigureLocal("", ""); err != nil {
		t.Fatal(err)
	}
	renamed := env.Request(t, http.MethodPut, "/api/admin/sites-management/local-site", map[string]any{
		"name":             "Renamed",
		"storage_provider": "local",
		"is_active":        false,
	}, &fixtures.SuperAdmin)
	if renamed.Code != http.StatusOK {
		t.Fatalf("edit local site while local storage is unavailable: %d %s", renamed.Code, renamed.Body.String())
	}
}

func TestSiteStorageProviderIsValidated(t *testing.T) {
	env, fixtures := setupSeed(t)
	enableLocalStorage(t)

	unknown := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1", map[string]any{
		"storage_provider": "ftp",
	}, &fixtures.SuperAdmin)
	if unknown.Code != http.StatusBadRequest || !strings.Contains(unknown.Body.String(), "Invalid storage provider") {
		t.Fatalf("unknown provider: %d %s, want 400", unknown.Code, unknown.Body.String())
	}

	switched := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1", map[string]any{
		"storage_provider": "local",
	}, &fixtures.SuperAdmin)
	if switched.Code != http.StatusOK {
		t.Fatalf("switch to local storage: %d %s", switched.Code, switched.Body.String())
	}
}
