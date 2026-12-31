package integration

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

type localizedEntryDetail struct {
	Entry struct {
		ID     string `json:"id"`
		Locale string `json:"locale"`
		Slug   string `json:"slug"`
	} `json:"entry"`
	DraftVersion *struct {
		ID       string         `json:"id"`
		Document map[string]any `json:"document"`
	} `json:"draft_version"`
	Translations []struct {
		EntryID           string `json:"entry_id"`
		Locale            string `json:"locale"`
		SharedFieldsStale bool   `json:"shared_fields_stale"`
	} `json:"translations"`
	SharedFieldsStale bool `json:"shared_fields_stale"`
	Preview           *struct {
		Available bool   `json:"available"`
		Reason    string `json:"reason"`
	} `json:"preview"`
}

type publicItem struct {
	ID              string         `json:"id"`
	Slug            string         `json:"slug"`
	DisplayTitle    string         `json:"display_title"`
	Locale          string         `json:"locale"`
	RequestedLocale string         `json:"requested_locale"`
	Fields          map[string]any `json:"fields"`
	Localizations   []struct {
		Locale string `json:"locale"`
		Slug   string `json:"slug"`
	} `json:"localizations"`
	Preview *struct {
		StageKey string `json:"stage_key"`
	} `json:"preview"`
}

func addLocale(t *testing.T, env *testsupport.TestEnv, siteID string, code string, fallback string) {
	t.Helper()
	input := services.SiteLocaleInput{Code: code, Name: strings.ToUpper(code)}
	if fallback != "" {
		input.FallbackCode = &fallback
	}
	if _, err := services.NewLocaleService(env.DB).Create(siteID, input); err != nil {
		t.Fatalf("add locale %s: %v", code, err)
	}
}

func publicGet(t *testing.T, env *testsupport.TestEnv, path string, apiKey string, previewToken string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	if previewToken != "" {
		req.Header.Set("X-Preview-Token", previewToken)
	}
	rr := httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	testsupport.AssertOpenAPIResponse(t, req, rr)
	return rr
}

func errorCode(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	testsupport.DecodeJSON(t, rr, &body)
	return body.Error.Code
}

