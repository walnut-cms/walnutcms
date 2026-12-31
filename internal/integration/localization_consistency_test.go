package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

// eventSchema is a localized type with a title and a start date that is the
// same in every language unless shared is false.
func saveEventType(t *testing.T, content *services.ContentService, localized bool, shared bool, required bool) {
	t.Helper()
	date := map[string]any{"key": "starts_on", "label": "Starts on", "type": "date"}
	if shared {
		date["shared"] = true
	}
	if required {
		date["required"] = true
	}
	if _, err := content.CreateOrUpdateContentType("site-1", services.ContentTypeInput{
		Key: "event", Name: "Event", IsPublic: true, TitleField: "title", SlugField: "title", IsLocalized: &localized,
		Schema: models.JSONMap{"fields": []any{
			map[string]any{"key": "title", "label": "Title", "type": "text", "required": true}, date,
		}},
		Taxonomies: []services.ContentTypeTaxonomyInput{{TaxonomyKey: "topic", IsMultiple: true}},
	}, true); err != nil {
		t.Fatal(err)
	}
}

func setupEvents(t *testing.T) (*testsupport.TestEnv, testsupport.Fixtures, *services.ContentService) {
	t.Helper()
	env, fixtures := setupSeed(t)
	addLocale(t, env, "site-1", "fr", "en")
	addLocale(t, env, "site-1", "fr-CA", "fr")
	content := services.NewContentService(env.DB)
	if _, err := content.CreateOrUpdateTaxonomy("site-1", services.TaxonomyInput{Key: "topic", Name: "Topic", Mode: "flat"}); err != nil {
		t.Fatal(err)
	}
	saveEventType(t, content, true, true, false)
	return env, fixtures, content
}

