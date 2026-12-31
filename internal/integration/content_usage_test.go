package integration

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func usageOf(t *testing.T, env *testsupport.TestEnv, user *models.User, kind string, id uuid.UUID) services.Usage {
	t.Helper()
	rr := env.Request(t, http.MethodGet, "/api/admin/site-1/"+kind+"?ids="+id.String(), nil, user)
	if rr.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", kind, rr.Code, rr.Body.String())
	}
	var usage services.Usage
	testsupport.DecodeJSON(t, rr, &usage)
	return usage
}

func userWithRole(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures, name string, permissions ...string) models.User {
	t.Helper()
	created := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]any{"name": name, "permissions": permissions}, &fixtures.SuperAdmin)
	if created.Code != http.StatusCreated {
		t.Fatalf("create role: %d %s", created.Code, created.Body.String())
	}
	var role struct {
		Key string `json:"key"`
	}
	testsupport.DecodeJSON(t, created, &role)
	user := models.User{ID: uuid.NewString(), Email: role.Key + "@example.com", Name: name, Role: role.Key, IsVerified: true, IsApproved: true, IsActive: true}
	if err := env.DB.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Create(&models.UserSite{UserID: user.ID, SiteID: fixtures.Site.ID, Role: role.Key}).Error; err != nil {
		t.Fatal(err)
	}
	return user
}

func TestAssetUsageFollowsTheCurrentVersions(t *testing.T) {
	env, fixtures := setupSeed(t)
	id := fixtures.ArticleEntry.ID

	usage := usageOf(t, env, &fixtures.Editor, "assets/usage", fixtures.Asset.ID)
	if usage.Total != 1 || len(usage.UsedIDs) != 1 || len(usage.Entries) != 1 || usage.Entries[0].ID != id || !usage.Entries[0].IsLive || usage.Entries[0].Title != "Hello World" {
		t.Fatalf("usage = %+v", usage)
	}
	// A role that may see assets but not content learns the number only.
	librarian := userWithRole(t, env, fixtures, "Librarian", "assets:view")
	if usage := usageOf(t, env, &librarian, "assets/usage", fixtures.Asset.ID); usage.Total != 1 || len(usage.Entries) != 0 {
		t.Fatalf("usage without content:view = %+v", usage)
	}

	// Removing it from the draft leaves the live use until the next publish.
	path := "/api/admin/site-1/content/article/" + id.String()
	entryDetail(t, env.Request(t, http.MethodPost, path+"/transitions/start_revision", map[string]string{}, &fixtures.Editor), http.StatusOK)
	draft := entryDetail(t, saveDraft(t, env, &fixtures.Editor, "article", id, map[string]any{"document": articleBody("No picture")}), http.StatusOK)
	if usage := usageOf(t, env, &fixtures.Editor, "assets/usage", fixtures.Asset.ID); usage.Total != 1 || !usage.Entries[0].IsLive {
		t.Fatalf("usage while the live version shows it = %+v", usage)
	}
	publishDraft(t, env, &fixtures.Editor, "article", draft)
	if usage := usageOf(t, env, &fixtures.Editor, "assets/usage", fixtures.Asset.ID); usage.Total != 0 || len(usage.UsedIDs) != 0 {
		t.Fatalf("an old version counts as use: %+v", usage)
	}

	// An image inside rich text counts too.
	body := articleBody("Inline picture")
	body["content"] = map[string]any{"type": "doc", "content": []any{map[string]any{"type": "image", "attrs": map[string]any{
		"src": "https://cdn.example.com/uploads/" + fixtures.Asset.ID.String() + "/hero.png",
	}}}}
	createEntry(t, env, &fixtures.Editor, "article", map[string]any{"document": body})
	if usage := usageOf(t, env, &fixtures.Editor, "assets/usage", fixtures.Asset.ID); usage.Total != 1 || usage.Entries[0].IsLive {
		t.Fatalf("usage of an inline image in a draft = %+v", usage)
	}

	for _, ids := range []string{"", "nope"} {
		if rr := env.Request(t, http.MethodGet, "/api/admin/site-1/assets/usage?ids="+ids, nil, &fixtures.Editor); rr.Code != http.StatusBadRequest {
			t.Fatalf("ids=%q: %d", ids, rr.Code)
		}
	}
}

// createList makes a content type of entries that point at others, and one
// entry of it that points at target.
func createList(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures, target uuid.UUID) services.ContentEntryDetail {
	t.Helper()
	if rr := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", map[string]any{
		"key": "list", "name": "List", "is_public": true, "title_field": "title", "slug_field": "title",
		"schema": map[string]any{"fields": []any{
			map[string]any{"key": "title", "label": "Title", "type": "text", "required": true},
			map[string]any{"key": "items", "label": "Items", "type": "reference", "multiple": true},
		}},
	}, &fixtures.Admin); rr.Code != http.StatusCreated {
		t.Fatalf("create type: %d %s", rr.Code, rr.Body.String())
	}
	return createEntry(t, env, &fixtures.Editor, "list", map[string]any{"document": map[string]any{"title": "Best of", "items": []string{target.String()}}})
}

