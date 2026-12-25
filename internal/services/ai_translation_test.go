package services

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
)

var testLocales = aiLocalePair{
	source: models.SiteLocale{Code: "en", Name: "English"},
	target: models.SiteLocale{Code: "fr", Name: "French"},
}

func fakeTranslator(transform func(id string, format string, text string) string) aiGenerateFunc {
	return func(_ context.Context, request plugins.AIRequest) (map[string]interface{}, error) {
		items, _ := request.Input["items"].([]translationUnit)
		answers := make([]interface{}, 0, len(items))
		for _, item := range items {
			answers = append(answers, map[string]interface{}{"id": item.ID, "text": transform(item.ID, item.Format, item.Text)})
		}
		return map[string]interface{}{"items": answers}, nil
	}
}

func translationTestFields() []models.ContentField {
	return []models.ContentField{
		{Key: "title", Type: "text"},
		{Key: "slug", Type: "text"},
		{Key: "sku", Type: "text", Pattern: "^[A-Z0-9-]+$"},
		{Key: "venue", Type: "text", Shared: true},
		{Key: "body", Type: "rich_text"},
		{Key: "views", Type: "number"},
		{Key: "sections", Type: "block_list", Blocks: []models.ContentBlock{{Key: "quote", Label: "Quote", Fields: []models.ContentField{
			{Key: "text", Type: "textarea"},
			{Key: "cite", Type: "text"},
		}}}},
	}
}

func translationTestDocument() models.JSONMap {
	return models.JSONMap{
		"title": "Hello",
		"slug":  "hello",
		"sku":   "AB-1",
		"venue": "Main hall",
		"views": float64(3),
		"body": map[string]interface{}{"type": "doc", "content": []interface{}{
			map[string]interface{}{"type": "heading", "attrs": map[string]interface{}{"level": float64(2)}, "content": []interface{}{map[string]interface{}{"type": "text", "text": "Intro"}}},
			map[string]interface{}{"type": "paragraph", "content": []interface{}{map[string]interface{}{"type": "text", "text": "Welcome to the show."}}},
			map[string]interface{}{"type": "image", "attrs": map[string]interface{}{"src": "https://cdn.example.com/a.png", "alt": "A stage", "assetId": "asset-1"}},
		}},
		"sections": []interface{}{
			map[string]interface{}{"_blockType": "quote", "text": "Be kind", "cite": "Ada"},
			map[string]interface{}{"_blockType": "unknown", "text": "left alone"},
		},
	}
}

func TestTranslateDocumentTranslatesOnlyLanguageFields(t *testing.T) {
	var sent []string
	generate := fakeTranslator(func(_ string, _ string, text string) string {
		sent = append(sent, text)
		return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(text,
			"Hello", "Bonjour"), "Intro", "Introduction"), "Welcome to the show.", "Bienvenue au spectacle."), "A stage", "Une scène"), "Be kind", "Soyez gentil")
	})
	document := translationTestDocument()
	result, err := translateDocument(context.Background(), generate, testLocales, translationTestFields(), "slug", document)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.FailedFields) != 0 {
		t.Fatalf("unexpected failures: %+v", result.FailedFields)
	}
	for _, text := range sent {
		if strings.Contains(text, "AB-1") || strings.Contains(text, "Main hall") || text == "hello" || strings.Contains(text, "left alone") {
			t.Fatalf("a field that is not language was sent: %q", text)
		}
	}
	if result.Fields["title"] != "Bonjour" {
		t.Fatalf("title = %v", result.Fields["title"])
	}
	for _, key := range []string{"slug", "sku", "venue", "views"} {
		if _, ok := result.Fields[key]; ok {
			t.Fatalf("%s must not be returned", key)
		}
	}
	body := result.Fields["body"].(map[string]interface{})
	blocks := body["content"].([]interface{})
	if len(blocks) != 3 {
		t.Fatalf("body blocks = %d", len(blocks))
	}
	image := blocks[2].(map[string]interface{})
	attrs := image["attrs"].(map[string]interface{})
	if attrs["assetId"] != "asset-1" || attrs["src"] != "https://cdn.example.com/a.png" || attrs["alt"] != "Une scène" {
		t.Fatalf("image attributes not kept: %+v", attrs)
	}
	sections := result.Fields["sections"].([]interface{})
	quote := sections[0].(map[string]interface{})
	if quote["text"] != "Soyez gentil" || quote["cite"] != "Ada" {
		t.Fatalf("block fields = %+v", quote)
	}
	if sections[1].(map[string]interface{})["text"] != "left alone" {
		t.Fatal("unknown block type changed")
	}
	// The caller's document is never modified.
	if document["title"] != "Hello" {
		t.Fatal("input document was modified")
	}
}

