package integration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestFieldConstraintsAreEnforcedOnEntries(t *testing.T) {
	env, fixtures := setupSeed(t)

	productSchema := func(fields ...any) map[string]any {
		return map[string]any{
			"key": "product", "name": "Product", "title_field": "title", "slug_field": "title", "is_public": true,
			"schema": map[string]any{"fields": append([]any{
				map[string]any{"key": "title", "label": "Title", "type": "text", "required": true},
			}, fields...)},
		}
	}

	invalid := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", productSchema(
		map[string]any{"key": "rating", "label": "Rating", "type": "number", "min": 5, "max": 1},
	), &fixtures.SuperAdmin)
	if invalid.Code != http.StatusBadRequest || !strings.Contains(invalid.Body.String(), "min cannot be greater than max") {
		t.Fatalf("inconsistent constraint: %d %s, want 400", invalid.Code, invalid.Body.String())
	}

	createType := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", productSchema(
		map[string]any{"key": "sku", "label": "SKU", "type": "text", "min_length": 3, "max_length": 8, "pattern": "^[A-Z0-9-]+$", "help_text": "Printed on the label"},
		map[string]any{"key": "rating", "label": "Rating", "type": "number", "min": 1, "max": 5, "default_value": 3},
		map[string]any{"key": "status", "label": "Status", "type": "select", "default_value": "new", "options": []any{
			map[string]any{"label": "New", "value": "new"}, map[string]any{"label": "Used", "value": "used"},
		}},
	), &fixtures.SuperAdmin)
	if createType.Code != http.StatusCreated {
		t.Fatalf("create content type: %d %s", createType.Code, createType.Body.String())
	}
	var contentType struct {
		Schema struct {
			Fields []map[string]any `json:"fields"`
		} `json:"schema"`
	}
	testsupport.DecodeJSON(t, createType, &contentType)
	sku := contentType.Schema.Fields[1]
	if sku["help_text"] != "Printed on the label" || sku["pattern"] != "^[A-Z0-9-]+$" || sku["max_length"] != float64(8) {
		t.Fatalf("constraints were not stored on the field: %#v", sku)
	}

	create := func(document map[string]any) (int, string) {
		t.Helper()
		response := env.Request(t, http.MethodPost, "/api/admin/site-1/content/product", map[string]any{"document": document}, &fixtures.SuperAdmin)
		return response.Code, response.Body.String()
	}
	newDocument := func(patch map[string]any) map[string]any {
		document := map[string]any{"title": "Product " + uuid.NewString()}
		for key, value := range patch {
			document[key] = value
		}
		return document
	}

	for _, tc := range []struct {
		name    string
		patch   map[string]any
		message string
	}{
		{"too short", map[string]any{"sku": "AB"}, "field sku must be at least 3 characters"},
		{"too long", map[string]any{"sku": "ABCDEFGHI"}, "field sku must be at most 8 characters"},
		{"pattern mismatch", map[string]any{"sku": "abc"}, "field sku does not match the required format"},
		{"below min", map[string]any{"rating": 0}, "field rating must be at least 1"},
		{"above max", map[string]any{"rating": 5.5}, "field rating must be at most 5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := create(newDocument(tc.patch))
			if code != http.StatusBadRequest || !strings.Contains(body, tc.message) {
				t.Fatalf("got %d %s, want 400 containing %q", code, body, tc.message)
			}
		})
	}

	// A create that leaves fields out takes their defaults.
	created := env.Request(t, http.MethodPost, "/api/admin/site-1/content/product", map[string]any{
		"document": newDocument(map[string]any{"sku": "AB-12"}),
	}, &fixtures.SuperAdmin)
	if created.Code != http.StatusCreated {
		t.Fatalf("valid entry rejected: %d %s", created.Code, created.Body.String())
	}
	var detail struct {
		Entry struct {
			ID string `json:"id"`
		} `json:"entry"`
		DraftVersion struct {
			ID       string         `json:"id"`
			Document map[string]any `json:"document"`
		} `json:"draft_version"`
	}
	testsupport.DecodeJSON(t, created, &detail)
	document := detail.DraftVersion.Document
	if document["rating"] != float64(3) || document["status"] != "new" {
		t.Fatalf("defaults were not applied on create: %#v", document)
	}

	// An update that leaves a field out removes it; defaults are not reapplied.
	entryPath := "/api/admin/site-1/content/product/" + detail.Entry.ID
	updated := env.Request(t, http.MethodPut, entryPath, map[string]any{
		"base_version_id": detail.DraftVersion.ID,
		"document":        map[string]any{"title": document["title"], "sku": "AB-12"},
	}, &fixtures.SuperAdmin)
	if updated.Code != http.StatusOK {
		t.Fatalf("update entry: %d %s", updated.Code, updated.Body.String())
	}
	// Decode into a fresh value: DecodeJSON would otherwise merge into the
	// document map decoded from the create response.
	var afterUpdate struct {
		DraftVersion struct {
			ID       string         `json:"id"`
			Document map[string]any `json:"document"`
		} `json:"draft_version"`
	}
	testsupport.DecodeJSON(t, updated, &afterUpdate)
	if _, exists := afterUpdate.DraftVersion.Document["rating"]; exists {
		t.Fatalf("update reapplied a default: %#v", afterUpdate.DraftVersion.Document)
	}

	rejected := env.Request(t, http.MethodPut, entryPath, map[string]any{
		"base_version_id": afterUpdate.DraftVersion.ID,
		"document":        map[string]any{"title": document["title"], "sku": "bad sku"},
	}, &fixtures.SuperAdmin)
	if rejected.Code != http.StatusBadRequest || !strings.Contains(rejected.Body.String(), "field sku does not match the required format") {
		t.Fatalf("update with an invalid value: %d %s, want 400", rejected.Code, rejected.Body.String())
	}
}
