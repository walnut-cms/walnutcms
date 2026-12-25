package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func referenceVisibilityFixture(t *testing.T) (*testsupport.TestEnv, testsupport.Fixtures) {
	t.Helper()
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "api_default_mode", "both")
	wrapper := models.ContentType{SiteID: fixtures.Site.ID, Key: "wrapper", Name: "Wrapper", IsPublic: true, TitleField: "title", SlugField: "title", Schema: models.JSONMap{"fields": []any{
		map[string]any{"key": "title", "type": "text"},
		map[string]any{"key": "related", "type": "reference", "multiple": true},
		map[string]any{"key": "blocks", "type": "block_list", "blocks": []any{map[string]any{"key": "card", "fields": []any{map[string]any{"key": "ref", "type": "reference"}}}}},
	}}}
	if err := env.DB.Create(&wrapper).Error; err != nil {
		t.Fatal(err)
	}
	slug := "home"
	entry := models.ContentEntry{SiteID: fixtures.Site.ID, ContentTypeID: wrapper.ID, Slug: slug, PublishedSlug: &slug}
	testsupport.PrepareDirectEntries(t, env.DB, &entry)
	if err := env.DB.Create(&entry).Error; err != nil {
		t.Fatal(err)
	}
	id := fixtures.ArticleEntry.ID.String()
	version := models.ContentVersion{SiteID: fixtures.Site.ID, ContentEntryID: entry.ID, VersionNumber: 1, StageKey: "published", Document: models.JSONMap{
		"title": "Public wrapper", "related": []any{id, "missing", id},
		"blocks": []any{map[string]any{"_blockType": "card", "ref": id}},
	}}
	if err := env.DB.Create(&version).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Model(&entry).Updates(map[string]any{"published_version_id": version.ID, "published_at": time.Now().Add(-time.Minute)}).Error; err != nil {
		t.Fatal(err)
	}
	var target models.ContentVersion
	if err := env.DB.First(&target, "id = ?", fixtures.ArticleEntry.PublishedVersionID).Error; err != nil {
		t.Fatal(err)
	}
	target.Document["title"] = "reference-sensitive-title"
	if err := env.DB.Model(&target).Update("document", target.Document).Error; err != nil {
		t.Fatal(err)
	}
	return env, fixtures
}

func referenceVisibilityRequest(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures, transport string) *httptest.ResponseRecorder {
	t.Helper()
	if strings.HasPrefix(transport, "graphql") {
		query := `query References { publicContent(typeKey:"wrapper", include:["references"]) { items { fields } } }`
		if transport == "graphql-detail" {
			query = `query ReferenceDetail { publicContentBySlug(typeKey:"wrapper", slug:"home", include:["references"]) { fields } }`
		}
		body, err := json.Marshal(map[string]string{"query": query})
		if err != nil {
			t.Fatal(err)
		}
		return graphQLRequest(t, env, string(body), fixtures.APIKeySecret)
	}
	path := "/api/v1/site-1/content/wrapper"
	if transport == "rest-detail" {
		path += "/home"
	}
	req := httptest.NewRequest(http.MethodGet, path+"?include=references", nil)
	req.Header.Set("Authorization", "Bearer "+fixtures.APIKeySecret)
	response := httptest.NewRecorder()
	env.Router.ServeHTTP(response, req)
	return response
}

