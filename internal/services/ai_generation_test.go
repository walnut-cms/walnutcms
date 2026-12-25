package services

import (
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/models"
)

func TestSanitizeResultIgnoresMetadataForFieldScopedRewrite(t *testing.T) {
	service := NewAIGenerationService(nil)
	contentType := models.ContentType{}
	schema := models.ContentSchema{
		Fields: []models.ContentField{
			{Key: "title", Type: "text"},
			{Key: "excerpt", Type: "textarea"},
			{Key: "content", Type: "rich_text"},
		},
	}

	result, err := service.sanitizeResult("site-1", contentType, schema, "rewrite", "content", map[string]interface{}{
		"suggestions": []interface{}{
			map[string]interface{}{
				"id":    "suggestion-1",
				"label": "Title",
				"text":  "Rewritten body text",
			},
		},
		"fields": []interface{}{
			map[string]interface{}{
				"key":    "title",
				"value":  "Should be ignored",
				"values": []interface{}{},
			},
		},
	})
	if err != nil {
		t.Fatalf("sanitizeResult returned error: %v", err)
	}

	if len(result.Suggestions) != 1 || result.Suggestions[0].Text != "Rewritten body text" {
		t.Fatalf("expected rewrite suggestion to be preserved, got %#v", result.Suggestions)
	}
	if result.Suggestions[0].Label != "Rewrite option 1" {
		t.Fatalf("expected metadata-like suggestion label to be normalized, got %q", result.Suggestions[0].Label)
	}
	if len(result.Fields) != 0 {
		t.Fatalf("expected field-scoped rewrite to ignore generated fields, got %#v", result.Fields)
	}
}

func TestBuildContextForFieldScopedRewriteOnlySendsFieldText(t *testing.T) {
	service := NewAIGenerationService(nil)
	contentType := models.ContentType{
		Key:  "article",
		Name: "Article",
	}
	schema := models.ContentSchema{
		Fields: []models.ContentField{
			{Key: "title", Type: "text"},
			{Key: "excerpt", Type: "textarea"},
			{Key: "content", Type: "rich_text"},
		},
	}

	context, err := service.buildContext("site-1", contentType, schema, AIGenerateRequest{
		Operation: "rewrite",
		FieldKey:  "content",
		Document: models.JSONMap{
			"title":   "Headline that should not be sent",
			"excerpt": "Excerpt that should not be sent",
			"content": map[string]interface{}{
				"type": "doc",
				"content": []interface{}{
					map[string]interface{}{
						"type": "paragraph",
						"content": []interface{}{
							map[string]interface{}{"type": "text", "text": "Actual body paragraph."},
						},
					},
				},
			},
		},
		CandidateCount: 3,
	})
	if err != nil {
		t.Fatalf("buildContext returned error: %v", err)
	}

	if context["source_text"] != "Actual body paragraph." {
		t.Fatalf("expected only content field text as source_text, got %#v", context["source_text"])
	}
	if _, ok := context["document"]; ok {
		t.Fatalf("did not expect field-scoped context to include full document")
	}
	if _, ok := context["taxonomy_terms"]; ok {
		t.Fatalf("did not expect field-scoped context to include taxonomy terms")
	}
}

func TestBuildContextForTitleSuggestionsOnlySendsTitleAndContent(t *testing.T) {
	service := NewAIGenerationService(nil)
	contentType := models.ContentType{
		Key:        "article",
		Name:       "Article",
		TitleField: "title",
	}
	schema := models.ContentSchema{
		Fields: []models.ContentField{
			{Key: "title", Type: "text"},
			{Key: "excerpt", Type: "textarea"},
			{Key: "content", Type: "rich_text"},
			{Key: "meta_description", Type: "text"},
		},
	}

	context, err := service.buildContext("site-1", contentType, schema, AIGenerateRequest{
		Operation:    "title_suggestions",
		FieldKey:     "title",
		SelectedText: "Working title",
		Document: models.JSONMap{
			"title":            "Working title",
			"excerpt":          "Excerpt that should not be sent",
			"meta_description": "Meta that should not be sent",
			"content": map[string]interface{}{
				"type": "doc",
				"content": []interface{}{
					map[string]interface{}{
						"type": "paragraph",
						"content": []interface{}{
							map[string]interface{}{"type": "text", "text": "Body context for title generation."},
						},
					},
				},
			},
		},
		CandidateCount: 3,
	})
	if err != nil {
		t.Fatalf("buildContext returned error: %v", err)
	}

	if context["current_title"] != "Working title" {
		t.Fatalf("expected current title to be sent, got %#v", context["current_title"])
	}
	if context["content"] != "Body context for title generation." {
		t.Fatalf("expected body content to be sent, got %#v", context["content"])
	}
	if _, ok := context["document"]; ok {
		t.Fatalf("did not expect title generation context to include full document")
	}
	if _, ok := context["taxonomy_terms"]; ok {
		t.Fatalf("did not expect title generation context to include taxonomy terms")
	}
}