func TestSiteLocaleLifecycle(t *testing.T) {
	env, fixtures := setupSeed(t)
	base := "/api/admin/sites-management/site-1/locales"

	listed := env.Request(t, http.MethodGet, "/api/admin/site-1/locales", nil, &fixtures.Author)
	if listed.Code != http.StatusOK {
		t.Fatalf("list locales: %d %s", listed.Code, listed.Body.String())
	}
	var locales []models.SiteLocale
	testsupport.DecodeJSON(t, listed, &locales)
	if len(locales) != 1 || locales[0].Code != "en" || !locales[0].IsDefault {
		t.Fatalf("site must start with the default locale en: %+v", locales)
	}

	if rr := env.Request(t, http.MethodPost, base, map[string]any{"code": "fr", "name": "French", "fallback_code": "en"}, &fixtures.Author); rr.Code != http.StatusForbidden {
		t.Fatalf("authors must not manage locales: %d", rr.Code)
	}
	created := env.Request(t, http.MethodPost, base, map[string]any{"code": "fr", "name": "French", "fallback_code": "en"}, &fixtures.SuperAdmin)
	if created.Code != http.StatusCreated {
		t.Fatalf("create locale: %d %s", created.Code, created.Body.String())
	}
	if rr := env.Request(t, http.MethodPost, base, map[string]any{"code": "french"}, &fixtures.SuperAdmin); rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid code: %d", rr.Code)
	}
	if rr := env.Request(t, http.MethodPost, base, map[string]any{"code": "fr"}, &fixtures.SuperAdmin); rr.Code != http.StatusConflict {
		t.Fatalf("duplicate code: %d", rr.Code)
	}
	if rr := env.Request(t, http.MethodPatch, base+"/en", map[string]any{"fallback_code": "fr"}, &fixtures.SuperAdmin); rr.Code != http.StatusBadRequest {
		t.Fatalf("a fallback cycle must be rejected: %d %s", rr.Code, rr.Body.String())
	}

	// A locale content uses cannot be deleted, and neither can the default.
	if _, err := services.NewContentService(env.DB).UpdateContentTypeSettings("site-1", "article", services.ContentTypeSettingsInput{IsLocalized: boolPointer(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := services.NewContentService(env.DB).CreateTranslation("site-1", "article", fixtures.ArticleEntry.ID.String(), fixtures.Editor.ID, "fr"); err != nil {
		t.Fatal(err)
	}
	inUse := env.Request(t, http.MethodDelete, base+"/fr", nil, &fixtures.SuperAdmin)
	if inUse.Code != http.StatusConflict || errorCode(t, inUse) != services.ErrCodeLocaleInUse {
		t.Fatalf("delete a used locale: %d %s", inUse.Code, inUse.Body.String())
	}
	if !strings.Contains(inUse.Body.String(), `"content_entries":1`) {
		t.Fatalf("usage must be reported: %s", inUse.Body.String())
	}
	if rr := env.Request(t, http.MethodDelete, base+"/en", nil, &fixtures.SuperAdmin); rr.Code != http.StatusConflict {
		t.Fatalf("the default locale must not be deleted: %d", rr.Code)
	}

	if rr := env.Request(t, http.MethodPost, base+"/fr/make-default", nil, &fixtures.SuperAdmin); rr.Code != http.StatusOK {
		t.Fatalf("make default: %d %s", rr.Code, rr.Body.String())
	}
	set, err := services.LoadSiteLocaleSet(env.DB, "site-1")
	if err != nil || set.Default != "fr" {
		t.Fatalf("default = %v, %v", set, err)
	}
}

func TestLocalizedContentTranslationsAndFallbackReads(t *testing.T) {
	env, fixtures := setupSeed(t)
	addLocale(t, env, "site-1", "fr", "en")
	addLocale(t, env, "site-1", "de", "")

	entryPath := "/api/admin/site-1/content/article/" + fixtures.ArticleEntry.ID.String()
	if rr := env.Request(t, http.MethodPost, entryPath+"/translations", map[string]any{"locale": "fr"}, &fixtures.Editor); rr.Code != http.StatusBadRequest || errorCode(t, rr) != services.ErrCodeTypeNotLocalized {
		t.Fatalf("translating a type that is not localized: %d %s", rr.Code, rr.Body.String())
	}
	if rr := env.Request(t, http.MethodPatch, "/api/admin/site-1/content-types/article/settings", map[string]any{"is_localized": true}, &fixtures.Admin); rr.Code != http.StatusOK {
		t.Fatalf("enable localization: %d %s", rr.Code, rr.Body.String())
	}

	created := env.Request(t, http.MethodPost, entryPath+"/translations", map[string]any{"locale": "fr"}, &fixtures.Editor)
	if created.Code != http.StatusCreated {
		t.Fatalf("create translation: %d %s", created.Code, created.Body.String())
	}
	var french localizedEntryDetail
	testsupport.DecodeJSON(t, created, &french)
	if french.Entry.Locale != "fr" || french.Entry.Slug != "hello-world" || len(french.Translations) != 2 {
		t.Fatalf("translation = %+v", french)
	}
	if french.DraftVersion == nil || french.DraftVersion.Document["title"] != "Hello World" {
		t.Fatal("the translation must start from the source version")
	}
	if rr := env.Request(t, http.MethodPost, entryPath+"/translations", map[string]any{"locale": "fr"}, &fixtures.Editor); rr.Code != http.StatusConflict || errorCode(t, rr) != services.ErrCodeTranslationExists {
		t.Fatalf("a second fr translation: %d %s", rr.Code, rr.Body.String())
	}

	var listed []models.ContentEntry
	testsupport.DecodeJSON(t, env.Request(t, http.MethodGet, "/api/admin/site-1/content/article?locale=fr", nil, &fixtures.Editor), &listed)
	if len(listed) != 1 || listed[0].LocaleCode != "fr" {
		t.Fatalf("fr list = %+v", listed)
	}
	listed = nil
	testsupport.DecodeJSON(t, env.Request(t, http.MethodGet, "/api/admin/site-1/content/article", nil, &fixtures.Editor), &listed)
	for _, entry := range listed {
		if entry.LocaleCode != "en" {
			t.Fatalf("the default list must hold only en entries: %+v", entry)
		}
	}

	// Before fr is published, a fr read falls back to en.
	var items []publicItem
	items = nil
	testsupport.DecodeJSON(t, publicGet(t, env, "/api/v1/site-1/content/article?locale=fr", fixtures.APIKeySecret, ""), &items)
	if len(items) != 1 || items[0].Locale != "en" || items[0].RequestedLocale != "fr" {
		t.Fatalf("fallback list = %+v", items)
	}
	items = nil
	testsupport.DecodeJSON(t, publicGet(t, env, "/api/v1/site-1/content/article?locale=fr&fallback=false", fixtures.APIKeySecret, ""), &items)
	if len(items) != 0 {
		t.Fatalf("fallback=false must not fall back: %+v", items)
	}
	// de has no fallback of its own, so it ends at the default locale.
	items = nil
	testsupport.DecodeJSON(t, publicGet(t, env, "/api/v1/site-1/content/article?locale=de", fixtures.APIKeySecret, ""), &items)
	if len(items) != 1 || items[0].Locale != "en" {
		t.Fatalf("de list = %+v", items)
	}
	if rr := publicGet(t, env, "/api/v1/site-1/content/article?locale=xx", fixtures.APIKeySecret, ""); rr.Code != http.StatusBadRequest {
		t.Fatalf("unknown locale: %d", rr.Code)
	}

	// Translate and publish fr: fr reads now get it, one item per group.
	document := french.DraftVersion.Document
	document["title"] = "Bonjour le monde"
	saved := env.Request(t, http.MethodPut, "/api/admin/site-1/content/article/"+french.Entry.ID, map[string]any{
		"slug": "bonjour-le-monde", "document": document, "base_version_id": french.DraftVersion.ID,
	}, &fixtures.Editor)
	if saved.Code != http.StatusOK {
		t.Fatalf("save translation: %d %s", saved.Code, saved.Body.String())
	}
	testsupport.DecodeJSON(t, saved, &french)
	published := env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+french.Entry.ID+"/transitions/publish_from_draft", map[string]any{"base_version_id": french.DraftVersion.ID}, &fixtures.Editor)
	if published.Code != http.StatusOK {
		t.Fatalf("publish translation: %d %s", published.Code, published.Body.String())
	}
	items = nil
	testsupport.DecodeJSON(t, publicGet(t, env, "/api/v1/site-1/content/article?locale=fr", fixtures.APIKeySecret, ""), &items)
	if len(items) != 1 || items[0].Locale != "fr" || items[0].DisplayTitle != "Bonjour le monde" || items[0].RequestedLocale != "" {
		t.Fatalf("fr list after publish = %+v", items)
	}
	var item publicItem
	testsupport.DecodeJSON(t, publicGet(t, env, "/api/v1/site-1/content/article/bonjour-le-monde?locale=fr&include=localizations", fixtures.APIKeySecret, ""), &item)
	slugs := map[string]string{}
	for _, localization := range item.Localizations {
		slugs[localization.Locale] = localization.Slug
	}
	if slugs["en"] != "hello-world" || slugs["fr"] != "bonjour-le-monde" {
		t.Fatalf("localizations = %+v", item.Localizations)
	}
	items = nil
	testsupport.DecodeJSON(t, publicGet(t, env, "/api/v1/site-1/content/article", fixtures.APIKeySecret, ""), &items)
	if len(items) != 1 || items[0].Locale != "en" {
		t.Fatalf("en list = %+v", items)
	}

	// Localization cannot be turned off while entries have translations.
	if rr := env.Request(t, http.MethodPatch, "/api/admin/site-1/content-types/article/settings", map[string]any{"is_localized": false}, &fixtures.Admin); rr.Code != http.StatusConflict {
		t.Fatalf("disable localization in use: %d %s", rr.Code, rr.Body.String())
	}
}

func TestSharedFieldsSyncDraftsAndFlagLiveTranslations(t *testing.T) {
	env, fixtures := setupSeed(t)
	addLocale(t, env, "site-1", "fr", "en")
	addLocale(t, env, "site-1", "de", "en")
	content := services.NewContentService(env.DB)
	localized := true
	if _, err := content.CreateOrUpdateContentType("site-1", services.ContentTypeInput{
		Key: "event", Name: "Event", IsPublic: true, TitleField: "title", SlugField: "title", IsLocalized: &localized,
		Schema: models.JSONMap{"fields": []any{
			map[string]any{"key": "title", "label": "Title", "type": "text", "required": true},
			map[string]any{"key": "starts_on", "label": "Starts on", "type": "date", "shared": true},
		}},
	}, true); err != nil {
		t.Fatal(err)
	}
	english, err := content.CreateContentEntry("site-1", "event", fixtures.Editor.ID, services.ContentEntryInput{
		Document: models.JSONMap{"title": "Launch", "starts_on": "2026-01-01"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := content.TransitionContentEntry("site-1", "event", english.Entry.ID.String(), "publish_from_draft", fixtures.Editor.ID, string(models.RoleEditor), true, english.DraftVersion.ID.String(), nil); err != nil {
		t.Fatal(err)
	}
	french, err := content.CreateTranslation("site-1", "event", english.Entry.ID.String(), fixtures.Editor.ID, "fr")
	if err != nil {
		t.Fatal(err)
	}
	german, err := content.CreateTranslation("site-1", "event", english.Entry.ID.String(), fixtures.Editor.ID, "de")
	if err != nil {
		t.Fatal(err)
	}

	changed := models.JSONMap{"title": "Lancement", "starts_on": "2026-02-02"}
	if _, err := content.UpdateContentEntry("site-1", "event", french.Entry.ID.String(), fixtures.Editor.ID, services.ContentEntryInput{
		Document: changed, BaseVersionID: french.DraftVersion.ID.String(),
	}); err != nil {
		t.Fatal(err)
	}

	// The German draft takes the new value in a new version of its own.
	germanAfter, err := content.GetContentEntry("site-1", "event", german.Entry.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if germanAfter.DraftVersion.Document["starts_on"] != "2026-02-02" || germanAfter.DraftVersion.Document["title"] != "Launch" {
		t.Fatalf("german draft = %+v", germanAfter.DraftVersion.Document)
	}
	if germanAfter.DraftVersion.TransitionKind != "shared_sync" {
		t.Fatalf("sync version kind = %s", germanAfter.DraftVersion.TransitionKind)
	}
	// The live English version is never rewritten; it is flagged instead.
	englishAfter, err := content.GetContentEntry("site-1", "event", english.Entry.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if englishAfter.PublishedVersion.Document["starts_on"] != "2026-01-01" || !englishAfter.SharedFieldsStale {
		t.Fatalf("english stale = %v, document %+v", englishAfter.SharedFieldsStale, englishAfter.PublishedVersion.Document)
	}

	// A new revision of the English entry picks up the group's value.
	revised, err := content.TransitionContentEntry("site-1", "event", english.Entry.ID.String(), "start_revision", fixtures.Editor.ID, string(models.RoleEditor), true, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if revised.DraftVersion.Document["starts_on"] != "2026-02-02" {
		t.Fatalf("revision draft = %+v", revised.DraftVersion.Document)
	}
}

func TestContentPreviewRequiresAPIKeyAndToken(t *testing.T) {
	env, fixtures := setupSeed(t)
	sitePath := "/api/admin/sites-management/site-1"
	if rr := env.Request(t, http.MethodPut, sitePath, map[string]any{"preview_url": "http://www.example.com/api/preview"}, &fixtures.SuperAdmin); rr.Code != http.StatusBadRequest {
		t.Fatalf("plain http preview URL: %d", rr.Code)
	}
	// A public site, so the preview middleware itself must demand the key.
	if rr := env.Request(t, http.MethodPut, sitePath, map[string]any{"preview_url": "https://www.example.com/api/preview?source=cms", "api_access_mode": "public"}, &fixtures.SuperAdmin); rr.Code != http.StatusOK {
		t.Fatalf("set preview URL: %d %s", rr.Code, rr.Body.String())
	}

	draft, err := services.NewContentService(env.DB).CreateContentEntry("site-1", "article", fixtures.Author.ID, services.ContentEntryInput{
		Slug: new("coming-soon"),
		Document: models.JSONMap{
			"title":   "Coming soon",
			"content": models.JSONMap{"type": "doc", "content": []interface{}{models.JSONMap{"type": "paragraph"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	entryPath := "/api/admin/site-1/content/article/" + draft.Entry.ID.String()

	var detail localizedEntryDetail
	testsupport.DecodeJSON(t, env.Request(t, http.MethodGet, entryPath, nil, &fixtures.Author), &detail)
	if detail.Preview == nil || detail.Preview.Available || detail.Preview.Reason != services.PreviewUnavailableNoPath {
		t.Fatalf("preview availability = %+v", detail.Preview)
	}
	if rr := env.Request(t, http.MethodPost, entryPath+"/preview", nil, &fixtures.Author); rr.Code != http.StatusConflict {
		t.Fatalf("preview without a path: %d", rr.Code)
	}
	if rr := env.Request(t, http.MethodPatch, "/api/admin/site-1/content-types/article/settings", map[string]any{"preview_path": "https://evil.example.com/{slug}"}, &fixtures.Admin); rr.Code != http.StatusBadRequest {
		t.Fatalf("a preview path must be a path: %d", rr.Code)
	}
	if rr := env.Request(t, http.MethodPatch, "/api/admin/site-1/content-types/article/settings", map[string]any{"preview_path": "/blog/{slug}"}, &fixtures.Admin); rr.Code != http.StatusOK {
		t.Fatalf("set preview path: %d %s", rr.Code, rr.Body.String())
	}

	minted := env.Request(t, http.MethodPost, entryPath+"/preview", nil, &fixtures.Author)
	if minted.Code != http.StatusCreated {
		t.Fatalf("mint preview: %d %s", minted.Code, minted.Body.String())
	}
	var link services.PreviewLink
	testsupport.DecodeJSON(t, minted, &link)
	parsed, err := url.Parse(link.URL)
	if err != nil {
		t.Fatal(err)
	}
	token := parsed.Query().Get("token")
	if parsed.Host != "www.example.com" || parsed.Query().Get("source") != "cms" || !strings.HasPrefix(token, models.PreviewTokenPrefix) {
		t.Fatalf("preview URL = %s", link.URL)
	}
	if time.Until(link.ExpiresAt) > services.PreviewTokenTTL || time.Until(link.ExpiresAt) < services.PreviewTokenTTL-time.Minute {
		t.Fatalf("expires_at = %v", link.ExpiresAt)
	}
	var stored models.ContentPreviewToken
	if err := env.DB.First(&stored, "content_entry_id = ?", draft.Entry.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.TokenHash == token || strings.Contains(stored.TokenHash, models.PreviewTokenPrefix) {
		t.Fatal("only the token hash may be stored")
	}

	slugPath := "/api/v1/site-1/content/article/coming-soon"
	if rr := publicGet(t, env, slugPath, "", token); rr.Code != http.StatusUnauthorized || errorCode(t, rr) != services.ErrCodePreviewRequiresAPIKey {
		t.Fatalf("token without an API key: %d %s", rr.Code, rr.Body.String())
	}
	if rr := publicGet(t, env, slugPath, fixtures.APIKeySecret, ""); rr.Code != http.StatusNotFound {
		t.Fatalf("an unpublished entry without a token: %d", rr.Code)
	}
	previewed := publicGet(t, env, slugPath, fixtures.APIKeySecret, token)
	if previewed.Code != http.StatusOK {
		t.Fatalf("preview read: %d %s", previewed.Code, previewed.Body.String())
	}
	if !strings.Contains(previewed.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("preview must not be cached: %q", previewed.Header().Get("Cache-Control"))
	}
	var item publicItem
	testsupport.DecodeJSON(t, previewed, &item)
	if item.Preview == nil || item.Preview.StageKey != "draft" || item.DisplayTitle != "Coming soon" {
		t.Fatalf("preview item = %+v", item)
	}

	// The token opens only its own entry.
	item = publicItem{}
	testsupport.DecodeJSON(t, publicGet(t, env, "/api/v1/site-1/content/article/hello-world", fixtures.APIKeySecret, token), &item)
	if item.Preview != nil {
		t.Fatal("another entry must be served as published")
	}

	session := publicGet(t, env, "/api/v1/site-1/preview", fixtures.APIKeySecret, token)
	if session.Code != http.StatusOK {
		t.Fatalf("preview session: %d %s", session.Code, session.Body.String())
	}
	var info services.PreviewSessionInfo
	testsupport.DecodeJSON(t, session, &info)
	if info.Path != "/blog/coming-soon" || info.EntryID != draft.Entry.ID.String() {
		t.Fatalf("session = %+v", info)
	}

	if err := env.DB.Model(&stored).Update("expires_at", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if rr := publicGet(t, env, slugPath, fixtures.APIKeySecret, token); rr.Code != http.StatusUnauthorized || errorCode(t, rr) != services.ErrCodePreviewTokenInvalid {
		t.Fatalf("expired token: %d %s", rr.Code, rr.Body.String())
	}
}

func TestPublicFormLocalizedDefinitionAndSubmission(t *testing.T) {
	env, fixtures := setupSeed(t)
	addLocale(t, env, "site-1", "fr", "en")
	translationPath := "/api/admin/site-1/forms/" + fixtures.Form.ID.String() + "/translations/fr"
	if rr := env.Request(t, http.MethodPut, translationPath, map[string]any{"fields": map[string]any{"phone": map[string]any{"label": "Téléphone"}}}, &fixtures.Admin); rr.Code != http.StatusBadRequest {
		t.Fatalf("a translation for an unknown field: %d %s", rr.Code, rr.Body.String())
	}
	if rr := env.Request(t, http.MethodPut, translationPath, map[string]any{"fields": map[string]any{"name": map[string]any{"label": "Nom"}}}, &fixtures.Admin); rr.Code != http.StatusOK {
		t.Fatalf("save form translation: %d %s", rr.Code, rr.Body.String())
	}

	var form services.PublicFormDefinition
	testsupport.DecodeJSON(t, publicGet(t, env, "/api/v1/site-1/form/contact?locale=fr", fixtures.APIKeySecret, ""), &form)
	labels := map[string]string{}
	for _, field := range form.Fields {
		labels[field.Key] = field.Label
	}
	if form.Locale != "fr" || labels["name"] != "Nom" || labels["email"] != "Email" {
		t.Fatalf("form = %+v", form)
	}

	submitted := env.Request(t, http.MethodPost, "/api/v1/site-1/form/contact?locale=fr", map[string]any{"name": "Ada", "email": "ada@example.com"}, nil)
	if submitted.Code != http.StatusCreated {
		t.Fatalf("submit: %d %s", submitted.Code, submitted.Body.String())
	}
	var result struct {
		ID string `json:"id"`
	}
	testsupport.DecodeJSON(t, submitted, &result)
	var response models.FormResponse
	if err := env.DB.First(&response, "id = ?", result.ID).Error; err != nil {
		t.Fatal(err)
	}
	if response.LocaleCode == nil || *response.LocaleCode != "fr" {
		t.Fatalf("submission locale = %v", response.LocaleCode)
	}

	invalid := env.Request(t, http.MethodPost, "/api/v1/site-1/form/contact", map[string]any{"name": "Ada", "email": "not-an-email"}, nil)
	if invalid.Code != http.StatusUnprocessableEntity || !strings.Contains(invalid.Body.String(), `"reason":"invalid_email"`) {
		t.Fatalf("validation reason: %d %s", invalid.Code, invalid.Body.String())
	}
}

func boolPointer(value bool) *bool {
	return &value
}
