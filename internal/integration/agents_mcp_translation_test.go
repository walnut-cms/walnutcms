package integration

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/agentauth"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestAgentCreatesTranslationOfLocalizedEntry(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	site := fixtures.Site.ID
	addLocale(t, env, site, "fr", "en")
	tokens := connectAgent(t, env, &fixtures.Editor, []string{site}, []string{
		agentauth.ScopeContentRead, agentauth.ScopeContentWrite,
	})
	translate := func(key string) mcpToolResult {
		return callTool(t, env, tokens.AccessToken, "create_translation", map[string]interface{}{
			"site": site, "type": "article", "entry_id": fixtures.ArticleEntry.ID.String(),
			"locale": "fr", "idempotency_key": key,
			"fields": map[string]interface{}{"title": "Bonjour le monde"},
		})
	}

	if early := translate("fr-before-localized"); !early.IsError {
		t.Fatal("a type that is not localized was translated")
	}
	if rr := env.Request(t, http.MethodPatch, "/api/admin/"+site+"/content-types/article/settings", map[string]any{"is_localized": true}, &fixtures.Admin); rr.Code != http.StatusOK {
		t.Fatalf("enable localization: %d %s", rr.Code, rr.Body.String())
	}

	created := translate("fr-1")
	if created.IsError {
		t.Fatalf("create_translation: %s", created.text())
	}
	var french struct {
		ID           string `json:"id"`
		Locale       string `json:"locale"`
		Title        string `json:"title"`
		Slug         string `json:"slug"`
		Translations []struct {
			Locale string `json:"locale"`
		} `json:"translations"`
	}
	if err := json.Unmarshal(created.StructuredContent, &french); err != nil {
		t.Fatal(err)
	}
	if french.Locale != "fr" || french.Title != "Bonjour le monde" || len(french.Translations) != 2 {
		t.Fatalf("translation = %+v", french)
	}
	// Fields the agent leaves out keep the source entry's values.
	if french.Slug != "hello-world" {
		t.Errorf("slug = %q, want the source slug", french.Slug)
	}

	// A retry with the same key returns the first result instead of a copy.
	retried := translate("fr-1")
	var again struct {
		ID string `json:"id"`
	}
	if retried.IsError || json.Unmarshal(retried.StructuredContent, &again) != nil || again.ID != french.ID {
		t.Fatalf("retry = %s %s", retried.text(), retried.StructuredContent)
	}
	if duplicate := translate("fr-2"); !duplicate.IsError {
		t.Fatal("a second fr translation was created")
	}
}

func TestAgentTranslationKeepsSharedFieldsFromTheGroup(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	site := fixtures.Site.ID
	addLocale(t, env, site, "fr", "en")
	content := services.NewContentService(env.DB)
	localized := true
	if _, err := content.CreateOrUpdateContentType(site, services.ContentTypeInput{
		Key: "event", Name: "Event", IsPublic: true, TitleField: "title", SlugField: "title", IsLocalized: &localized,
		Schema: models.JSONMap{"fields": []any{
			map[string]any{"key": "title", "label": "Title", "type": "text", "required": true},
			map[string]any{"key": "starts_on", "label": "Starts on", "type": "date", "shared": true},
		}},
	}, true); err != nil {
		t.Fatal(err)
	}
	english, err := content.CreateContentEntry(site, "event", fixtures.Editor.ID, services.ContentEntryInput{
		Document: models.JSONMap{"title": "Launch", "starts_on": "2026-01-01"},
	})
	if err != nil {
		t.Fatal(err)
	}
	tokens := connectAgent(t, env, &fixtures.Editor, []string{site}, []string{
		agentauth.ScopeContentRead, agentauth.ScopeContentWrite,
	})

	result := callTool(t, env, tokens.AccessToken, "create_translation", map[string]interface{}{
		"site": site, "type": "event", "entry_id": english.Entry.ID.String(), "locale": "fr",
		"fields": map[string]interface{}{"title": "Lancement", "starts_on": "2030-12-31"},
	})
	if result.IsError {
		t.Fatalf("create_translation: %s", result.text())
	}
	var french struct {
		Title               string         `json:"title"`
		Fields              map[string]any `json:"fields"`
		IgnoredSharedFields []string       `json:"ignored_shared_fields"`
	}
	if err := json.Unmarshal(result.StructuredContent, &french); err != nil {
		t.Fatal(err)
	}
	if french.Title != "Lancement" {
		t.Errorf("title = %q, want the translated title", french.Title)
	}
	// The shared date belongs to the whole group: the agent's value is
	// dropped and named back, so it knows the field was not translated.
	if french.Fields["starts_on"] != "2026-01-01" {
		t.Errorf("starts_on = %v, want the group's value", french.Fields["starts_on"])
	}
	if len(french.IgnoredSharedFields) != 1 || french.IgnoredSharedFields[0] != "starts_on" {
		t.Errorf("ignored_shared_fields = %v, want [starts_on]", french.IgnoredSharedFields)
	}
}
