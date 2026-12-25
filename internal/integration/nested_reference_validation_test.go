package integration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Media and reference fields inside block lists must be validated on write
// exactly like top-level fields: existence, site scope, and allowed types.
func TestNestedBlockReferencesAreValidatedOnWrite(t *testing.T) {
	env, fixtures := setupSeed(t)

	createType := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", map[string]any{
		"key":         "landing",
		"name":        "Landing",
		"title_field": "title",
		"slug_field":  "title",
		"is_public":   true,
		"schema": map[string]any{"fields": []any{
			map[string]any{"key": "title", "label": "Title", "type": "text", "required": true},
			map[string]any{"key": "blocks", "label": "Blocks", "type": "block_list", "blocks": []any{
				map[string]any{"key": "card", "label": "Card", "fields": []any{
					map[string]any{"key": "image", "label": "Image", "type": "media"},
					map[string]any{"key": "articles", "label": "Articles", "type": "reference", "multiple": true, "allowed_types": []any{"article"}},
				}},
			}},
		}},
	}, &fixtures.SuperAdmin)
	if createType.Code != http.StatusCreated {
		t.Fatalf("create content type: %d %s", createType.Code, createType.Body.String())
	}

	articleID := fixtures.ArticleEntry.ID.String()
	assetID := fixtures.Asset.ID.String()
	save := func(card map[string]any) (int, string) {
		t.Helper()
		card["_blockType"] = "card"
		response := env.Request(t, http.MethodPost, "/api/admin/site-1/content/landing", map[string]any{
			"document": map[string]any{"title": "Landing " + uuid.NewString(), "blocks": []any{card}},
		}, &fixtures.SuperAdmin)
		return response.Code, response.Body.String()
	}

	if code, body := save(map[string]any{"image": assetID, "articles": []any{articleID, articleID}}); code != http.StatusCreated {
		t.Fatalf("valid nested links rejected: %d %s", code, body)
	}

	// A landing entry exists now; referencing it violates allowed_types.
	var landingID string
	if err := env.DB.Raw(`SELECT ce.id FROM content_entries ce JOIN content_types ct ON ct.id = ce.content_type_id WHERE ct.key = 'landing' LIMIT 1`).Scan(&landingID).Error; err != nil || landingID == "" {
		t.Fatalf("load landing entry: %v", err)
	}

	for _, tc := range []struct {
		name    string
		card    map[string]any
		message string
	}{
		{"missing asset", map[string]any{"image": uuid.NewString()}, "field blocks.image contains one or more missing assets"},
		{"malformed asset id", map[string]any{"image": "not-a-uuid"}, "field blocks.image contains an invalid asset id"},
		{"missing reference", map[string]any{"articles": []any{uuid.NewString()}}, "field blocks.articles contains one or more missing references"},
		{"disallowed type", map[string]any{"articles": []any{landingID}}, "field blocks.articles references unsupported content type landing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := save(tc.card)
			if code != http.StatusBadRequest || !strings.Contains(body, tc.message) {
				t.Fatalf("got %d %s, want 400 containing %q", code, body, tc.message)
			}
		})
	}
}