func TestPublicReferenceVisibilityAcrossRESTAndGraphQL(t *testing.T) {
	for _, scenario := range []string{"public", "private", "archived", "unpublished", "future", "no-publication-time", "missing-version", "cross-site"} {
		t.Run(scenario, func(t *testing.T) {
			env, fixtures := referenceVisibilityFixture(t)
			var err error
			switch scenario {
			case "private":
				err = env.DB.Model(&fixtures.ArticleType).Update("is_public", false).Error
			case "archived":
				err = env.DB.Model(&fixtures.ArticleEntry).Update("is_archived", true).Error
			case "unpublished":
				err = env.DB.Model(&fixtures.ArticleEntry).Update("published_version_id", nil).Error
			case "future":
				err = env.DB.Model(&fixtures.ArticleEntry).Update("published_at", time.Now().Add(time.Hour)).Error
			case "no-publication-time":
				err = env.DB.Model(&fixtures.ArticleEntry).Update("published_at", nil).Error
			case "missing-version":
				err = env.DB.Delete(&models.ContentVersion{}, "id = ?", fixtures.ArticleEntry.PublishedVersionID).Error
			case "cross-site":
				err = env.DB.Model(&fixtures.ArticleEntry).Update("site_id", fixtures.SecondarySite.ID).Error
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, transport := range []string{"rest-list", "rest-detail", "graphql-list", "graphql-detail"} {
				response := referenceVisibilityRequest(t, env, fixtures, transport)
				requirePasswordStatus(t, response, http.StatusOK)
				body := response.Body.String()
				if strings.Contains(body, `"errors"`) {
					t.Fatal(body)
				}
				if scenario == "public" {
					if strings.Count(body, "reference-sensitive-title") != 3 {
						t.Fatalf("%s missing expanded references: %s", transport, body)
					}
				} else if strings.Contains(body, "reference-sensitive-title") || strings.Contains(body, "hello-world") || strings.Contains(body, `"type_key":"article"`) {
					t.Fatalf("%s leaked %s reference metadata: %s", transport, scenario, body)
				}
			}
			item, err := services.NewContentService(env.DB).GetPublicContentBySlug(fixtures.Site.ID, "wrapper", services.PublicSlugLookup{Slug: "home", Include: []string{"references"}})
			if err != nil {
				t.Fatal(err)
			}
			refs := item.Fields["related"].([]any)
			if len(refs) != 3 || refs[1] != "missing" {
				t.Fatalf("reference ordering changed: %#v", refs)
			}
			if scenario != "public" && (refs[0] != fixtures.ArticleEntry.ID.String() || refs[2] != refs[0]) {
				t.Fatalf("hidden reference UUID fallback changed: %#v", refs)
			}
			if scenario != "public" {
				if _, err := services.NewContentService(env.DB).GetPublicContentBySlug(fixtures.Site.ID, "article", services.PublicSlugLookup{Slug: "hello-world"}); err == nil {
					t.Fatal("hidden target accessible directly")
				}
			}
		})
	}
}

func TestPrivateTypeInvalidatesCachedReferenceSummaries(t *testing.T) {
	env, fixtures := referenceVisibilityFixture(t)
	if err := env.DB.Model(&fixtures.ArticleType).Update("is_system", false).Error; err != nil {
		t.Fatal(err)
	}
	transports := []string{"rest-list", "rest-detail", "graphql-list", "graphql-detail"}
	for _, transport := range transports {
		for range 2 {
			requirePasswordStatus(t, referenceVisibilityRequest(t, env, fixtures, transport), http.StatusOK)
		}
		response := referenceVisibilityRequest(t, env, fixtures, transport)
		if response.Header().Get("X-Cache") != "HIT" || !strings.Contains(response.Body.String(), "reference-sensitive-title") {
			t.Fatalf("%s cache was not warm: %v %s", transport, response.Header(), response.Body.String())
		}
	}
	response := env.Request(t, http.MethodPut, "/api/admin/site-1/content-types/article", services.ContentTypeInput{
		Key: "article", Name: fixtures.ArticleType.Name, Schema: fixtures.ArticleType.Schema,
		TitleField: fixtures.ArticleType.TitleField, SlugField: fixtures.ArticleType.SlugField,
		IsPublic: false, WorkflowKey: "editorial_default",
	}, &fixtures.SuperAdmin)
	requirePasswordStatus(t, response, http.StatusOK)
	for _, transport := range transports {
		response := referenceVisibilityRequest(t, env, fixtures, transport)
		requirePasswordStatus(t, response, http.StatusOK)
		if strings.Contains(response.Body.String(), "reference-sensitive-title") {
			t.Fatalf("%s returned cached private metadata: %s", transport, response.Body.String())
		}
	}
	middleware.GetCache().Flush()
}
