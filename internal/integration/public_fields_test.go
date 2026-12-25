package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/router"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

type publicFieldsItem struct {
	DisplayTitle string         `json:"display_title"`
	Fields       map[string]any `json:"fields"`
}

func publicFieldKeys(item publicFieldsItem) []string {
	keys := make([]string, 0, len(item.Fields))
	for key := range item.Fields {
		keys = append(keys, key)
	}
	return keys
}

func TestPublicContentReturnsSelectedFields(t *testing.T) {
	env, fixtures := setupSeed(t)
	get := func(path string) *httptest.ResponseRecorder {
		return publicRequest(t, env.Router, path, fixtures.APIKeySecret, "")
	}

	var list struct {
		Data []publicFieldsItem `json:"data"`
	}
	testsupport.DecodeJSON(t, get("/api/v1/site-1/content/article?fields=excerpt,unknown"), &list)
	if len(list.Data) == 0 {
		t.Fatal("no published entries")
	}
	for _, item := range list.Data {
		if keys := publicFieldKeys(item); len(keys) != 1 || item.Fields["excerpt"] == nil {
			t.Fatalf("selected fields = %v, want excerpt", keys)
		}
		if item.DisplayTitle != "Hello World" {
			t.Fatalf("display title = %q without selecting the title field", item.DisplayTitle)
		}
	}

	var one struct {
		Data publicFieldsItem `json:"data"`
	}
	testsupport.DecodeJSON(t, get("/api/v1/site-1/content/article/hello-world?fields=title,%20featured_image&include=media"), &one)
	image, expanded := one.Data.Fields["featured_image"].(map[string]any)
	if len(one.Data.Fields) != 2 || one.Data.Fields["title"] != "Hello World" || !expanded || image["id"] != fixtures.Asset.ID.String() {
		t.Fatalf("selected fields with media = %v", one.Data.Fields)
	}

	if bad := get("/api/v1/site-1/content/article?fields=title,%27--"); bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid field key: got %d: %s", bad.Code, bad.Body.String())
	}
	tooMany := strings.TrimSuffix(strings.Repeat("f,", 101), ",")
	if bad := get("/api/v1/site-1/content/article/hello-world?fields=" + tooMany); bad.Code != http.StatusBadRequest {
		t.Fatalf("too many fields: got %d: %s", bad.Code, bad.Body.String())
	}
}

func TestGraphQLReturnsSelectedFields(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "api_default_mode", "both")

	result := graphQLRequest(t, env, `{"query":"{ some: publicContent(typeKey: \"article\", fields: [\"excerpt\"]) { items { displayTitle fields } } all: publicContentBySlug(typeKey: \"article\", slug: \"hello-world\") { fields } titles: publicContent(typeKey: \"article\") { items { displayTitle } } }"}`, fixtures.APIKeySecret)
	var payload struct {
		Data struct {
			Some struct {
				Items []struct {
					DisplayTitle string
					Fields       map[string]any
				}
			}
			All    struct{ Fields map[string]any }
			Titles struct {
				Items []struct{ DisplayTitle string }
			}
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, result, &payload)
	some := payload.Data.Some.Items
	if len(some) != 1 || len(some[0].Fields) != 1 || some[0].Fields["excerpt"] != "First article" || some[0].DisplayTitle != "Hello World" {
		t.Fatalf("selected fields = %+v: %s", some, result.Body.String())
	}
	if len(payload.Data.All.Fields) < 5 {
		t.Fatalf("all fields = %v", payload.Data.All.Fields)
	}
	if titles := payload.Data.Titles.Items; len(titles) != 1 || titles[0].DisplayTitle != "Hello World" {
		t.Fatalf("titles = %+v", titles)
	}
}

// Processes that cannot share a response cache still answer a conditional
// request without sending the body again.
func TestPublicContentRevalidatesWithoutLocalCache(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "api_default_mode", "both")
	// The cache is process-wide, so the shared router must be rebuilt on the
	// one that replaces it: invalidations reach only the newest.
	t.Cleanup(func() { env.Router = router.New(env.DB, middleware.NewCacheMiddleware()) })
	handler := router.New(env.DB, middleware.NewCacheMiddlewareWithLocalCache(false))

	const path = "/api/v1/site-1/content/article"
	first := publicRequest(t, handler, path, fixtures.APIKeySecret, "")
	etag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || etag == "" {
		t.Fatalf("first read: %d, ETag %q", first.Code, etag)
	}
	again := publicRequest(t, handler, path, fixtures.APIKeySecret, etag)
	if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Fatalf("revalidation: %d with %d bytes", again.Code, again.Body.Len())
	}
}