func newEvent(t *testing.T, content *services.ContentService, userID string, input services.ContentEntryInput) *services.ContentEntryDetail {
	t.Helper()
	detail, err := content.CreateContentEntry("site-1", "event", userID, input)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

func saveEvent(content *services.ContentService, userID string, detail *services.ContentEntryDetail, document models.JSONMap) (*services.ContentEntryDetail, error) {
	return content.UpdateContentEntry("site-1", "event", detail.Entry.ID.String(), userID, services.ContentEntryInput{
		Slug: &detail.Entry.Slug, Document: document, BaseVersionID: detail.DraftVersion.ID.String(),
	})
}

func readEvent(t *testing.T, content *services.ContentService, detail *services.ContentEntryDetail) *services.ContentEntryDetail {
	t.Helper()
	fresh, err := content.GetContentEntry("site-1", "event", detail.Entry.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	return fresh
}

func publishEvent(t *testing.T, content *services.ContentService, userID string, detail *services.ContentEntryDetail) *services.ContentEntryDetail {
	t.Helper()
	published, err := content.TransitionContentEntry("site-1", "event", detail.Entry.ID.String(), "publish_from_draft", userID, string(models.RoleEditor), true, detail.DraftVersion.ID.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return published
}

func wantErrorCode(t *testing.T, err error, code string) {
	t.Helper()
	typed, ok := apperror.As(err)
	if !ok || typed.Code() != code {
		t.Fatalf("error = %v, want code %s", err, code)
	}
}

func startsOn(detail *services.ContentEntryDetail) any {
	return detail.DraftVersion.Document["starts_on"]
}

func TestRestoringAVersionKeepsTheCurrentSharedValues(t *testing.T) {
	_, fixtures, content := setupEvents(t)
	user := fixtures.Editor.ID
	english := newEvent(t, content, user, services.ContentEntryInput{Document: models.JSONMap{"title": "Launch", "starts_on": "2026-01-01"}})
	first := english.DraftVersion.ID.String()
	french, err := content.CreateTranslation("site-1", "event", english.Entry.ID.String(), user, "fr")
	if err != nil {
		t.Fatal(err)
	}
	if english, err = saveEvent(content, user, readEvent(t, content, english), models.JSONMap{"title": "Launch day", "starts_on": "2026-02-02"}); err != nil {
		t.Fatal(err)
	}
	restored, err := content.RestoreVersion("site-1", "event", english.Entry.ID.String(), first, user)
	if err != nil {
		t.Fatal(err)
	}
	if restored.DraftVersion.Document["title"] != "Launch" || startsOn(restored) != "2026-02-02" {
		t.Fatalf("restored document = %+v", restored.DraftVersion.Document)
	}
	if _, err := saveEvent(content, user, restored, models.JSONMap{"title": "Launch again", "starts_on": startsOn(restored)}); err != nil {
		t.Fatal(err)
	}
	if got := startsOn(readEvent(t, content, french)); got != "2026-02-02" {
		t.Fatalf("a title-only save after a restore changed the French date to %v", got)
	}
}

func TestDeletedTermsDoNotBlockNewVersions(t *testing.T) {
	_, fixtures, content := setupEvents(t)
	user := fixtures.Editor.ID
	terms := map[string][]string{}
	for _, name := range []string{"Kept", "Deleted"} {
		term, err := content.CreateTerm("site-1", "topic", services.TaxonomyTermInput{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		terms[name] = []string{term.ID.String()}
	}
	english := newEvent(t, content, user, services.ContentEntryInput{
		Document:        models.JSONMap{"title": "Launch", "starts_on": "2026-01-01"},
		TaxonomyTermIDs: map[string][]string{"topic": {terms["Kept"][0], terms["Deleted"][0]}},
	})
	french, err := content.CreateTranslation("site-1", "event", english.Entry.ID.String(), user, "fr")
	if err != nil {
		t.Fatal(err)
	}
	if err := content.DeleteTerm("site-1", "topic", terms["Deleted"][0]); err != nil {
		t.Fatal(err)
	}
	// Saving French copies the English draft into a new version.
	if _, err := saveEvent(content, user, french, models.JSONMap{"title": "Lancement", "starts_on": "2026-03-03"}); err != nil {
		t.Fatalf("a deleted term blocked a save in another language: %v", err)
	}
	english = readEvent(t, content, english)
	if startsOn(english) != "2026-03-03" || len(english.DraftTaxonomies["topic"]) != 1 {
		t.Fatalf("english draft = %+v, terms %+v", english.DraftVersion.Document, english.DraftTaxonomies)
	}
	if published := publishEvent(t, content, user, english); len(published.PublishedTaxonomies["topic"]) != 1 {
		t.Fatalf("published terms = %+v", published.PublishedTaxonomies)
	}
}

func TestArchivedTranslationsCannotChangeLiveOnes(t *testing.T) {
	_, fixtures, content := setupEvents(t)
	user := fixtures.Editor.ID
	english := newEvent(t, content, user, services.ContentEntryInput{Document: models.JSONMap{"title": "Launch", "starts_on": "2026-01-01"}})
	french, err := content.CreateTranslation("site-1", "event", english.Entry.ID.String(), user, "fr")
	if err != nil {
		t.Fatal(err)
	}
	if err := content.ArchiveContentEntry("site-1", "event", english.Entry.ID.String()); err != nil {
		t.Fatal(err)
	}
	if french, err = saveEvent(content, user, french, models.JSONMap{"title": "Lancement", "starts_on": "2026-09-09"}); err != nil {
		t.Fatal(err)
	}

	_, err = saveEvent(content, user, english, models.JSONMap{"title": "Launch", "starts_on": "2026-01-01"})
	wantErrorCode(t, err, services.ErrCodeEntryArchived)
	_, err = content.TransitionContentEntry("site-1", "event", english.Entry.ID.String(), "publish_from_draft", user, string(models.RoleEditor), true, english.DraftVersion.ID.String(), nil)
	wantErrorCode(t, err, services.ErrCodeEntryArchived)
	_, err = content.RestoreVersion("site-1", "event", english.Entry.ID.String(), english.DraftVersion.ID.String(), user)
	wantErrorCode(t, err, services.ErrCodeEntryArchived)

	// Restored, the English draft takes the date French set meanwhile.
	if err := content.RestoreArchivedContentEntry("site-1", "event", english.Entry.ID.String(), user); err != nil {
		t.Fatal(err)
	}
	english = readEvent(t, content, english)
	if startsOn(english) != "2026-09-09" {
		t.Fatalf("restored draft date = %v", startsOn(english))
	}
	if _, err := saveEvent(content, user, english, models.JSONMap{"title": "Launch party", "starts_on": startsOn(english)}); err != nil {
		t.Fatal(err)
	}
	if got := startsOn(readEvent(t, content, french)); got != "2026-09-09" {
		t.Fatalf("French date = %v", got)
	}
}

func TestSharingAFieldAgainDoesNotBringBackItsOldValue(t *testing.T) {
	_, fixtures, content := setupEvents(t)
	user := fixtures.Editor.ID
	english := newEvent(t, content, user, services.ContentEntryInput{Document: models.JSONMap{"title": "Launch", "starts_on": "2026-01-01"}})
	saveEventType(t, content, true, false, false)
	english, err := saveEvent(content, user, english, models.JSONMap{"title": "Launch", "starts_on": "2026-05-05"})
	if err != nil {
		t.Fatal(err)
	}
	saveEventType(t, content, true, true, false)
	// The field is left out, so its value must come from the source entry.
	french := newEvent(t, content, user, services.ContentEntryInput{
		Document: models.JSONMap{"title": "Lancement"}, Locale: "fr", TranslationOf: english.Entry.ID.String(),
	})
	if startsOn(french) != "2026-05-05" || startsOn(readEvent(t, content, english)) != "2026-05-05" {
		t.Fatalf("dates = fr %v, en %v", startsOn(french), startsOn(readEvent(t, content, english)))
	}
}

func TestTranslationInheritsARequiredSharedField(t *testing.T) {
	_, fixtures, content := setupEvents(t)
	saveEventType(t, content, true, true, true)
	english := newEvent(t, content, fixtures.Editor.ID, services.ContentEntryInput{Document: models.JSONMap{"title": "Launch", "starts_on": "2026-01-01"}})
	french := newEvent(t, content, fixtures.Editor.ID, services.ContentEntryInput{
		Document: models.JSONMap{"title": "Lancement"}, Locale: "fr", TranslationOf: english.Entry.ID.String(),
	})
	if startsOn(french) != "2026-01-01" {
		t.Fatalf("French date = %v", startsOn(french))
	}
}

func TestDeletingAnEntryNeverTakesANewTranslationWithIt(t *testing.T) {
	env, fixtures, content := setupEvents(t)
	user := fixtures.Editor.ID
	english := newEvent(t, content, user, services.ContentEntryInput{Document: models.JSONMap{"title": "Launch", "starts_on": "2026-01-01"}})
	if err := content.ArchiveContentEntry("site-1", "event", english.Entry.ID.String()); err != nil {
		t.Fatal(err)
	}

	// Another editor's translation is being created: it holds the group and
	// has inserted its entry, but has not committed.
	tx := env.DB.Begin()
	defer tx.Rollback()
	if err := tx.Exec("SELECT 1 FROM content_translation_groups WHERE id = ? FOR UPDATE", english.Entry.TranslationGroupID).Error; err != nil {
		t.Fatal(err)
	}
	french := models.ContentEntry{
		SiteID: "site-1", ContentTypeID: english.Entry.ContentTypeID, LocaleCode: "fr", TranslationGroupID: english.Entry.TranslationGroupID,
		Slug: "lancement", CurrentStageKey: "draft", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := tx.Create(&french).Error; err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() { deleted <- content.DeleteContentEntry("site-1", "event", english.Entry.ID.String(), true) }()
	select {
	case err := <-deleted:
		t.Fatalf("the delete did not wait for the translation: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; err != nil {
		t.Fatal(err)
	}
	var survivors int64
	if err := env.DB.Model(&models.ContentEntry{}).Where("id = ?", french.ID).Count(&survivors).Error; err != nil || survivors != 1 {
		t.Fatalf("translation survived = %d, %v", survivors, err)
	}
}

func TestUnrelatedEntriesNeverShareASlug(t *testing.T) {
	env, fixtures, content := setupEvents(t)
	user := fixtures.Editor.ID
	english := newEvent(t, content, user, services.ContentEntryInput{Slug: new("about"), Document: models.JSONMap{"title": "About"}})
	translation, err := content.CreateTranslation("site-1", "event", english.Entry.ID.String(), user, "fr")
	if err != nil {
		t.Fatal(err)
	}
	if translation.Entry.Slug != "about" {
		t.Fatalf("a translation may share its source's slug, got %s", translation.Entry.Slug)
	}
	unrelated := newEvent(t, content, user, services.ContentEntryInput{Slug: new("about"), Locale: "fr-CA", Document: models.JSONMap{"title": "Autre"}})
	if unrelated.Entry.Slug == "about" {
		t.Fatal("an unrelated entry in another language took the same slug")
	}

	// The same holds on a type that is not localized after the site's default
	// locale changes.
	saveEventTypeNamed := func(localized bool) {
		if _, err := content.CreateOrUpdateContentType("site-1", services.ContentTypeInput{
			Key: "page", Name: "Page", IsPublic: true, TitleField: "title", IsLocalized: &localized,
			Schema: models.JSONMap{"fields": []any{map[string]any{"key": "title", "label": "Title", "type": "text"}}},
		}, true); err != nil {
			t.Fatal(err)
		}
	}
	saveEventTypeNamed(false)
	page := services.ContentEntryInput{Slug: new("contact"), Document: models.JSONMap{"title": "Contact"}}
	if _, err := content.CreateContentEntry("site-1", "page", user, page); err != nil {
		t.Fatal(err)
	}
	if err := services.NewLocaleService(env.DB).MakeDefault("site-1", "fr"); err != nil {
		t.Fatal(err)
	}
	second, err := content.CreateContentEntry("site-1", "page", user, page)
	if err != nil {
		t.Fatal(err)
	}
	if second.Entry.Slug == "contact" {
		t.Fatal("two entries of a type that is not localized share a slug")
	}
}

func TestSlugLookupServesTheTranslationAListWould(t *testing.T) {
	env, fixtures, content := setupEvents(t)
	user := fixtures.Editor.ID
	english := publishEvent(t, content, user, newEvent(t, content, user, services.ContentEntryInput{Slug: new("hello-world"), Document: models.JSONMap{"title": "Hello"}}))
	french := newEvent(t, content, user, services.ContentEntryInput{
		Slug: new("bonjour-le-monde"), Document: models.JSONMap{"title": "Bonjour"}, Locale: "fr", TranslationOf: english.Entry.ID.String(),
	})
	publishEvent(t, content, user, french)

	read := func(query string) publicItem {
		t.Helper()
		rr := publicGet(t, env, "/api/v1/site-1/content/event/"+query, fixtures.APIKeySecret, "")
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", query, rr.Code, rr.Body.String())
		}
		var item publicItem
		testsupport.DecodeJSON(t, rr, &item)
		return item
	}
	if item := read("hello-world?locale=fr-CA&include=media,%20localizations"); item.Slug != "bonjour-le-monde" || item.Locale != "fr" || item.RequestedLocale != "fr-CA" || len(item.Localizations) != 2 {
		t.Fatalf("fallback slug = %+v", item)
	}
	if item := read("hello-world"); item.Locale != "en" {
		t.Fatalf("default read = %+v", item)
	}
	// A slug of a language outside the chain stays unknown.
	if rr := publicGet(t, env, "/api/v1/site-1/content/event/bonjour-le-monde", fixtures.APIKeySecret, ""); rr.Code != http.StatusNotFound {
		t.Fatalf("a French slug in an English read: %d", rr.Code)
	}
}

func TestPartialTranslationsKeepTheFallbackText(t *testing.T) {
	env, fixtures, content := setupEvents(t)
	translations := services.NewTranslationService(env.DB)
	term, err := content.CreateTerm("site-1", "topic", services.TaxonomyTermInput{Name: "News", Description: "All the news"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := translations.PutTermTranslation("site-1", "topic", term.ID.String(), "fr", services.TermTranslationInput{Name: "Actualités"}); err != nil {
		t.Fatal(err)
	}
	if _, err := translations.PutTermTranslation("site-1", "missing", term.ID.String(), "fr", services.TermTranslationInput{Name: "x"}); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("a term under another taxonomy's path: %v", err)
	}
	publishEvent(t, content, fixtures.Editor.ID, newEvent(t, content, fixtures.Editor.ID, services.ContentEntryInput{
		Slug: new("launch"), Document: models.JSONMap{"title": "Launch"}, TaxonomyTermIDs: map[string][]string{"topic": {term.ID.String()}},
	}))
	var item struct {
		Taxonomies map[string][]models.TaxonomyTerm `json:"taxonomies"`
	}
	testsupport.DecodeJSON(t, publicGet(t, env, "/api/v1/site-1/content/event/launch?locale=fr&include=taxonomies", fixtures.APIKeySecret, ""), &item)
	if topics := item.Taxonomies["topic"]; len(topics) != 1 || topics[0].Name != "Actualités" || topics[0].Description != "All the news" {
		t.Fatalf("term = %+v", item.Taxonomies)
	}
}

func TestDefaultLocaleHasNoFallback(t *testing.T) {
	env, fixtures := setupSeed(t)
	addLocale(t, env, "site-1", "fr", "en")
	locales := services.NewLocaleService(env.DB)
	if err := locales.MakeDefault("site-1", "fr"); err != nil {
		t.Fatal(err)
	}
	english := "en"
	if _, err := locales.Update("site-1", "fr", services.SiteLocalePatch{FallbackCode: &english, FallbackSet: true}); err == nil {
		t.Fatal("the default locale accepted a fallback")
	}
	if _, err := locales.Usage("site-1", "xx"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("usage of an unknown locale: %v", err)
	}
	if _, err := locales.Create("site-1", services.SiteLocaleInput{Code: "all"}); err == nil {
		t.Fatal("the list filter \"all\" was accepted as a locale")
	}
	addLocale(t, env, "site-1", "de", "fr")

	// Deleting a language is recorded on the site, not as deleting the site.
	if rr := env.Request(t, http.MethodDelete, "/api/admin/sites-management/site-1/locales/de", nil, &fixtures.SuperAdmin); rr.Code != http.StatusNoContent {
		t.Fatalf("delete locale: %d %s", rr.Code, rr.Body.String())
	}
	var log models.AuditLog
	if err := env.DB.Where("action = ? AND entity_type = ?", "delete", "site_locale").First(&log).Error; err != nil {
		t.Fatalf("no audit entry for the language: %v", err)
	}
	if log.EntityID != "de" || log.SiteID == nil || *log.SiteID != "site-1" {
		t.Fatalf("audit entry = %+v", log)
	}
	if rr := env.Request(t, http.MethodPost, "/api/admin/sites-management/site-1/locales/en/make-default", nil, &fixtures.SuperAdmin); rr.Code != http.StatusOK {
		t.Fatalf("make default: %d %s", rr.Code, rr.Body.String())
	}
	if rr := env.Request(t, http.MethodDelete, "/api/admin/sites-management/site-1/locales/fr", nil, &fixtures.SuperAdmin); rr.Code != http.StatusNoContent {
		t.Fatalf("a hidden fallback kept the old default: %d %s", rr.Code, rr.Body.String())
	}
}

func previewToken(t *testing.T, content *services.ContentService, entryID string, userID string) string {
	t.Helper()
	link, _, err := content.CreatePreviewLink("site-1", "event", entryID, userID)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(link.URL)
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Query().Get("token")
}

func allowPreview(t *testing.T, env *testsupport.TestEnv, content *services.ContentService) {
	t.Helper()
	if err := env.DB.Model(&models.Site{}).Where("id = ?", "site-1").Update("preview_url", "https://www.example.com/api/preview").Error; err != nil {
		t.Fatal(err)
	}
	path := "/events/{slug}"
	if _, err := content.UpdateContentTypeSettings("site-1", "event", services.ContentTypeSettingsInput{PreviewPath: &path}); err != nil {
		t.Fatal(err)
	}
}

func TestPreviewFollowsTheRequestedLocale(t *testing.T) {
	env, fixtures, content := setupEvents(t)
	user := fixtures.Editor.ID
	allowPreview(t, env, content)
	// Both languages use the slug "about"; only French is published.
	english := newEvent(t, content, user, services.ContentEntryInput{Slug: new("about"), Document: models.JSONMap{"title": "About"}})
	french, err := content.CreateTranslation("site-1", "event", english.Entry.ID.String(), user, "fr")
	if err != nil {
		t.Fatal(err)
	}
	publishEvent(t, content, user, french)
	english = readEvent(t, content, english)
	token := previewToken(t, content, english.Entry.ID.String(), user)

	for _, test := range []struct {
		query   string
		locale  string
		preview bool
	}{
		{"about", "en", true},
		{"about?locale=en", "en", true},
		{"about?locale=fr", "fr", false},
		{"about?locale=fr&fallback=false", "fr", false},
		{"about?locale=fr-CA", "fr", false},
	} {
		rr := publicGet(t, env, "/api/v1/site-1/content/event/"+test.query, fixtures.APIKeySecret, token)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", test.query, rr.Code, rr.Body.String())
		}
		var item publicItem
		testsupport.DecodeJSON(t, rr, &item)
		if item.Locale != test.locale || (item.Preview != nil) != test.preview {
			t.Fatalf("%s: locale %s, preview %v", test.query, item.Locale, item.Preview)
		}
	}
	if rr := publicGet(t, env, "/api/v1/site-1/content/event/about", fixtures.APIKeySecret, ""); !strings.Contains(strings.Join(rr.Header().Values("Vary"), ","), "X-Preview-Token") {
		t.Fatalf("published reads must vary on the preview token: %v", rr.Header().Values("Vary"))
	}
}

func TestPreviewShowsTheDraftsDate(t *testing.T) {
	env, fixtures, content := setupEvents(t)
	user := fixtures.Editor.ID
	allowPreview(t, env, content)
	event := publishEvent(t, content, user, newEvent(t, content, user, services.ContentEntryInput{Slug: new("about"), Document: models.JSONMap{"title": "About"}}))
	id := event.Entry.ID.String()
	previewed := func() *time.Time {
		t.Helper()
		var item services.PublicContentItem
		testsupport.DecodeJSON(t, publicGet(t, env, "/api/v1/site-1/content/event/about", fixtures.APIKeySecret, previewToken(t, content, id, user)), &item)
		if item.Preview == nil {
			t.Fatal("the read was not a preview")
		}
		return item.PublishedAt
	}

	// A date set by hand shows in the preview before it is live.
	entryDetail(t, env.Request(t, http.MethodPost, "/api/admin/site-1/content/event/"+id+"/transitions/start_revision", map[string]string{}, &fixtures.Editor), http.StatusOK)
	date := time.Date(2018, 2, 1, 0, 0, 0, 0, time.UTC)
	entryDetail(t, saveDraft(t, env, &fixtures.Editor, "event", event.Entry.ID, map[string]any{"published_at": date}), http.StatusOK)
	if got := previewed(); got == nil || !got.Equal(date) {
		t.Fatalf("previewed date = %v, want %v", got, date)
	}
	// Clearing it goes back to when the entry was first published.
	entryDetail(t, saveDraft(t, env, &fixtures.Editor, "event", event.Entry.ID, map[string]any{"published_at": nil}), http.StatusOK)
	if got := previewed(); got == nil || !got.Equal(*event.Entry.FirstPublishedAt) {
		t.Fatalf("previewed date = %v, want %v", got, event.Entry.FirstPublishedAt)
	}
}

func TestPreviewEndsWithItsEditorsAccess(t *testing.T) {
	env, fixtures, content := setupEvents(t)
	allowPreview(t, env, content)
	draft := newEvent(t, content, fixtures.Editor.ID, services.ContentEntryInput{Slug: new("soon"), Document: models.JSONMap{"title": "Soon"}})
	token := previewToken(t, content, draft.Entry.ID.String(), fixtures.Editor.ID)
	status := func() int {
		t.Helper()
		return publicGet(t, env, "/api/v1/site-1/preview", fixtures.APIKeySecret, token).Code
	}
	if got := status(); got != http.StatusOK {
		t.Fatalf("preview = %d", got)
	}
	private := func(public bool) {
		if err := env.DB.Model(&models.ContentType{}).Where("site_id = ? AND key = ?", "site-1", "event").Update("is_public", public).Error; err != nil {
			t.Fatal(err)
		}
	}
	private(false)
	if got := status(); got != http.StatusUnauthorized {
		t.Fatalf("preview of a private type = %d", got)
	}
	private(true)
	if err := env.DB.Model(&models.UserSite{}).Where("user_id = ? AND site_id = ?", fixtures.Editor.ID, "site-1").Update("role", "no-content-role").Error; err != nil {
		t.Fatal(err)
	}
	if got := status(); got != http.StatusUnauthorized {
		t.Fatalf("preview after losing content:view = %d", got)
	}
}

func TestGraphQLReadsLocalesAndPreviews(t *testing.T) {
	env, fixtures, content := setupEvents(t)
	user := fixtures.Editor.ID
	allowPreview(t, env, content)
	if rr := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1/api-behavior", map[string]any{"api_mode_override": "both"}, &fixtures.SuperAdmin); rr.Code != http.StatusOK {
		t.Fatalf("enable GraphQL: %d %s", rr.Code, rr.Body.String())
	}
	english := publishEvent(t, content, user, newEvent(t, content, user, services.ContentEntryInput{Slug: new("hello"), Document: models.JSONMap{"title": "Hello"}}))
	publishEvent(t, content, user, newEvent(t, content, user, services.ContentEntryInput{
		Slug: new("bonjour"), Document: models.JSONMap{"title": "Bonjour"}, Locale: "fr", TranslationOf: english.Entry.ID.String(),
	}))
	draft := newEvent(t, content, user, services.ContentEntryInput{Slug: new("soon"), Document: models.JSONMap{"title": "Soon"}})

	query := func(body string, token string) string {
		t.Helper()
		encoded, err := json.Marshal(map[string]string{"query": body})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/site-1/graphql", bytes.NewReader(encoded))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+fixtures.APIKeySecret)
		if token != "" {
			req.Header.Set("X-Preview-Token", token)
		}
		rr := httptest.NewRecorder()
		env.Router.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), "\"errors\"") {
			t.Fatalf("%s: %d %s", body, rr.Code, rr.Body.String())
		}
		return rr.Body.String()
	}
	for _, want := range []string{`"locale":"fr"`, `"requestedLocale":"fr-CA"`, `"slug":"bonjour"`} {
		body := query(`{ publicContentBySlug(typeKey: "event", slug: "hello", locale: "fr-CA", include: ["localizations"]) { slug locale requestedLocale localizations { locale slug } } }`, "")
		if !strings.Contains(body, want) {
			t.Fatalf("fallback read misses %s: %s", want, body)
		}
	}
	if body := query(`{ locales { code isDefault fallbackCode } }`, ""); !strings.Contains(body, `"code":"fr-CA"`) {
		t.Fatalf("locales = %s", body)
	}

	soon := `{ publicContentBySlug(typeKey: "event", slug: "soon") { displayTitle preview { stageKey } } }`
	if body := query(soon, ""); strings.Contains(body, "Soon") {
		t.Fatalf("a draft without a token: %s", body)
	}
	token := previewToken(t, content, draft.Entry.ID.String(), user)
	if body := query(soon, token); !strings.Contains(body, `"stageKey":"draft"`) {
		t.Fatalf("preview read = %s", body)
	}
	if body := query(`{ preview { slug path } }`, token); !strings.Contains(body, `"path":"/events/soon"`) {
		t.Fatalf("preview session = %s", body)
	}
}

func TestCreatingATranslationRequiresReadingItsSource(t *testing.T) {
	env, fixtures, content := setupEvents(t)
	english := newEvent(t, content, fixtures.Editor.ID, services.ContentEntryInput{Document: models.JSONMap{"title": "Launch", "starts_on": "2026-01-01"}})
	assign := func(permissions ...string) {
		t.Helper()
		name := "Writer " + strings.ReplaceAll(strings.Join(permissions, " "), ":", " ")
		key := strings.ReplaceAll(strings.ToLower(name), " ", "_")
		if rr := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]any{"name": name, "permissions": permissions}, &fixtures.SuperAdmin); rr.Code != http.StatusCreated {
			t.Fatalf("create role: %d %s", rr.Code, rr.Body.String())
		}
		if err := env.DB.Model(&models.UserSite{}).Where("user_id = ? AND site_id = ?", fixtures.Author.ID, "site-1").Update("role", key).Error; err != nil {
			t.Fatal(err)
		}
	}
	input := map[string]any{"document": map[string]any{"title": "Lancement"}, "locale": "fr", "translation_of": english.Entry.ID.String()}
	assign("content:create")
	if rr := env.Request(t, http.MethodPost, "/api/admin/site-1/content/event", input, &fixtures.Author); rr.Code != http.StatusForbidden {
		t.Fatalf("without content:view: %d %s", rr.Code, rr.Body.String())
	}
	assign("content:create", "content:view")
	if rr := env.Request(t, http.MethodPost, "/api/admin/site-1/content/event", input, &fixtures.Author); rr.Code != http.StatusCreated {
		t.Fatalf("with content:view: %d %s", rr.Code, rr.Body.String())
	}
}

func TestArchivedCountCoversEveryLanguage(t *testing.T) {
	_, fixtures, content := setupEvents(t)
	user := fixtures.Editor.ID
	english := newEvent(t, content, user, services.ContentEntryInput{Document: models.JSONMap{"title": "Launch"}})
	french, err := content.CreateTranslation("site-1", "event", english.Entry.ID.String(), user, "fr")
	if err != nil {
		t.Fatal(err)
	}
	if err := content.ArchiveContentEntry("site-1", "event", french.Entry.ID.String()); err != nil {
		t.Fatal(err)
	}
	stats, err := content.ContentStats("site-1", "event", "en")
	if err != nil {
		t.Fatal(err)
	}
	if stats.All != 1 || stats.Archived != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}