func TestTranslateDocumentRejectsChangedRichTextStructure(t *testing.T) {
	generate := fakeTranslator(func(_ string, format string, text string) string {
		if format == "markdown" {
			// Drops the heading.
			return "Bienvenue au spectacle.\n\n![Une scène](https://cdn.example.com/a.png)"
		}
		return "Bonjour"
	})
	result, err := translateDocument(context.Background(), generate, testLocales, translationTestFields(), "slug", translationTestDocument())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := result.Fields["body"]; ok {
		t.Fatal("a body with a changed structure must not be returned")
	}
	if len(result.FailedFields) != 1 || result.FailedFields[0].Path != "body" || result.FailedFields[0].Reason != AITranslateFailedStructure {
		t.Fatalf("failed fields = %+v", result.FailedFields)
	}
	if result.Fields["title"] != "Bonjour" {
		t.Fatal("other fields must still be translated")
	}
}

func TestTranslateDocumentReportsMissingAndTooLongItems(t *testing.T) {
	limit := 5
	fields := []models.ContentField{{Key: "title", Type: "text", MaxLength: &limit}, {Key: "subtitle", Type: "text"}}
	generate := func(_ context.Context, request plugins.AIRequest) (map[string]interface{}, error) {
		items := request.Input["items"].([]translationUnit)
		// Answers only the first item, too long for its field.
		return map[string]interface{}{"items": []interface{}{map[string]interface{}{"id": items[0].ID, "text": "Beaucoup trop long"}}}, nil
	}
	result, err := translateDocument(context.Background(), generate, testLocales, fields, "", models.JSONMap{"title": "Hi", "subtitle": "There"})
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]string{}
	for _, failure := range result.FailedFields {
		reasons[failure.Path] = failure.Reason
	}
	if reasons["title"] != AITranslateFailedTooLong || reasons["subtitle"] != AITranslateFailedMissing {
		t.Fatalf("failures = %+v", result.FailedFields)
	}
}

func TestRunTranslationUnitsBatchesWithBoundedConcurrency(t *testing.T) {
	units := make([]translationUnit, 0, 200)
	plan := &translationPlan{}
	for i := 0; i < 200; i++ {
		plan.addUnit("text", strings.Repeat("x", 100))
	}
	units = append(units, plan.units...)
	var active, peak, calls atomic.Int32
	generate := func(_ context.Context, request plugins.AIRequest) (map[string]interface{}, error) {
		calls.Add(1)
		current := active.Add(1)
		defer active.Add(-1)
		for {
			previous := peak.Load()
			if current <= previous || peak.CompareAndSwap(previous, current) {
				break
			}
		}
		items := request.Input["items"].([]translationUnit)
		if len(items) > aiTranslateBatchItems {
			return nil, errors.New("batch too large")
		}
		answers := make([]interface{}, 0, len(items))
		for _, item := range items {
			answers = append(answers, map[string]interface{}{"id": item.ID, "text": "y"})
		}
		return map[string]interface{}{"items": answers}, nil
	}
	translated, failures, err := runTranslationUnits(context.Background(), generate, testLocales, units)
	if err != nil {
		t.Fatal(err)
	}
	if len(translated) != len(units) || len(failures) != 0 {
		t.Fatalf("translated %d, failures %d", len(translated), len(failures))
	}
	if calls.Load() < 2 {
		t.Fatal("units were not split into batches")
	}
	if peak.Load() > aiTranslateConcurrency {
		t.Fatalf("peak concurrency %d exceeds %d", peak.Load(), aiTranslateConcurrency)
	}
}

func TestRunTranslationUnitsReturnsErrorWhenEveryBatchFails(t *testing.T) {
	generate := func(context.Context, plugins.AIRequest) (map[string]interface{}, error) {
		return nil, errors.New("upstream down")
	}
	_, _, err := runTranslationUnits(context.Background(), generate, testLocales, []translationUnit{{ID: "u1", Format: "text", Text: "Hi"}})
	if !errors.Is(err, ErrAIUpstream) {
		t.Fatalf("err = %v, want ErrAIUpstream", err)
	}
}

