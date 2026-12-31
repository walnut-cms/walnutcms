package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

type publishedItem struct {
	ID          string                 `json:"id"`
	Slug        string                 `json:"slug"`
	PublishedAt *time.Time             `json:"published_at"`
	Author      *services.PublicAuthor `json:"author"`
	Fields      map[string]any         `json:"fields"`
}

func entryDetail(t *testing.T, rr *httptest.ResponseRecorder, status int) services.ContentEntryDetail {
	t.Helper()
	if rr.Code != status {
		t.Fatalf("status %d, want %d: %s", rr.Code, status, rr.Body.String())
	}
	var detail services.ContentEntryDetail
	testsupport.DecodeJSON(t, rr, &detail)
	return detail
}

func saveDraft(t *testing.T, env *testsupport.TestEnv, user *models.User, typeKey string, entryID uuid.UUID, changes map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	path := "/api/admin/site-1/content/" + typeKey + "/" + entryID.String()
	current := entryDetail(t, env.Request(t, http.MethodGet, path, nil, user), http.StatusOK)
	body := map[string]any{
		"slug": current.Entry.Slug, "document": current.DraftVersion.Document, "base_version_id": current.DraftVersion.ID,
	}
	for key, value := range changes {
		body[key] = value
	}
	return env.Request(t, http.MethodPut, path, body, user)
}

func publishDraft(t *testing.T, env *testsupport.TestEnv, user *models.User, typeKey string, draft services.ContentEntryDetail) services.ContentEntryDetail {
	t.Helper()
	return entryDetail(t, env.Request(t, http.MethodPost,
		"/api/admin/site-1/content/"+typeKey+"/"+draft.Entry.ID.String()+"/transitions/publish_from_draft",
		map[string]any{"base_version_id": draft.DraftVersion.ID}, user), http.StatusOK)
}

// republish revises a live entry, saves the changes, and publishes them.
func republish(t *testing.T, env *testsupport.TestEnv, user *models.User, typeKey string, entryID uuid.UUID, changes map[string]any) services.ContentEntryDetail {
	t.Helper()
	path := "/api/admin/site-1/content/" + typeKey + "/" + entryID.String()
	entryDetail(t, env.Request(t, http.MethodPost, path+"/transitions/start_revision", map[string]string{}, user), http.StatusOK)
	return publishDraft(t, env, user, typeKey, entryDetail(t, saveDraft(t, env, user, typeKey, entryID, changes), http.StatusOK))
}

func archiveEntry(t *testing.T, env *testsupport.TestEnv, user *models.User, typeKey string, entryID uuid.UUID) {
	t.Helper()
	rr := env.Request(t, http.MethodPost, "/api/admin/site-1/content/"+typeKey+"/"+entryID.String()+"/archive", map[string]string{}, user)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("archive: %d %s", rr.Code, rr.Body.String())
	}
}

func createEntry(t *testing.T, env *testsupport.TestEnv, user *models.User, typeKey string, input map[string]any) services.ContentEntryDetail {
	t.Helper()
	return entryDetail(t, env.Request(t, http.MethodPost, "/api/admin/site-1/content/"+typeKey, input, user), http.StatusCreated)
}

func readItem(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures, path string) publishedItem {
	t.Helper()
	rr := publicGet(t, env, "/api/v1/site-1/"+path, fixtures.APIKeySecret, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", path, rr.Code, rr.Body.String())
	}
	var item publishedItem
	testsupport.DecodeJSON(t, rr, &item)
	return item
}

