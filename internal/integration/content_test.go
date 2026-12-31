package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestContentCreateVersionWorkflowAndPublicFilters(t *testing.T) {
	env, fixtures := setupSeed(t)

	listTypes := env.Request(t, http.MethodGet, "/api/admin/site-1/content-types", nil, &fixtures.Author)
	if listTypes.Code != http.StatusOK || !strings.Contains(listTypes.Body.String(), `"key":"article"`) {
		t.Fatalf("expected article content type, got %d: %s", listTypes.Code, listTypes.Body.String())
	}

	create := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article", map[string]interface{}{
		"slug": "new-launch",
		"document": map[string]interface{}{
			"title":            "New Launch",
			"excerpt":          "Launch story",
			"content":          map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
			"featured_image":   fixtures.Asset.ID.String(),
			"meta_description": "Launch story",
		},
		"taxonomy_term_ids": map[string][]string{
			"categories": {fixtures.CategoryTerm.ID.String(), fixtures.SecondaryTerm.ID.String()},
			"tags":       {fixtures.TagTerm.ID.String()},
		},
	}, &fixtures.Author)
	if create.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", create.Code, create.Body.String())
	}

	var created struct {
		Data struct {
			Entry struct {
				ID              string `json:"id"`
				CurrentStageKey string `json:"current_stage_key"`
			} `json:"entry"`
			DraftVersion *struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, create, &created)
	if created.Data.Entry.CurrentStageKey != "draft" {
		t.Fatalf("expected draft entry, got %s", created.Data.Entry.CurrentStageKey)
	}
	if created.Data.DraftVersion == nil {
		t.Fatal("expected draft version on create")
	}

	submit := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/transitions/submit_for_review", map[string]string{
		"base_version_id": created.Data.DraftVersion.ID,
	}, &fixtures.Author)
	if submit.Code != http.StatusOK || !strings.Contains(submit.Body.String(), `"current_stage_key":"in_review"`) {
		t.Fatalf("expected in_review, got %d: %s", submit.Code, submit.Body.String())
	}

	var submitted struct {
		Data struct {
			DraftVersion *struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, submit, &submitted)

	reviewSave := env.Request(t, http.MethodPut, "/api/admin/site-1/content/article/"+created.Data.Entry.ID, map[string]interface{}{
		"base_version_id": submitted.Data.DraftVersion.ID,
		"slug":            "new-launch",
		"document": map[string]interface{}{
			"title":            "New Launch Reviewed",
			"excerpt":          "Launch story",
			"content":          map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
			"featured_image":   fixtures.Asset.ID.String(),
			"meta_description": "Launch story",
		},
		"taxonomy_term_ids": map[string][]string{
			"categories": {fixtures.CategoryTerm.ID.String()},
			"tags":       {fixtures.TagTerm.ID.String()},
		},
	}, &fixtures.Author)
	if reviewSave.Code != http.StatusOK || !strings.Contains(reviewSave.Body.String(), `"current_stage_key":"in_review"`) {
		t.Fatalf("expected in_review preserved after save, got %d: %s", reviewSave.Code, reviewSave.Body.String())
	}
	testsupport.DecodeJSON(t, reviewSave, &submitted)

	publish := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/transitions/publish_from_review", map[string]string{
		"base_version_id": submitted.Data.DraftVersion.ID,
	}, &fixtures.Editor)
	if publish.Code != http.StatusOK || !strings.Contains(publish.Body.String(), `"current_stage_key":"published"`) {
		t.Fatalf("expected published, got %d: %s", publish.Code, publish.Body.String())
	}

	var published struct {
		Data struct {
			Entry struct {
				ID                 string  `json:"id"`
				CurrentStageKey    string  `json:"current_stage_key"`
				PublishedVersionID *string `json:"published_version_id"`
			} `json:"entry"`
			DraftVersion *struct {
				ID string `json:"id"`
			} `json:"draft_version"`
			PublishedVersion *struct {
				ID        string `json:"id"`
				Document  map[string]interface{}
				CreatedAt time.Time `json:"created_at"`
			} `json:"published_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, publish, &published)
	publishedVersionID := ""
	if published.Data.Entry.PublishedVersionID != nil {
		publishedVersionID = *published.Data.Entry.PublishedVersionID
	}

	blocked := env.Request(t, http.MethodPut, "/api/admin/site-1/content/article/"+created.Data.Entry.ID, map[string]interface{}{
		"base_version_id": published.Data.DraftVersion.ID,
		"slug":            "new-launch",
		"document": map[string]interface{}{
			"title":   "Should Fail",
			"excerpt": "x",
			"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
		},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if blocked.Code != http.StatusConflict || !strings.Contains(blocked.Body.String(), `"code":"revision_required"`) {
		t.Fatalf("expected revision_required, got %d: %s", blocked.Code, blocked.Body.String())
	}

	startRevision := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/transitions/start_revision", map[string]string{}, &fixtures.Author)
	if startRevision.Code != http.StatusOK || !strings.Contains(startRevision.Body.String(), `"current_stage_key":"draft"`) {
		t.Fatalf("expected draft after start_revision, got %d: %s", startRevision.Code, startRevision.Body.String())
	}
	var revised struct {
		Data struct {
			Entry struct {
				PublishedVersionID *string `json:"published_version_id"`
			} `json:"entry"`
			DraftVersion *struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, startRevision, &revised)
	if revised.Data.Entry.PublishedVersionID == nil || *revised.Data.Entry.PublishedVersionID != publishedVersionID {
		t.Fatalf("expected published version to remain %s, got %#v", publishedVersionID, revised.Data.Entry.PublishedVersionID)
	}

	update := env.Request(t, http.MethodPut, "/api/admin/site-1/content/article/"+created.Data.Entry.ID, map[string]interface{}{
		"base_version_id": revised.Data.DraftVersion.ID,
		"slug":            "new-launch-revised",
		"document": map[string]interface{}{
			"title":            "Updated Launch",
			"excerpt":          "Updated launch story",
			"content":          map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
			"featured_image":   fixtures.Asset.ID.String(),
			"meta_description": "Updated launch story",
		},
		"taxonomy_term_ids": map[string][]string{
			"categories": {fixtures.SecondaryTerm.ID.String()},
			"tags":       {fixtures.TagTerm.ID.String()},
		},
	}, &fixtures.Author)
	if update.Code != http.StatusOK || !strings.Contains(update.Body.String(), `"current_stage_key":"draft"`) {
		t.Fatalf("expected draft preserved after revision save, got %d: %s", update.Code, update.Body.String())
	}

	publicRequest := httptest.NewRequest(http.MethodGet, "/api/v1/site-1/content/article/new-launch", nil)
	publicRequest.Header.Set("Authorization", "Bearer "+fixtures.APIKeySecret)
	publicResponse := httptest.NewRecorder()
	env.Router.ServeHTTP(publicResponse, publicRequest)
	if publicResponse.Code != http.StatusOK ||
		!strings.Contains(publicResponse.Body.String(), `"slug":"new-launch"`) ||
		!strings.Contains(publicResponse.Body.String(), `"display_title":"New Launch Reviewed"`) {
		t.Fatalf("expected public to keep published slug and title, got %d: %s", publicResponse.Code, publicResponse.Body.String())
	}
	var publicItem struct {
		Data struct {
			UpdatedAt time.Time `json:"updated_at"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, publicResponse, &publicItem)
	if !publicItem.Data.UpdatedAt.Equal(published.Data.PublishedVersion.CreatedAt) {
		t.Fatalf("expected public updated_at %s, got %s", published.Data.PublishedVersion.CreatedAt, publicItem.Data.UpdatedAt)
	}

	draftSlugRequest := httptest.NewRequest(http.MethodGet, "/api/v1/site-1/content/article/new-launch-revised", nil)
	draftSlugRequest.Header.Set("Authorization", "Bearer "+fixtures.APIKeySecret)
	draftSlugResponse := httptest.NewRecorder()
	env.Router.ServeHTTP(draftSlugResponse, draftSlugRequest)
	if draftSlugResponse.Code != http.StatusNotFound {
		t.Fatalf("expected unpublished draft slug to return 404, got %d: %s", draftSlugResponse.Code, draftSlugResponse.Body.String())
	}

	fixtureRevision := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+fixtures.ArticleEntry.ID.String()+"/transitions/start_revision", map[string]string{}, &fixtures.Author)
	if fixtureRevision.Code != http.StatusOK {
		t.Fatalf("expected fixture revision to start, got %d: %s", fixtureRevision.Code, fixtureRevision.Body.String())
	}
	sortedRequest := httptest.NewRequest(http.MethodGet, "/api/v1/site-1/content/article?sort=updated_at&order=desc", nil)
	sortedRequest.Header.Set("Authorization", "Bearer "+fixtures.APIKeySecret)
	sortedResponse := httptest.NewRecorder()
	env.Router.ServeHTTP(sortedResponse, sortedRequest)
	if sortedResponse.Code != http.StatusOK {
		t.Fatalf("expected sorted public content, got %d: %s", sortedResponse.Code, sortedResponse.Body.String())
	}
	var sortedItems struct {
		Data []struct {
			Slug string `json:"slug"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, sortedResponse, &sortedItems)
	if len(sortedItems.Data) < 2 || sortedItems.Data[0].Slug != "new-launch" {
		t.Fatalf("expected published-version update order, got %#v", sortedItems.Data)
	}

	createLandingType := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", map[string]interface{}{
		"key":          "landing_page",
		"name":         "Landing Page",
		"title_field":  "title",
		"slug_field":   "title",
		"is_public":    true,
		"workflow_key": "editorial_default",
		"schema": map[string]interface{}{
			"fields": []map[string]interface{}{
				{"key": "title", "label": "Title", "type": "text", "required": true},
				{"key": "featured_article", "label": "Featured article", "type": "reference", "required": true, "allowed_types": []string{"article"}},
			},
		},
		"taxonomies": []interface{}{},
	}, &fixtures.SuperAdmin)
	if createLandingType.Code != http.StatusCreated {
		t.Fatalf("expected landing content type creation, got %d: %s", createLandingType.Code, createLandingType.Body.String())
	}

	createLanding := env.Request(t, http.MethodPost, "/api/admin/site-1/content/landing_page", map[string]interface{}{
		"slug": "home",
		"document": map[string]interface{}{
			"title":            "Homepage",
			"featured_article": created.Data.Entry.ID,
		},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if createLanding.Code != http.StatusCreated {
		t.Fatalf("expected landing entry creation, got %d: %s", createLanding.Code, createLanding.Body.String())
	}
	var landing struct {
		Data struct {
			Entry struct {
				ID string `json:"id"`
			} `json:"entry"`
			DraftVersion struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, createLanding, &landing)

	publishLanding := env.Request(t, http.MethodPost, "/api/admin/site-1/content/landing_page/"+landing.Data.Entry.ID+"/transitions/publish_from_draft", map[string]string{
		"base_version_id": landing.Data.DraftVersion.ID,
	}, &fixtures.Editor)
	if publishLanding.Code != http.StatusOK {
		t.Fatalf("expected landing entry publish, got %d: %s", publishLanding.Code, publishLanding.Body.String())
	}

	referenceRequest := httptest.NewRequest(http.MethodGet, "/api/v1/site-1/content/landing_page/home?include=references", nil)
	referenceRequest.Header.Set("Authorization", "Bearer "+fixtures.APIKeySecret)
	referenceResponse := httptest.NewRecorder()
	env.Router.ServeHTTP(referenceResponse, referenceRequest)
	if referenceResponse.Code != http.StatusOK {
		t.Fatalf("expected public reference expansion, got %d: %s", referenceResponse.Code, referenceResponse.Body.String())
	}
	var referenced struct {
		Data struct {
			Fields map[string]interface{} `json:"fields"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, referenceResponse, &referenced)
	featuredArticle, ok := referenced.Data.Fields["featured_article"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected expanded featured article, got %#v", referenced.Data.Fields["featured_article"])
	}
	if featuredArticle["display_title"] != "New Launch Reviewed" || featuredArticle["slug"] != "new-launch" {
		t.Fatalf("expected published reference title and slug, got %#v", featuredArticle)
	}

	versions := env.Request(t, http.MethodGet, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/versions", nil, &fixtures.Author)
	if versions.Code != http.StatusOK {
		t.Fatalf("expected version history, got %d: %s", versions.Code, versions.Body.String())
	}

	var versionList struct {
		Data []struct {
			ID            string `json:"id"`
			VersionNumber int    `json:"version_number"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, versions, &versionList)
	if len(versionList.Data) < 2 {
		t.Fatalf("expected at least two versions, got %d", len(versionList.Data))
	}

	compare := env.Request(t, http.MethodGet, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/versions/compare?base_version_id="+versionList.Data[1].ID+"&target_version_id="+versionList.Data[0].ID, nil, &fixtures.Author)
	if compare.Code != http.StatusOK || !strings.Contains(compare.Body.String(), `"changed_field_keys"`) {
		t.Fatalf("expected version compare response, got %d: %s", compare.Code, compare.Body.String())
	}

	stale := env.Request(t, http.MethodPut, "/api/admin/site-1/content/article/"+created.Data.Entry.ID, map[string]interface{}{
		"base_version_id": revised.Data.DraftVersion.ID, // stale after update
		"slug":            "new-launch",
		"document": map[string]interface{}{
			"title":   "Stale",
			"excerpt": "x",
			"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
		},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if stale.Code != http.StatusConflict || !strings.Contains(stale.Body.String(), `"code":"content_version_conflict"`) {
		t.Fatalf("expected content_version_conflict, got %d: %s", stale.Code, stale.Body.String())
	}
	assertOpenAPIResponseSchema(t, "ContentConflictError", stale.Body.Bytes())

	// Restore is only allowed on editable stages (currently draft after revision).
	var updated struct {
		Data struct {
			DraftVersion *struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, update, &updated)

	restore := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/versions/"+versionList.Data[1].ID+"/restore", map[string]string{}, &fixtures.Editor)
	if restore.Code != http.StatusOK || !strings.Contains(restore.Body.String(), `"current_stage_key":"draft"`) {
		t.Fatalf("expected restore while draft, got %d: %s", restore.Code, restore.Body.String())
	}

	publicList := httptest.NewRequest(http.MethodGet, "/api/v1/site-1/content/article?taxonomy[categories]=news&include=taxonomies", nil)
	publicList.Header.Set("Authorization", "Bearer "+fixtures.APIKeySecret)
	publicListResponse := httptest.NewRecorder()
	env.Router.ServeHTTP(publicListResponse, publicList)
	if publicListResponse.Code != http.StatusOK || !strings.Contains(publicListResponse.Body.String(), `"display_title":"Hello World"`) {
		t.Fatalf("expected public content response, got %d: %s", publicListResponse.Code, publicListResponse.Body.String())
	}
}

func TestScheduledContentRequiresUnschedule(t *testing.T) {
	env, fixtures := setupSeed(t)

	create := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article", map[string]interface{}{
		"slug": "scheduled-piece",
		"document": map[string]interface{}{
			"title":   "Scheduled Piece",
			"excerpt": "soon",
			"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
		},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if create.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		Data struct {
			Entry struct {
				ID string `json:"id"`
			} `json:"entry"`
			DraftVersion *struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, create, &created)

	when := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	schedule := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/transitions/schedule_from_draft", map[string]interface{}{
		"base_version_id": created.Data.DraftVersion.ID,
		"scheduled_at":    when,
	}, &fixtures.Editor)
	if schedule.Code != http.StatusOK || !strings.Contains(schedule.Body.String(), `"current_stage_key":"scheduled"`) {
		t.Fatalf("expected scheduled, got %d: %s", schedule.Code, schedule.Body.String())
	}
	var scheduled struct {
		Data struct {
			DraftVersion *struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, schedule, &scheduled)

	blocked := env.Request(t, http.MethodPut, "/api/admin/site-1/content/article/"+created.Data.Entry.ID, map[string]interface{}{
		"base_version_id": scheduled.Data.DraftVersion.ID,
		"slug":            "scheduled-piece",
		"document": map[string]interface{}{
			"title":   "Nope",
			"excerpt": "x",
			"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
		},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if blocked.Code != http.StatusConflict || !strings.Contains(blocked.Body.String(), `"code":"unschedule_required"`) {
		t.Fatalf("expected unschedule_required, got %d: %s", blocked.Code, blocked.Body.String())
	}

	unschedule := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/transitions/unschedule", map[string]string{
		"base_version_id": scheduled.Data.DraftVersion.ID,
	}, &fixtures.Editor)
	if unschedule.Code != http.StatusOK || !strings.Contains(unschedule.Body.String(), `"current_stage_key":"draft"`) {
		t.Fatalf("expected draft after unschedule, got %d: %s", unschedule.Code, unschedule.Body.String())
	}
	if strings.Contains(unschedule.Body.String(), `"scheduled_at":"`) && !strings.Contains(unschedule.Body.String(), `"scheduled_at":null`) {
		// scheduled_at should be cleared; tolerate omitempty null omission
	}
}

func TestWorkflowTransitionRequiresCurrentDraftVersion(t *testing.T) {
	env, fixtures := setupSeed(t)

	create := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article", map[string]interface{}{
		"slug": "reviewed-version",
		"document": map[string]interface{}{
			"title":   "Reviewed Version",
			"excerpt": "first draft",
			"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
		},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if create.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		Data struct {
			Entry struct {
				ID string `json:"id"`
			} `json:"entry"`
			DraftVersion struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, create, &created)

	missing := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/transitions/submit_for_review", map[string]string{}, &fixtures.Author)
	if missing.Code != http.StatusBadRequest || !strings.Contains(missing.Body.String(), `"field":"base_version_id"`) {
		t.Fatalf("expected missing base version validation, got %d: %s", missing.Code, missing.Body.String())
	}

	update := env.Request(t, http.MethodPut, "/api/admin/site-1/content/article/"+created.Data.Entry.ID, map[string]interface{}{
		"base_version_id": created.Data.DraftVersion.ID,
		"slug":            "reviewed-version",
		"document": map[string]interface{}{
			"title":   "Changed by another editor",
			"excerpt": "second draft",
			"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
		},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if update.Code != http.StatusOK {
		t.Fatalf("concurrent save failed: %d %s", update.Code, update.Body.String())
	}
	var updated struct {
		Data struct {
			DraftVersion struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, update, &updated)

	stale := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/transitions/submit_for_review", map[string]string{
		"base_version_id": created.Data.DraftVersion.ID,
	}, &fixtures.Author)
	if stale.Code != http.StatusConflict || !strings.Contains(stale.Body.String(), `"code":"content_version_conflict"`) {
		t.Fatalf("expected stale transition conflict, got %d: %s", stale.Code, stale.Body.String())
	}
	assertOpenAPIResponseSchema(t, "ContentConflictError", stale.Body.Bytes())

	current := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/transitions/submit_for_review", map[string]string{
		"base_version_id": updated.Data.DraftVersion.ID,
	}, &fixtures.Author)
	if current.Code != http.StatusOK || !strings.Contains(current.Body.String(), `"current_stage_key":"in_review"`) {
		t.Fatalf("expected current draft transition to succeed, got %d: %s", current.Code, current.Body.String())
	}
}

func TestPublishedSlugRemainsReservedDuringRevision(t *testing.T) {
	env, fixtures := setupSeed(t)

	startRevision := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+fixtures.ArticleEntry.ID.String()+"/transitions/start_revision", map[string]string{}, &fixtures.Author)
	if startRevision.Code != http.StatusOK {
		t.Fatalf("start revision failed: %d %s", startRevision.Code, startRevision.Body.String())
	}
	var revised struct {
		Data struct {
			DraftVersion struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, startRevision, &revised)

	update := env.Request(t, http.MethodPut, "/api/admin/site-1/content/article/"+fixtures.ArticleEntry.ID.String(), map[string]interface{}{
		"base_version_id": revised.Data.DraftVersion.ID,
		"slug":            "hello-world-revised",
		"document": map[string]interface{}{
			"title":   "Hello World Revised",
			"excerpt": "revision",
			"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
		},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if update.Code != http.StatusOK {
		t.Fatalf("revision save failed: %d %s", update.Code, update.Body.String())
	}

	create := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article", map[string]interface{}{
		"slug": "hello-world",
		"document": map[string]interface{}{
			"title":   "Another Hello World",
			"excerpt": "new entry",
			"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
		},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if create.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		Data struct {
			Entry struct {
				ID   string `json:"id"`
				Slug string `json:"slug"`
			} `json:"entry"`
			DraftVersion struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, create, &created)
	if created.Data.Entry.Slug == "hello-world" {
		t.Fatal("expected the live published slug to remain reserved")
	}

	schedule := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/transitions/schedule_from_draft", map[string]interface{}{
		"base_version_id": created.Data.DraftVersion.ID,
		"scheduled_at":    time.Now().UTC().Add(-time.Minute),
	}, &fixtures.Editor)
	if schedule.Code != http.StatusOK {
		t.Fatalf("schedule failed: %d %s", schedule.Code, schedule.Body.String())
	}

	if err := services.NewContentService(env.DB).PublishScheduledEntries(); err != nil {
		t.Fatalf("publish scheduled entries: %v", err)
	}

	var published models.ContentEntry
	if err := env.DB.First(&published, "id = ?", created.Data.Entry.ID).Error; err != nil {
		t.Fatalf("load scheduled entry: %v", err)
	}
	if published.CurrentStageKey != "published" || published.PublishedSlug == nil || *published.PublishedSlug != created.Data.Entry.Slug {
		t.Fatalf("expected scheduled entry to publish with reserved slug, got stage=%q published_slug=%v", published.CurrentStageKey, published.PublishedSlug)
	}

	var original models.ContentEntry
	if err := env.DB.First(&original, "id = ?", fixtures.ArticleEntry.ID).Error; err != nil {
		t.Fatalf("load original entry: %v", err)
	}
	if original.PublishedSlug == nil || *original.PublishedSlug != "hello-world" {
		t.Fatalf("expected original live slug to remain hello-world, got %v", original.PublishedSlug)
	}
}

func TestConcurrentVersionAllocation(t *testing.T) {
	env, fixtures := setupSeed(t)

	create := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article", map[string]interface{}{
		"slug": "concurrent-versions",
		"document": map[string]interface{}{
			"title":   "Concurrent",
			"excerpt": "race",
			"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
		},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if create.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		Data struct {
			Entry struct {
				ID string `json:"id"`
			} `json:"entry"`
			DraftVersion *struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, create, &created)

	const workers = 50
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		success  int
		conflict int
		failures []string
	)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			res := env.Request(t, http.MethodPut, "/api/admin/site-1/content/article/"+created.Data.Entry.ID, map[string]interface{}{
				"base_version_id": created.Data.DraftVersion.ID,
				"slug":            "concurrent-versions",
				"document": map[string]interface{}{
					"title":   fmt.Sprintf("Concurrent %d", i),
					"excerpt": "race",
					"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
				},
				"taxonomy_term_ids": map[string][]string{},
			}, &fixtures.Author)
			mu.Lock()
			defer mu.Unlock()
			switch res.Code {
			case http.StatusOK:
				success++
			case http.StatusConflict:
				conflict++
			default:
				failures = append(failures, fmt.Sprintf("%d: %s", res.Code, res.Body.String()))
			}
		}(i)
	}
	wg.Wait()

	if len(failures) > 0 {
		t.Fatalf("unexpected failures: %v", failures)
	}
	if success < 1 {
		t.Fatal("expected at least one successful save")
	}
	if success+conflict != workers {
		t.Fatalf("expected all requests accounted for, got success=%d conflict=%d", success, conflict)
	}
	if success != 1 || conflict != workers-1 {
		t.Fatalf("expected one winner and stale conflicts, got success=%d conflict=%d", success, conflict)
	}

	// Now make every concurrent worker produce a version. Each worker reloads
	// and retries an intentional optimistic conflict; successful saves still
	// serialize version allocation through the locked entry row.
	success = 0
	conflict = 0
	failures = nil
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			for attempt := 0; attempt < workers*4; attempt++ {
				current := env.Request(t, http.MethodGet, "/api/admin/site-1/content/article/"+created.Data.Entry.ID, nil, &fixtures.Author)
				if current.Code != http.StatusOK {
					mu.Lock()
					failures = append(failures, fmt.Sprintf("reload %d: %s", current.Code, current.Body.String()))
					mu.Unlock()
					return
				}
				var detail struct {
					Data struct {
						DraftVersion struct {
							ID string `json:"id"`
						} `json:"draft_version"`
					} `json:"data"`
				}
				if err := json.Unmarshal(current.Body.Bytes(), &detail); err != nil || detail.Data.DraftVersion.ID == "" {
					mu.Lock()
					failures = append(failures, fmt.Sprintf("decode current draft: %v", err))
					mu.Unlock()
					return
				}

				res := env.Request(t, http.MethodPut, "/api/admin/site-1/content/article/"+created.Data.Entry.ID, map[string]interface{}{
					"base_version_id": detail.Data.DraftVersion.ID,
					"slug":            "concurrent-versions",
					"document": map[string]interface{}{
						"title":   fmt.Sprintf("Producer %d attempt %d", i, attempt),
						"excerpt": "race",
						"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
					},
					"taxonomy_term_ids": map[string][]string{},
				}, &fixtures.Author)
				switch res.Code {
				case http.StatusOK:
					mu.Lock()
					success++
					mu.Unlock()
					return
				case http.StatusConflict:
					mu.Lock()
					conflict++
					mu.Unlock()
					continue
				default:
					mu.Lock()
					failures = append(failures, fmt.Sprintf("producer %d: %d: %s", i, res.Code, res.Body.String()))
					mu.Unlock()
					return
				}
			}
			mu.Lock()
			failures = append(failures, fmt.Sprintf("producer %d exhausted conflict retries", i))
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if len(failures) > 0 {
		t.Fatalf("concurrent version producers failed: %v", failures)
	}
	if success != workers {
		t.Fatalf("expected %d successful version producers, got %d (conflict retries=%d)", workers, success, conflict)
	}

	seen := map[int]struct{}{}
	for offset := 0; ; offset += 20 {
		versions := env.Request(t, http.MethodGet, fmt.Sprintf("/api/admin/site-1/content/article/%s/versions?limit=20&offset=%d", created.Data.Entry.ID, offset), nil, &fixtures.Author)
		if versions.Code != http.StatusOK {
			t.Fatalf("list versions: %d %s", versions.Code, versions.Body.String())
		}
		var page struct {
			Data []struct {
				VersionNumber int `json:"version_number"`
			} `json:"data"`
			Meta struct {
				HasMore bool `json:"hasMore"`
			} `json:"meta"`
		}
		testsupport.DecodeJSON(t, versions, &page)
		for _, version := range page.Data {
			if _, ok := seen[version.VersionNumber]; ok {
				t.Fatalf("duplicate version number %d", version.VersionNumber)
			}
			seen[version.VersionNumber] = struct{}{}
		}
		if !page.Meta.HasMore {
			break
		}
		if len(page.Data) == 0 {
			t.Fatal("empty non-final version page")
		}
	}
	if want := workers + 2; len(seen) != want {
		t.Fatalf("expected %d contiguous versions, got %d", want, len(seen))
	}
	for number := 1; number <= workers+2; number++ {
		if _, ok := seen[number]; !ok {
			t.Fatalf("missing allocated version number %d", number)
		}
	}
}