func TestAPIKeyUseIsRecordedOncePerMinute(t *testing.T) {
	env, fixtures := setupSeed(t)
	read := func() time.Time {
		t.Helper()
		if result := publicRequest(t, env.Router, "/api/v1/site-1/content/article", fixtures.APIKeySecret, ""); result.Code != http.StatusOK {
			t.Fatalf("public read: %d: %s", result.Code, result.Body.String())
		}
		var key models.SiteAPIKey
		if err := env.DB.First(&key, "id = ?", fixtures.APIKey.ID).Error; err != nil {
			t.Fatal(err)
		}
		if key.LastUsedAt == nil {
			t.Fatal("API key use was not recorded")
		}
		return *key.LastUsedAt
	}
	first := read()
	if second := read(); !second.Equal(first) {
		t.Fatalf("a second use within the minute was written: %s then %s", first, second)
	}
	env.DB.Model(&models.SiteAPIKey{}).Where("id = ?", fixtures.APIKey.ID).Update("last_used_at", first.Add(-2*time.Minute))
	if later := read(); later.Before(first) {
		t.Fatalf("use after a minute was not written: %s", later)
	}
}

func TestBulkMoveAssets(t *testing.T) {
	env, fixtures := setupSeed(t)
	folder := models.AssetFolder{SiteID: fixtures.Site.ID, Name: "Photos"}
	if err := env.DB.Create(&folder).Error; err != nil {
		t.Fatal(err)
	}
	ids := []string{fixtures.Asset.ID.String()}
	for index := range 2 {
		asset := fixtures.Asset
		asset.ID, asset.StorageKey = uuid.Nil, fmt.Sprintf("uploads/move-%d.png", index)
		if err := env.DB.Create(&asset).Error; err != nil {
			t.Fatal(err)
		}
		ids = append(ids, asset.ID.String())
	}
	move := func(user *models.User, body map[string]any) *httptest.ResponseRecorder {
		return env.Request(t, http.MethodPut, "/api/admin/site-1/assets/bulk/folder", body, user)
	}
	inFolder := func() (count int64) {
		env.DB.Model(&models.Asset{}).Where("folder_id = ?", folder.ID).Count(&count)
		return count
	}

	moved := move(&fixtures.Admin, map[string]any{"ids": append(ids, uuid.NewString(), "nonsense"), "folder_id": folder.ID.String()})
	if moved.Code != http.StatusOK || !strings.Contains(moved.Body.String(), `"moved":3`) || inFolder() != 3 {
		t.Fatalf("move: %d %s, %d in folder", moved.Code, moved.Body.String(), inFolder())
	}
	if back := move(&fixtures.Admin, map[string]any{"ids": ids[:1], "folder_id": nil}); back.Code != http.StatusOK || inFolder() != 2 {
		t.Fatalf("move to root: %d, %d left in folder", back.Code, inFolder())
	}
	for name, test := range map[string]struct {
		user *models.User
		body map[string]any
		want int
	}{
		"viewer":          {&fixtures.Viewer, map[string]any{"ids": ids}, http.StatusForbidden},
		"unknown folder":  {&fixtures.Admin, map[string]any{"ids": ids, "folder_id": uuid.NewString()}, http.StatusNotFound},
		"unknown assets":  {&fixtures.Admin, map[string]any{"ids": []string{uuid.NewString()}}, http.StatusNotFound},
		"no valid assets": {&fixtures.Admin, map[string]any{"ids": []string{"nonsense"}}, http.StatusBadRequest},
	} {
		if result := move(test.user, test.body); result.Code != test.want {
			t.Errorf("%s: got %d, want %d: %s", name, result.Code, test.want, result.Body.String())
		}
	}
}

func publicRequest(t *testing.T, handler http.Handler, path, apiKey, etag string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+apiKey)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	result := httptest.NewRecorder()
	handler.ServeHTTP(result, req)
	return result
}