func queryGraphQL(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures, query string, target any) {
	t.Helper()
	testsupport.SetSetting(t, "api_default_mode", "both")
	body, err := json.Marshal(map[string]string{"query": query})
	if err != nil {
		t.Fatal(err)
	}
	rr := graphQLRequest(t, env, string(body), fixtures.APIKeySecret)
	var result struct {
		Data   json.RawMessage `json:"data"`
		Errors []any           `json:"errors"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &result); err != nil || len(result.Errors) > 0 {
		t.Fatalf("graphql: %v %s", err, rr.Body.String())
	}
	if err := json.Unmarshal(result.Data, target); err != nil {
		t.Fatal(err)
	}
}

func articleBody(title string) map[string]any {
	return map[string]any{"title": title, "content": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph"}}}}
}

func TestPublishingAgainKeepsThePublicDate(t *testing.T) {
	env, fixtures := setupSeed(t)
	id := fixtures.ArticleEntry.ID
	first := *fixtures.ArticleEntry.PublishedAt

	again := republish(t, env, &fixtures.Editor, "article", id, nil).Entry
	if !again.PublishedAt.Equal(first) || !again.FirstPublishedAt.Equal(first) || !again.LastPublishedAt.After(first) {
		t.Fatalf("published %v, first %v, last %v; want the first publish at %v kept", again.PublishedAt, again.FirstPublishedAt, again.LastPublishedAt, first)
	}

	// A date set by hand shows once it is published, and not before.
	byHand := time.Date(2020, 2, 3, 0, 0, 0, 0, time.UTC)
	path := "/api/admin/site-1/content/article/" + id.String()
	entryDetail(t, env.Request(t, http.MethodPost, path+"/transitions/start_revision", map[string]string{}, &fixtures.Editor), http.StatusOK)
	draft := entryDetail(t, saveDraft(t, env, &fixtures.Editor, "article", id, map[string]any{"published_at": byHand}), http.StatusOK)
	if item := readItem(t, env, fixtures, "content/article/hello-world"); !item.PublishedAt.Equal(first) {
		t.Fatalf("a draft changed the live date to %v", item.PublishedAt)
	}
	publishDraft(t, env, &fixtures.Editor, "article", draft)
	if item := readItem(t, env, fixtures, "content/article/hello-world"); !item.PublishedAt.Equal(byHand) {
		t.Fatalf("public date = %v, want %v", item.PublishedAt, byHand)
	}
	// Saving without the field keeps the date; null goes back to the real one.
	if kept := republish(t, env, &fixtures.Editor, "article", id, nil).Entry; !kept.PublishedAt.Equal(byHand) {
		t.Fatalf("public date = %v, want it kept at %v", kept.PublishedAt, byHand)
	}
	if cleared := republish(t, env, &fixtures.Editor, "article", id, map[string]any{"published_at": nil}).Entry; !cleared.PublishedAt.Equal(first) {
		t.Fatalf("public date = %v, want the first publish %v", cleared.PublishedAt, first)
	}

	entryDetail(t, env.Request(t, http.MethodPost, path+"/transitions/start_revision", map[string]string{}, &fixtures.Editor), http.StatusOK)
	if rr := saveDraft(t, env, &fixtures.Editor, "article", id, map[string]any{"published_at": time.Now().Add(time.Hour)}); rr.Code != http.StatusBadRequest || errorCode(t, rr) != services.ErrCodeInvalidPublishedAt {
		t.Fatalf("a future date: %d %s", rr.Code, rr.Body.String())
	}
}

func TestScheduledRepublishKeepsThePublicDate(t *testing.T) {
	env, fixtures := setupSeed(t)
	id := fixtures.ArticleEntry.ID
	first := *fixtures.ArticleEntry.PublishedAt
	path := "/api/admin/site-1/content/article/" + id.String()
	entryDetail(t, env.Request(t, http.MethodPost, path+"/transitions/start_revision", map[string]string{}, &fixtures.Editor), http.StatusOK)
	draft := entryDetail(t, saveDraft(t, env, &fixtures.Editor, "article", id, map[string]any{"slug": "hello-later"}), http.StatusOK)
	entryDetail(t, env.Request(t, http.MethodPost, path+"/transitions/schedule_from_draft", map[string]any{
		"base_version_id": draft.DraftVersion.ID, "scheduled_at": time.Now().Add(time.Hour),
	}, &fixtures.Editor), http.StatusOK)
	due := time.Now().Add(-time.Minute)
	if err := env.DB.Model(&models.ContentEntry{}).Where("id = ?", id).Update("scheduled_at", due).Error; err != nil {
		t.Fatal(err)
	}
	if err := services.NewContentService(env.DB).PublishScheduledEntries(); err != nil {
		t.Fatalf("publish due entries: %v", err)
	}
	var entry models.ContentEntry
	if err := env.DB.First(&entry, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if entry.CurrentStageKey != "published" || !entry.PublishedAt.Equal(first) || !entry.LastPublishedAt.After(first) {
		t.Fatalf("stage %s, published %v, last %v", entry.CurrentStageKey, entry.PublishedAt, entry.LastPublishedAt)
	}
	// The scheduler keeps the old link alive, like a publish by hand.
	if item := readItem(t, env, fixtures, "content/article/hello-world"); item.Slug != "hello-later" {
		t.Fatalf("old slug answered with %q", item.Slug)
	}
}

func TestOldSlugStillFindsTheEntry(t *testing.T) {
	env, fixtures := setupSeed(t)
	id := fixtures.ArticleEntry.ID
	republish(t, env, &fixtures.Editor, "article", id, map[string]any{"slug": "second"})
	republish(t, env, &fixtures.Editor, "article", id, map[string]any{"slug": "third"})
	for _, slug := range []string{"hello-world", "second", "third"} {
		if item := readItem(t, env, fixtures, "content/article/"+slug); item.ID != id.String() || item.Slug != "third" {
			t.Fatalf("%s answered with %+v", slug, item)
		}
		var result struct {
			PublicContentBySlug publishedItem `json:"publicContentBySlug"`
		}
		queryGraphQL(t, env, fixtures, fmt.Sprintf(`{ publicContentBySlug(typeKey:"article", slug:%q) { id slug } }`, slug), &result)
		if result.PublicContentBySlug.ID != id.String() || result.PublicContentBySlug.Slug != "third" {
			t.Fatalf("graphql %s answered with %+v", slug, result.PublicContentBySlug)
		}
	}

	// An entry that takes the old slug wins it.
	taken := publishDraft(t, env, &fixtures.Editor, "article", createEntry(t, env, &fixtures.Editor, "article", map[string]any{
		"slug": "hello-world", "document": articleBody("New owner"),
	}))
	if taken.Entry.Slug != "hello-world" {
		t.Fatalf("the old slug must be free to reuse, got %q", taken.Entry.Slug)
	}
	if item := readItem(t, env, fixtures, "content/article/hello-world"); item.ID != taken.Entry.ID.String() {
		t.Fatalf("hello-world answered with %+v, want the new entry", item)
	}

	// An archived entry is not reachable through an old slug either.
	archiveEntry(t, env, &fixtures.Editor, "article", id)
	if rr := publicGet(t, env, "/api/v1/site-1/content/article/second", fixtures.APIKeySecret, ""); rr.Code != http.StatusNotFound {
		t.Fatalf("old slug of an archived entry: %d", rr.Code)
	}
}

func TestUpdateWithoutASlugKeepsTheCurrentOne(t *testing.T) {
	env, fixtures := setupSeed(t)
	user := &fixtures.Editor
	entry := createEntry(t, env, user, "article", map[string]any{"slug": "v2-launch", "document": articleBody("Version 2")})
	path := "/api/admin/site-1/content/article/" + entry.Entry.ID.String()

	for _, step := range []struct {
		name string
		body map[string]any
		want string
	}{
		{"left out", map[string]any{}, "v2-launch"},
		{"set", map[string]any{"slug": "launch"}, "launch"},
		{"left out again", map[string]any{}, "launch"},
		{"null", map[string]any{"slug": nil}, "launch"},
		{"empty", map[string]any{"slug": ""}, "we-are-launching"},
	} {
		step.body["document"] = articleBody("We are launching")
		step.body["base_version_id"] = entry.DraftVersion.ID
		entry = entryDetail(t, env.Request(t, http.MethodPut, path, step.body, user), http.StatusOK)
		if entry.Entry.Slug != step.want {
			t.Fatalf("slug %s: got %q, want %q", step.name, entry.Entry.Slug, step.want)
		}
	}
}

func TestUpdateWithoutATaxonomyKeepsItsTerms(t *testing.T) {
	env, fixtures := setupSeed(t)
	user := &fixtures.Editor
	category, secondary, tag := fixtures.CategoryTerm.ID.String(), fixtures.SecondaryTerm.ID.String(), fixtures.TagTerm.ID.String()
	entry := createEntry(t, env, user, "article", map[string]any{
		"document": articleBody("Launch"), "taxonomy_term_ids": map[string]any{"categories": []string{category}, "tags": []string{tag}},
	})
	path := "/api/admin/site-1/content/article/" + entry.Entry.ID.String()

	for _, step := range []struct {
		name       string
		body       map[string]any
		categories []string
		tags       []string
	}{
		{"all left out", map[string]any{}, []string{category}, []string{tag}},
		{"null", map[string]any{"taxonomy_term_ids": nil}, []string{category}, []string{tag}},
		{"tags null", map[string]any{"taxonomy_term_ids": map[string]any{"tags": nil}}, []string{category}, []string{tag}},
		{"empty object", map[string]any{"taxonomy_term_ids": map[string]any{}}, []string{category}, []string{tag}},
		{"tags left out", map[string]any{"taxonomy_term_ids": map[string]any{"categories": []string{secondary}}}, []string{secondary}, []string{tag}},
		{"tags empty", map[string]any{"taxonomy_term_ids": map[string]any{"tags": []string{}}}, []string{secondary}, nil},
	} {
		step.body["document"] = articleBody("Launch")
		step.body["base_version_id"] = entry.DraftVersion.ID
		entry = entryDetail(t, env.Request(t, http.MethodPut, path, step.body, user), http.StatusOK)
		for key, want := range map[string][]string{"categories": step.categories, "tags": step.tags} {
			var got []string
			for _, term := range entry.DraftTaxonomies[key] {
				got = append(got, term.ID.String())
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: %s = %v, want %v", step.name, key, got, want)
			}
		}
	}
}

func TestKeptTermsAfterTheTaxonomyRulesChange(t *testing.T) {
	env, fixtures := setupSeed(t)
	user := &fixtures.Editor
	terms := []string{fixtures.SecondaryTerm.ID.String(), fixtures.CategoryTerm.ID.String()}
	save := func(entry, base services.ContentEntryDetail, changes map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		body := map[string]any{"document": articleBody("Launch"), "base_version_id": base.DraftVersion.ID}
		for key, value := range changes {
			body[key] = value
		}
		return env.Request(t, http.MethodPut, "/api/admin/site-1/content/article/"+entry.Entry.ID.String(), body, user)
	}
	wantError := func(name string, rr *httptest.ResponseRecorder, status int, text string) {
		t.Helper()
		if rr.Code != status || !strings.Contains(rr.Body.String(), text) {
			t.Errorf("%s: got %d %s, want %d with %q", name, rr.Code, rr.Body.String(), status, text)
		}
	}
	setRule := func(column string, value bool) {
		t.Helper()
		if err := env.DB.Model(&models.ContentTypeTaxonomy{}).
			Where("content_type_id = ? AND taxonomy_definition_id = ?", fixtures.ArticleEntry.ContentTypeID, fixtures.CategoryTerm.TaxonomyDefinitionID).
			Update(column, value).Error; err != nil {
			t.Fatal(err)
		}
	}

	// The last two saves leave each entry with an outdated first version.
	taggedFirst := createEntry(t, env, user, "article", map[string]any{
		"document": articleBody("Launch"), "taxonomy_term_ids": map[string]any{"categories": terms},
	})
	bareFirst := createEntry(t, env, user, "article", map[string]any{"document": articleBody("Bare")})
	tagged := entryDetail(t, save(taggedFirst, taggedFirst, nil), http.StatusOK)
	bare := entryDetail(t, save(bareFirst, bareFirst, nil), http.StatusOK)

	setRule("is_multiple", false)
	wantError("stale save, now single-choice", save(tagged, taggedFirst, nil), http.StatusConflict, "content_version_conflict")
	wantError("sending two terms", save(tagged, tagged, map[string]any{"taxonomy_term_ids": map[string]any{"categories": terms}}), http.StatusBadRequest, "only accepts one term")
	if rr := save(tagged, tagged, nil); rr.Code != http.StatusOK {
		t.Errorf("save that leaves out the single-choice taxonomy: %d %s", rr.Code, rr.Body.String())
	} else {
		tagged = entryDetail(t, rr, http.StatusOK)
	}
	if got := fmt.Sprint(tagged.DraftVersion.TaxonomySnapshot["categories"]); got != fmt.Sprint(terms) {
		t.Errorf("kept categories = %s, want %v in the same order", got, terms)
	}

	setRule("is_required", true)
	wantError("stale save, now required", save(bare, bareFirst, nil), http.StatusConflict, "content_version_conflict")
	wantError("nothing to keep for a required taxonomy", save(bare, bare, nil), http.StatusBadRequest, "requires at least one term")
	wantError("clearing a required taxonomy", save(tagged, tagged, map[string]any{"taxonomy_term_ids": map[string]any{"categories": []string{}}}), http.StatusBadRequest, "requires at least one term")
	if rr := save(tagged, tagged, nil); rr.Code != http.StatusOK {
		t.Errorf("save that keeps the required terms: %d %s", rr.Code, rr.Body.String())
	}
}

func TestSingleTypeHoldsOneEntry(t *testing.T) {
	env, fixtures := setupSeed(t)
	created := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", map[string]any{
		"key": "home", "name": "Home page", "is_public": true, "is_single": true, "title_field": "title", "slug_field": "title",
		"schema": map[string]any{"fields": []any{map[string]any{"key": "title", "label": "Title", "type": "text", "required": true}}},
	}, &fixtures.Admin)
	if created.Code != http.StatusCreated {
		t.Fatalf("create type: %d %s", created.Code, created.Body.String())
	}
	if rr := publicGet(t, env, "/api/v1/site-1/single/home", fixtures.APIKeySecret, ""); rr.Code != http.StatusNotFound {
		t.Fatalf("a single without an entry: %d", rr.Code)
	}

	// Two people open the empty page at once: one entry is made.
	codes := make([]int, 4)
	bodies := make([]*httptest.ResponseRecorder, len(codes))
	var wait sync.WaitGroup
	for i := range codes {
		wait.Add(1)
		go func() {
			defer wait.Done()
			bodies[i] = env.Request(t, http.MethodPost, "/api/admin/site-1/content/home", map[string]any{"document": map[string]any{"title": "Welcome"}}, &fixtures.Editor)
			codes[i] = bodies[i].Code
		}()
	}
	wait.Wait()
	var entry services.ContentEntryDetail
	made := 0
	for i, code := range codes {
		switch code {
		case http.StatusCreated:
			made++
			entry = entryDetail(t, bodies[i], http.StatusCreated)
		case http.StatusConflict:
			if errorCode(t, bodies[i]) != services.ErrCodeSingleEntryExists {
				t.Fatalf("conflict: %s", bodies[i].Body.String())
			}
		default:
			t.Fatalf("create = %d %s", code, bodies[i].Body.String())
		}
	}
	if made != 1 {
		t.Fatalf("%d entries were created, want 1", made)
	}

	publishDraft(t, env, &fixtures.Editor, "home", entry)
	if item := readItem(t, env, fixtures, "single/home"); item.ID != entry.Entry.ID.String() || item.Fields["title"] != "Welcome" {
		t.Fatalf("single = %+v", item)
	}
	var result struct {
		PublicSingle publishedItem `json:"publicSingle"`
	}
	queryGraphQL(t, env, fixtures, `{ publicSingle(typeKey:"home") { id slug } }`, &result)
	if result.PublicSingle.ID != entry.Entry.ID.String() {
		t.Fatalf("graphql single = %+v", result.PublicSingle)
	}
	// A type with many entries has no single answer.
	if rr := publicGet(t, env, "/api/v1/site-1/single/article", fixtures.APIKeySecret, ""); rr.Code != http.StatusNotFound {
		t.Fatalf("single/article: %d", rr.Code)
	}

	// An archived page still holds its place, so restoring it cannot clash.
	archiveEntry(t, env, &fixtures.Editor, "home", entry.Entry.ID)
	if rr := env.Request(t, http.MethodPost, "/api/admin/site-1/content/home", map[string]any{"document": map[string]any{"title": "Other"}}, &fixtures.Editor); rr.Code != http.StatusConflict {
		t.Fatalf("a second entry beside an archived one: %d", rr.Code)
	}
	if rr := env.Request(t, http.MethodDelete, "/api/admin/site-1/content/home/"+entry.Entry.ID.String(), nil, &fixtures.Admin); rr.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rr.Code)
	}
	createEntry(t, env, &fixtures.Editor, "home", map[string]any{"document": map[string]any{"title": "Fresh"}})
}

func TestTypeWithManyEntriesCannotBecomeSingle(t *testing.T) {
	env, fixtures := setupSeed(t)
	schema := map[string]any{"fields": []any{map[string]any{"key": "title", "label": "Title", "type": "text", "required": true}}}
	body := map[string]any{"key": "page", "name": "Page", "is_public": true, "title_field": "title", "slug_field": "title", "schema": schema}
	if rr := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", body, &fixtures.Admin); rr.Code != http.StatusCreated {
		t.Fatalf("create type: %d %s", rr.Code, rr.Body.String())
	}
	one := createEntry(t, env, &fixtures.Editor, "page", map[string]any{"document": map[string]any{"title": "One"}})
	createEntry(t, env, &fixtures.Editor, "page", map[string]any{"document": map[string]any{"title": "Two"}})
	body["is_single"] = true
	if rr := env.Request(t, http.MethodPut, "/api/admin/site-1/content-types/page", body, &fixtures.Admin); rr.Code != http.StatusConflict || errorCode(t, rr) != services.ErrCodeTooManyForSingle {
		t.Fatalf("make single with two entries: %d %s", rr.Code, rr.Body.String())
	}
	archiveEntry(t, env, &fixtures.Editor, "page", one.Entry.ID)
	if rr := env.Request(t, http.MethodDelete, "/api/admin/site-1/content/page/"+one.Entry.ID.String(), nil, &fixtures.Admin); rr.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rr.Code)
	}
	if rr := env.Request(t, http.MethodPut, "/api/admin/site-1/content-types/page", body, &fixtures.Admin); rr.Code != http.StatusOK {
		t.Fatalf("make single with one entry: %d %s", rr.Code, rr.Body.String())
	}
	if rr := env.Request(t, http.MethodPost, "/api/admin/site-1/content/page", map[string]any{"document": map[string]any{"title": "Three"}}, &fixtures.Editor); rr.Code != http.StatusConflict {
		t.Fatalf("a second entry of a type that became single: %d", rr.Code)
	}
	body["is_single"] = false
	if rr := env.Request(t, http.MethodPut, "/api/admin/site-1/content-types/page", body, &fixtures.Admin); rr.Code != http.StatusOK {
		t.Fatalf("make it hold many: %d %s", rr.Code, rr.Body.String())
	}
	createEntry(t, env, &fixtures.Editor, "page", map[string]any{"document": map[string]any{"title": "Three"}})
}

func TestBylines(t *testing.T) {
	env, fixtures := setupSeed(t)
	id := fixtures.ArticleEntry.ID
	const path = "content/article/hello-world?include=author"
	profile := func(body map[string]any) *httptest.ResponseRecorder {
		return env.Request(t, http.MethodPatch, "/api/auth/me/profile", body, &fixtures.Author)
	}

	if rr := profile(map[string]any{"avatar_url": "javascript:alert(1)"}); rr.Code != http.StatusBadRequest {
		t.Fatalf("a script as the picture: %d", rr.Code)
	}
	if rr := profile(map[string]any{"name": "Ada Writer", "avatar_url": "https://cdn.example.com/ada.png", "bio": "Writes."}); rr.Code != http.StatusOK {
		t.Fatalf("save profile: %d %s", rr.Code, rr.Body.String())
	}
	item := readItem(t, env, fixtures, path)
	if want := (services.PublicAuthor{ID: fixtures.Author.ID, Name: "Ada Writer", AvatarURL: "https://cdn.example.com/ada.png", Bio: "Writes."}); item.Author == nil || *item.Author != want {
		t.Fatalf("byline = %+v, want %+v", item.Author, want)
	}
	if rr := publicGet(t, env, "/api/v1/site-1/"+path, fixtures.APIKeySecret, ""); strings.Contains(rr.Body.String(), fixtures.Author.Email) {
		t.Fatal("the public byline leaks the email address")
	}
	if item := readItem(t, env, fixtures, "content/article/hello-world"); item.Author != nil {
		t.Fatal("the byline must be asked for")
	}
	// The cached response follows a profile change.
	if rr := profile(map[string]any{"bio": "Edits."}); rr.Code != http.StatusOK {
		t.Fatalf("save profile: %d", rr.Code)
	}
	if item := readItem(t, env, fixtures, path); item.Author == nil || item.Author.Bio != "Edits." || item.Author.Name != "Ada Writer" {
		t.Fatalf("byline after a profile change = %+v", item.Author)
	}

	// Hand the entry to someone else, then hide the author.
	changed := republish(t, env, &fixtures.Editor, "article", id, map[string]any{"author_id": fixtures.Editor.ID})
	if changed.Author == nil || changed.Author.ID != fixtures.Editor.ID || *changed.Entry.CreatedBy != fixtures.Author.ID {
		t.Fatalf("author = %+v, created by %v", changed.Author, changed.Entry.CreatedBy)
	}
	if item := readItem(t, env, fixtures, path); item.Author == nil || item.Author.ID != fixtures.Editor.ID {
		t.Fatalf("byline = %+v, want the editor", item.Author)
	}
	republish(t, env, &fixtures.Editor, "article", id, map[string]any{"show_author": false})
	if item := readItem(t, env, fixtures, path); item.Author != nil {
		t.Fatalf("hidden author shown: %+v", item.Author)
	}
	republish(t, env, &fixtures.Editor, "article", id, map[string]any{"show_author": true})
	var result struct {
		PublicContentBySlug struct {
			Author *struct {
				Name string `json:"name"`
			} `json:"author"`
		} `json:"publicContentBySlug"`
	}
	queryGraphQL(t, env, fixtures, `{ publicContentBySlug(typeKey:"article", slug:"hello-world") { author { name } } }`, &result)
	if result.PublicContentBySlug.Author == nil || result.PublicContentBySlug.Author.Name != fixtures.Editor.Name {
		t.Fatalf("graphql byline = %+v", result.PublicContentBySlug.Author)
	}

	// Turning bylines off for the type hides them all.
	if rr := env.Request(t, http.MethodPatch, "/api/admin/site-1/content-types/article/settings", map[string]any{"bylines_enabled": false}, &fixtures.Admin); rr.Code != http.StatusOK {
		t.Fatalf("turn bylines off: %d %s", rr.Code, rr.Body.String())
	}
	if item := readItem(t, env, fixtures, path); item.Author != nil {
		t.Fatalf("byline of a type without bylines: %+v", item.Author)
	}

	// Only people with access to the site can be picked, and picking does not
	// reveal addresses.
	entryDetail(t, env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+id.String()+"/transitions/start_revision", map[string]string{}, &fixtures.Editor), http.StatusOK)
	if rr := saveDraft(t, env, &fixtures.Editor, "article", id, map[string]any{"author_id": fixtures.DisabledUser.ID}); rr.Code != http.StatusBadRequest || errorCode(t, rr) != services.ErrCodeAuthorNotFound {
		t.Fatalf("a disabled author: %d %s", rr.Code, rr.Body.String())
	}
	authors := env.Request(t, http.MethodGet, "/api/admin/site-1/authors?search=ada", nil, &fixtures.Author)
	var options []services.AuthorOption
	testsupport.DecodeJSON(t, authors, &options)
	if len(options) != 1 || options[0].ID != fixtures.Author.ID || strings.Contains(authors.Body.String(), "@example.com") {
		t.Fatalf("authors = %s", authors.Body.String())
	}
}

func TestVersionsCarryTheirAuthorAndDate(t *testing.T) {
	env, fixtures := setupSeed(t)
	id := fixtures.ArticleEntry.ID
	path := "/api/admin/site-1/content/article/" + id.String()
	original := *fixtures.ArticleEntry.PublishedVersionID
	changed := republish(t, env, &fixtures.Editor, "article", id, map[string]any{
		"author_id": fixtures.Editor.ID, "show_author": false, "published_at": "2020-02-03T00:00:00Z",
	})

	var comparison services.VersionComparison
	testsupport.DecodeJSON(t, env.Request(t, http.MethodGet, fmt.Sprintf("%s/versions/compare?base_version_id=%s&target_version_id=%s", path, original, changed.PublishedVersion.ID), nil, &fixtures.Editor), &comparison)
	if strings.Join(comparison.ChangedSettings, " ") != "author show_author published_at" || len(comparison.ChangedFieldKeys) != 0 {
		t.Fatalf("comparison = %v, fields %v", comparison.ChangedSettings, comparison.ChangedFieldKeys)
	}

	entryDetail(t, env.Request(t, http.MethodPost, path+"/transitions/start_revision", map[string]string{}, &fixtures.Editor), http.StatusOK)
	restored := entryDetail(t, env.Request(t, http.MethodPost, path+"/versions/"+original.String()+"/restore", map[string]string{}, &fixtures.Editor), http.StatusOK)
	version := restored.DraftVersion
	if version.AuthorID == nil || *version.AuthorID != fixtures.Author.ID || !version.ShowAuthor || version.PublishedAt != nil || restored.Author.ID != fixtures.Author.ID {
		t.Fatalf("restored version = %+v, author %+v", version, restored.Author)
	}
}