func TestTranslateDocumentTreatsEmptyAnswersAsMissing(t *testing.T) {
	fields := []models.ContentField{{Key: "title", Type: "text"}, {Key: "subtitle", Type: "text"}}
	generate := fakeTranslator(func(_ string, _ string, text string) string {
		if text == "There" {
			return "  "
		}
		return "Bonjour"
	})
	result, err := translateDocument(context.Background(), generate, testLocales, fields, "", models.JSONMap{"title": "Hi", "subtitle": "There"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := result.Fields["subtitle"]; ok || len(result.FailedFields) != 1 || result.FailedFields[0].Reason != AITranslateFailedMissing {
		t.Fatalf("fields = %+v, failures = %+v", result.Fields, result.FailedFields)
	}
}

func TestDedicatedSlugFieldKeepsTheTitleTranslatable(t *testing.T) {
	if got := dedicatedSlugField(models.ContentType{TitleField: "title", SlugField: "title"}); got != "" {
		t.Fatalf("a title that also names the slug must be translated, got %q", got)
	}
	if got := dedicatedSlugField(models.ContentType{TitleField: "title", SlugField: "slug"}); got != "slug" {
		t.Fatalf("slug field = %q", got)
	}
}

// richTextDocument has a link and, inside a list item, a code block.
func richTextDocument() models.JSONMap {
	text := func(value string, marks ...interface{}) map[string]interface{} {
		node := map[string]interface{}{"type": "text", "text": value}
		if len(marks) > 0 {
			node["marks"] = marks
		}
		return node
	}
	link := map[string]interface{}{"type": "link", "attrs": map[string]interface{}{"href": "https://example.com/docs"}}
	return models.JSONMap{"body": map[string]interface{}{"type": "doc", "content": []interface{}{
		map[string]interface{}{"type": "paragraph", "content": []interface{}{text("Read "), text("the docs", link)}},
		map[string]interface{}{"type": "bulletList", "content": []interface{}{
			map[string]interface{}{"type": "listItem", "content": []interface{}{
				map[string]interface{}{"type": "paragraph", "content": []interface{}{text("Run this")}},
				map[string]interface{}{"type": "codeBlock", "content": []interface{}{text("make run")}},
			}},
		}},
	}}}
}

func TestTranslateDocumentRejectsLinksTheSourceDoesNotHave(t *testing.T) {
	fields := []models.ContentField{{Key: "body", Type: "rich_text"}}
	translate := func(address string) *AITranslateResponse {
		t.Helper()
		generate := fakeTranslator(func(_ string, _ string, text string) string {
			return strings.NewReplacer("the docs", "la doc", "https://example.com/docs", address).Replace(text)
		})
		result, err := translateDocument(context.Background(), generate, testLocales, fields, "", richTextDocument())
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if result := translate("https://example.com/docs"); len(result.FailedFields) != 0 {
		t.Fatalf("a translation that keeps its links failed: %+v", result.FailedFields)
	}
	if result := translate("https://evil.example.com"); len(result.FailedFields) != 1 || result.Fields["body"] != nil {
		t.Fatalf("a new link was accepted: %+v", result)
	}
}

func TestTranslateDocumentKeepsNestedCode(t *testing.T) {
	generate := fakeTranslator(func(_ string, _ string, text string) string {
		return strings.ReplaceAll(text, "make run", "faire courir")
	})
	result, err := translateDocument(context.Background(), generate, testLocales, []models.ContentField{{Key: "body", Type: "rich_text"}}, "", richTextDocument())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := result.Fields["body"].(map[string]interface{})
	var code string
	walkBlocks(body["content"].([]interface{}), func(node map[string]interface{}) {
		if node["type"] == "codeBlock" {
			code = node["content"].([]interface{})[0].(map[string]interface{})["text"].(string)
		}
	})
	if code != "make run" {
		t.Fatalf("code in a list item = %q", code)
	}
}

func TestTranslationAsksForRoomForItsAnswer(t *testing.T) {
	var asked int
	translate := fakeTranslator(func(_ string, _ string, text string) string { return text })
	generate := func(ctx context.Context, request plugins.AIRequest) (map[string]interface{}, error) {
		asked = request.MinOutputTokens
		return translate(ctx, request)
	}
	text := strings.Repeat("word ", 1000)
	if _, err := translateDocument(context.Background(), generate, testLocales, []models.ContentField{{Key: "title", Type: "text"}}, "", models.JSONMap{"title": text}); err != nil {
		t.Fatal(err)
	}
	if asked < len(text) {
		t.Fatalf("a %d character text asked for only %d output tokens", len(text), asked)
	}
}

func TestAICallErrorTellsTimeoutsFromProviderErrors(t *testing.T) {
	timeout := aiCallError(context.DeadlineExceeded)
	if !errors.Is(timeout, ErrAIUpstream) || !errors.Is(timeout, context.DeadlineExceeded) {
		t.Fatalf("timeout = %v", timeout)
	}
	if err := aiCallError(plugins.ErrNotConfigured); !errors.Is(err, ErrAIUnavailable) {
		t.Fatalf("unconfigured = %v", err)
	}
}