func TestBuildContextForExcerptOnlySendsTitleAndContent(t *testing.T) {
	service := NewAIGenerationService(nil)
	contentType := models.ContentType{
		Key:        "article",
		Name:       "Article",
		TitleField: "title",
	}
	schema := models.ContentSchema{
		Fields: []models.ContentField{
			{Key: "title", Type: "text"},
			{Key: "excerpt", Type: "textarea"},
			{Key: "content", Type: "rich_text"},
			{Key: "meta_description", Type: "text"},
		},
	}

	context, err := service.buildContext("site-1", contentType, schema, AIGenerateRequest{
		Operation: "excerpt",
		FieldKey:  "excerpt",
		Document: models.JSONMap{
			"title":            "Launch update",
			"excerpt":          "Current excerpt",
			"meta_description": "Meta that should not be sent",
			"content":          "Full content for excerpt generation.",
		},
		CandidateCount: 3,
	})
	if err != nil {
		t.Fatalf("buildContext returned error: %v", err)
	}

	if context["title"] != "Launch update" {
		t.Fatalf("expected title to be sent, got %#v", context["title"])
	}
	if context["content"] != "Full content for excerpt generation." {
		t.Fatalf("expected content to be sent, got %#v", context["content"])
	}
	if context["current_excerpt"] != "Current excerpt" {
		t.Fatalf("expected current excerpt to be sent, got %#v", context["current_excerpt"])
	}
	if _, ok := context["document"]; ok {
		t.Fatalf("did not expect excerpt generation context to include full document")
	}
}

func TestBuildContextForDocumentScopedExcerptUsesExcerptFieldOnly(t *testing.T) {
	service := NewAIGenerationService(nil)
	contentType := models.ContentType{
		Key:        "article",
		Name:       "Article",
		TitleField: "title",
	}
	schema := models.ContentSchema{
		Fields: []models.ContentField{
			{Key: "title", Type: "text"},
			{Key: "excerpt", Type: "textarea"},
			{Key: "content", Type: "rich_text"},
			{Key: "meta_description", Type: "text"},
		},
	}

	context, err := service.buildContext("site-1", contentType, schema, AIGenerateRequest{
		Operation: "excerpt",
		Document: models.JSONMap{
			"title":            "Launch update",
			"excerpt":          "Current excerpt",
			"content":          "Body content",
			"meta_description": "Meta that should not be sent",
		},
		CandidateCount: 3,
	})
	if err != nil {
		t.Fatalf("buildContext returned error: %v", err)
	}

	if context["current_excerpt"] != "Current excerpt" {
		t.Fatalf("expected current excerpt to come from excerpt field, got %#v", context["current_excerpt"])
	}
	if _, ok := context["source_text"]; ok {
		t.Fatalf("did not expect document-scoped excerpt context to include source_text")
	}
	if _, ok := context["document"]; ok {
		t.Fatalf("did not expect document-scoped excerpt context to include full document")
	}
}

func TestBuildContextForFieldScopedGrammarOnlySendsTargetField(t *testing.T) {
	service := NewAIGenerationService(nil)
	contentType := models.ContentType{Key: "article", Name: "Article"}
	schema := models.ContentSchema{
		Fields: []models.ContentField{
			{Key: "title", Type: "text"},
			{Key: "excerpt", Type: "textarea"},
			{Key: "content", Type: "rich_text"},
		},
	}

	context, err := service.buildContext("site-1", contentType, schema, AIGenerateRequest{
		Operation: "grammar",
		FieldKey:  "excerpt",
		Document: models.JSONMap{
			"title":   "Title that should not be sent",
			"excerpt": "This are the excerpt.",
			"content": "Content that should not be sent",
		},
		CandidateCount: 3,
	})
	if err != nil {
		t.Fatalf("buildContext returned error: %v", err)
	}

	if context["source_text"] != "This are the excerpt." {
		t.Fatalf("expected only excerpt text as source_text, got %#v", context["source_text"])
	}
	if _, ok := context["content"]; ok {
		t.Fatalf("did not expect grammar context to include content")
	}
	if _, ok := context["current_title"]; ok {
		t.Fatalf("did not expect grammar context to include title")
	}
}

func TestAIOutputSchemaUsesSuggestionsOnlyForFieldScopedRewrite(t *testing.T) {
	schema := aiOutputSchema("rewrite", true)

	properties, _ := schema["properties"].(map[string]interface{})
	if _, ok := properties["suggestions"]; !ok {
		t.Fatalf("expected suggestions property in field-scoped rewrite schema")
	}
	if _, ok := properties["fields"]; ok {
		t.Fatalf("did not expect fields property in field-scoped rewrite schema")
	}

	required, _ := schema["required"].([]string)
	if len(required) != 1 || required[0] != "suggestions" {
		t.Fatalf("expected only suggestions to be required, got %#v", required)
	}
}

func TestAIInstructionsForFieldScopedGrammarForbidQuestions(t *testing.T) {
	instructions := aiInstructions("grammar", true, false)

	if !strings.Contains(instructions, "Never ask questions") {
		t.Fatalf("expected grammar instructions to forbid questions, got %q", instructions)
	}
	if !strings.Contains(instructions, "Do not generate or revise any field other than source_text") {
		t.Fatalf("expected grammar instructions to constrain output scope, got %q", instructions)
	}
}