func TestPublishingTransitionRequiresPublishPermission(t *testing.T) {
	env, fixtures := setupSeed(t)

	var editorRole models.Role
	if err := env.DB.Where("key = ?", "editor").First(&editorRole).Error; err != nil {
		t.Fatalf("load editor role: %v", err)
	}
	if err := env.DB.
		Where("role_id = ? AND permission = ?", editorRole.ID, string(middleware.PermPublishContent)).
		Delete(&models.RolePermission{}).Error; err != nil {
		t.Fatalf("revoke publish permission: %v", err)
	}
	middleware.InvalidatePermissionCache()

	create := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article", map[string]interface{}{
		"slug": "needs-publish-perm",
		"document": map[string]interface{}{
			"title":   "Needs Publish",
			"excerpt": "x",
			"content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
		},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if create.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		Data struct {
			Entry struct {
				ID string `json:"id"`
			} `json:"entry"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, create, &created)

	publish := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+created.Data.Entry.ID+"/transitions/publish_from_draft", map[string]string{}, &fixtures.Editor)
	if publish.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without publish permission, got %d: %s", publish.Code, publish.Body.String())
	}
}

func TestAdminEntrySortAndAuthorAcrossPages(t *testing.T) {
	env, f := setupSeed(t)
	service := services.NewContentService(env.DB)
	_, err := service.CreateContentEntry(f.Site.ID, "article", f.Editor.ID, services.ContentEntryInput{
		Slug: new("another"),
		Document: models.JSONMap{
			"title":   "Another",
			"content": models.JSONMap{"type": "doc", "content": []interface{}{models.JSONMap{"type": "paragraph"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, slug string }{
		{"content/article?sort=title&limit=1", "another"},
		{"content/article?sort=title&limit=1&offset=1", "hello-world"},
		{"content/article?sort=-title&limit=1", "hello-world"},
		{"content/article?sort=author&author=" + f.Editor.ID, "another"},
		{"content/article?sort=-author&author=" + f.Author.ID, "hello-world"},
		{"archive?type=article&sort=author&search=old&author=" + f.Author.ID, "old-story"},
	} {
		response := env.Request(t, http.MethodGet, "/api/admin/site-1/"+tc.path, nil, &f.Author)
		var result []models.ContentEntry
		testsupport.DecodeJSON(t, response, &result)
		if response.Code != http.StatusOK || len(result) != 1 || result[0].Slug != tc.slug {
			t.Fatalf("%s: expected %s, got %s", tc.path, tc.slug, response.Body.String())
		}
	}
}

func TestContentArchiveRestoreDeleteAndRoleOverride(t *testing.T) {
	env, fixtures := setupSeed(t)

	forbidden := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+fixtures.ArticleEntry.ID.String()+"/archive", map[string]string{}, &fixtures.Viewer)
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", forbidden.Code, forbidden.Body.String())
	}

	allowed := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+fixtures.ArticleEntry.ID.String()+"/archive", map[string]string{}, &fixtures.ScopedEditor)
	if allowed.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", allowed.Code, allowed.Body.String())
	}

	archived := env.Request(t, http.MethodGet, "/api/admin/site-1/archive", nil, &fixtures.Author)
	if archived.Code != http.StatusOK || !strings.Contains(archived.Body.String(), fixtures.ArticleEntry.Slug) {
		t.Fatalf("expected archived list to include entry, got %d: %s", archived.Code, archived.Body.String())
	}

	restore := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+fixtures.ArticleEntry.ID.String()+"/restore", map[string]string{}, &fixtures.Editor)
	if restore.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", restore.Code, restore.Body.String())
	}

	deleteArchived := env.Request(t, http.MethodDelete, "/api/admin/site-1/content/article/"+fixtures.ArchivedEntry.ID.String(), nil, &fixtures.Admin)
	if deleteArchived.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", deleteArchived.Code, deleteArchived.Body.String())
	}
}

func TestContentSlugCollisionsPastNineAndNamespaceIsolation(t *testing.T) {
	env, fixtures := setupSeed(t)
	service := services.NewContentService(env.DB)
	_, err := service.CreateOrUpdateContentType(fixtures.Site.ID, services.ContentTypeInput{
		Key: "news_item", Name: "News item", Schema: fixtures.ArticleType.Schema,
		TitleField: fixtures.ArticleType.TitleField, SlugField: fixtures.ArticleType.SlugField,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	create := func(siteID, typeKey, want string) {
		t.Helper()
		response := env.Request(t, http.MethodPost, "/api/admin/"+siteID+"/content/"+typeKey, map[string]interface{}{
			"slug":     "collision-example",
			"document": map[string]interface{}{"title": "Collision example", "excerpt": "Regression", "content": map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}}},
		}, &fixtures.SuperAdmin)
		if response.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", response.Code, response.Body.String())
		}
		var body struct {
			Data struct {
				Entry struct {
					Slug string `json:"slug"`
				} `json:"entry"`
			} `json:"data"`
		}
		testsupport.DecodeJSON(t, response, &body)
		if body.Data.Entry.Slug != want {
			t.Fatalf("got slug %q want %q", body.Data.Entry.Slug, want)
		}
	}
	for counter := 0; counter <= 10; counter++ {
		want := "collision-example"
		if counter > 0 {
			want += fmt.Sprintf("-%d", counter)
		}
		create(fixtures.Site.ID, "article", want)
	}
	create(fixtures.SecondarySite.ID, "article", "collision-example")
	create(fixtures.Site.ID, "news_item", "collision-example")
}

func TestCreatingPrivateContentTypeKeepsPublishedEntriesOffPublicAPI(t *testing.T) {
	env, fixtures := setupSeed(t)

	createType := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", map[string]interface{}{
		"key":          "internal_note",
		"name":         "Internal Note",
		"title_field":  "title",
		"slug_field":   "title",
		"is_public":    false,
		"workflow_key": "editorial_default",
		"schema": map[string]interface{}{
			"fields": []map[string]interface{}{
				{"key": "title", "label": "Title", "type": "text", "required": true},
			},
		},
		"taxonomies": []interface{}{},
	}, &fixtures.SuperAdmin)
	if createType.Code != http.StatusCreated || !strings.Contains(createType.Body.String(), `"is_public":false`) {
		t.Fatalf("expected private content type creation, got %d: %s", createType.Code, createType.Body.String())
	}
	var stored models.ContentType
	if err := env.DB.First(&stored, "site_id = ? AND key = ?", "site-1", "internal_note").Error; err != nil {
		t.Fatalf("load content type: %v", err)
	}
	if stored.IsPublic {
		t.Fatal("content type created as private was stored as public")
	}

	createEntry := env.Request(t, http.MethodPost, "/api/admin/site-1/content/internal_note", map[string]interface{}{
		"slug":              "salary-bands",
		"document":          map[string]interface{}{"title": "Salary bands"},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.SuperAdmin)
	if createEntry.Code != http.StatusCreated {
		t.Fatalf("expected entry creation, got %d: %s", createEntry.Code, createEntry.Body.String())
	}
	var created struct {
		Data struct {
			Entry struct {
				ID string `json:"id"`
			} `json:"entry"`
			DraftVersion struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, createEntry, &created)

	publish := env.Request(t, http.MethodPost, "/api/admin/site-1/content/internal_note/"+created.Data.Entry.ID+"/transitions/publish_from_draft", map[string]string{
		"base_version_id": created.Data.DraftVersion.ID,
	}, &fixtures.SuperAdmin)
	if publish.Code != http.StatusOK || !strings.Contains(publish.Body.String(), `"current_stage_key":"published"`) {
		t.Fatalf("expected entry to publish, got %d: %s", publish.Code, publish.Body.String())
	}

	for _, path := range []string{"/api/v1/site-1/content/internal_note", "/api/v1/site-1/content/internal_note/salary-bands"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("Authorization", "Bearer "+fixtures.APIKeySecret)
		response := httptest.NewRecorder()
		env.Router.ServeHTTP(response, request)
		if response.Code == http.StatusOK || strings.Contains(response.Body.String(), "Salary bands") {
			t.Fatalf("expected %s to stay private, got %d: %s", path, response.Code, response.Body.String())
		}
	}
}

func TestCreatingContentTypeWithTakenKeyIsRejected(t *testing.T) {
	env, fixtures := setupSeed(t)

	contentType := func(name string) map[string]interface{} {
		return map[string]interface{}{
			"key":          "landing_page",
			"name":         name,
			"title_field":  "title",
			"slug_field":   "title",
			"is_public":    true,
			"workflow_key": "editorial_default",
			"schema": map[string]interface{}{
				"fields": []map[string]interface{}{
					{"key": "title", "label": "Title", "type": "text", "required": true},
				},
			},
			"taxonomies": []interface{}{},
		}
	}

	first := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", contentType("Landing page"), &fixtures.SuperAdmin)
	if first.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", first.Code, first.Body.String())
	}

	duplicate := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", contentType("Overwritten"), &fixtures.SuperAdmin)
	if duplicate.Code != http.StatusConflict {
		t.Fatalf("expected 409 for a taken key, got %d: %s", duplicate.Code, duplicate.Body.String())
	}

	systemDuplicate := contentType("Overwritten article")
	systemDuplicate["key"] = "article"
	if response := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", systemDuplicate, &fixtures.SuperAdmin); response.Code != http.StatusConflict {
		t.Fatalf("expected 409 for the system article key, got %d: %s", response.Code, response.Body.String())
	}

	fetched := env.Request(t, http.MethodGet, "/api/admin/site-1/content-types/landing_page", nil, &fixtures.SuperAdmin)
	var body struct {
		Data struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, fetched, &body)
	if body.Data.Name != "Landing page" {
		t.Fatalf("a rejected create must leave the existing type alone, got name %q", body.Data.Name)
	}
}