// A link names one translation, and the public API follows it to the one in
// the reader's language.
func TestAPublishedTranslationIsUsedThroughItsSiblings(t *testing.T) {
	env, fixtures, content := setupEvents(t)
	user := fixtures.Editor.ID
	english := publishEvent(t, content, user, newEvent(t, content, user, services.ContentEntryInput{Slug: new("about"), Document: models.JSONMap{"title": "About"}}))
	french, err := content.CreateTranslation("site-1", "event", english.Entry.ID.String(), user, "fr")
	if err != nil {
		t.Fatal(err)
	}
	list := createList(t, env, fixtures, english.Entry.ID)
	publishDraft(t, env, &fixtures.Editor, "list", list)

	if usage := usageOf(t, env, &fixtures.Editor, "content-usage", french.Entry.ID); usage.Total != 0 || len(usage.UsedIDs) != 0 {
		t.Fatalf("a translation no reader can see counts as used: %+v", usage)
	}
	publishEvent(t, content, user, french)
	for _, id := range []uuid.UUID{english.Entry.ID, french.Entry.ID} {
		usage := usageOf(t, env, &fixtures.Editor, "content-usage", id)
		if usage.Total != 1 || len(usage.UsedIDs) != 1 || usage.UsedIDs[0] != id || usage.Entries[0].ID != list.Entry.ID || !usage.Entries[0].IsLive {
			t.Fatalf("usage of %s = %+v", id, usage)
		}
	}
}

// A save that started first must be seen by the delete that waits for it.
func TestDeletingWaitsForASaveThatUsesTheItem(t *testing.T) {
	env, fixtures := setupSeed(t)
	cleaner := userWithRole(t, env, fixtures, "Cleaner", "content:view", "content:delete", "assets:view", "assets:delete")
	asset := fixtures.Asset
	asset.ID, asset.StorageKey, asset.Variants = uuid.New(), "uploads/unused.png", nil
	if err := env.DB.Create(&asset).Error; err != nil {
		t.Fatal(err)
	}
	version := *fixtures.ArticleEntry.PublishedVersionID
	for _, test := range []struct {
		path, code string
		link       any
	}{
		{"content/article/" + fixtures.ArchivedEntry.ID.String(), "content_in_use", &models.ContentVersionReference{ContentVersionID: version, ContentEntryID: fixtures.ArchivedEntry.ID}},
		{"assets/" + asset.ID.String(), "asset_in_use", &models.ContentVersionAsset{ContentVersionID: version, AssetID: asset.ID}},
	} {
		save := env.DB.Begin()
		defer save.Rollback()
		if err := save.Create(test.link).Error; err != nil {
			t.Fatal(err)
		}
		deleted := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			deleted <- env.Request(t, http.MethodDelete, "/api/admin/site-1/"+test.path, nil, &cleaner)
		}()
		select {
		case rr := <-deleted:
			t.Fatalf("%s did not wait for the save: %d %s", test.path, rr.Code, rr.Body.String())
		case <-time.After(300 * time.Millisecond):
		}
		if err := save.Commit().Error; err != nil {
			t.Fatal(err)
		}
		if rr := <-deleted; rr.Code != http.StatusForbidden || errorCode(t, rr) != test.code {
			t.Fatalf("%s: %d %s, want 403 %s", test.path, rr.Code, rr.Body.String(), test.code)
		}
	}
}

func TestDeletingSomethingInUseNeedsThePermission(t *testing.T) {
	env, fixtures := setupSeed(t)
	article := fixtures.ArticleEntry.ID
	list := createList(t, env, fixtures, article)
	if usage := usageOf(t, env, &fixtures.Editor, "content-usage", article); usage.Total != 1 || usage.Entries[0].ID != list.Entry.ID || usage.Entries[0].TypeName != "List" {
		t.Fatalf("entry usage = %+v", usage)
	}

	archiveEntry(t, env, &fixtures.Editor, "article", article)
	cleaner := userWithRole(t, env, fixtures, "Cleaner", "content:view", "content:delete", "assets:view", "assets:delete")
	articlePath := "/api/admin/site-1/content/article/" + article.String()
	assetPath := "/api/admin/site-1/assets/" + fixtures.Asset.ID.String()
	for _, attempt := range []struct {
		method, path, code string
		body               any
	}{
		{http.MethodDelete, articlePath, "content_in_use", nil},
		{http.MethodDelete, assetPath, "asset_in_use", nil},
		{http.MethodDelete, "/api/admin/site-1/assets/bulk", "asset_in_use", map[string]any{"ids": []string{fixtures.Asset.ID.String()}}},
	} {
		rr := env.Request(t, attempt.method, attempt.path, attempt.body, &cleaner)
		if rr.Code != http.StatusForbidden || errorCode(t, rr) != attempt.code {
			t.Fatalf("%s: %d %s, want 403 %s", attempt.path, rr.Code, rr.Body.String(), attempt.code)
		}
	}
	// What nothing uses is theirs to delete.
	archiveEntry(t, env, &fixtures.Editor, "list", list.Entry.ID)
	if rr := env.Request(t, http.MethodDelete, "/api/admin/site-1/content/list/"+list.Entry.ID.String(), nil, &cleaner); rr.Code != http.StatusNoContent {
		t.Fatalf("delete an unused entry: %d %s", rr.Code, rr.Body.String())
	}
	if rr := env.Request(t, http.MethodDelete, articlePath, nil, &cleaner); rr.Code != http.StatusNoContent {
		t.Fatalf("delete an entry nothing points at any more: %d %s", rr.Code, rr.Body.String())
	}
}

func TestAdminsMayDeleteWhatIsInUse(t *testing.T) {
	env, fixtures := setupSeed(t)
	// Admins and super admins hold the permission from the start, so the
	// dashboard only warns them.
	rr := env.Request(t, http.MethodDelete, "/api/admin/site-1/assets/"+fixtures.Asset.ID.String(), nil, &fixtures.Admin)
	if rr.Code != http.StatusNoContent && rr.Code != http.StatusAccepted {
		t.Fatalf("admin deletes an asset in use: %d %s", rr.Code, rr.Body.String())
	}
}
