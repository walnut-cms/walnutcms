package services

import (
	"github.com/walnut-cms/walnutcms/internal/models"
	"reflect"
	"testing"
)

func TestOlderContentVersionRetainsUnknownFieldsAndRejectsLossyRewrite(t *testing.T) {
	schema := models.ContentSchema{}
	// An older schema has no description of the newer field, including nested
	// structured data. Omitting that field must carry the exact value forward.
	previous := models.JSONMap{"new_format": map[string]any{"version": float64(2), "text": "retained", "metadata": []any{"a", "b"}}}
	got, err := preserveUnrecognizedDocumentFields(previous, models.JSONMap{}, schema)
	if err != nil || !reflect.DeepEqual(got, previous) {
		t.Fatalf("unknown field lost: %#v %v", got, err)
	}
	if _, err := preserveUnrecognizedDocumentFields(previous, previous, schema); err != nil {
		t.Fatal(err)
	}
	for _, replacement := range []models.JSONMap{{"new_format": nil}, {"new_format": "flattened"}, {"introduced": "unrecognized"}} {
		if _, err := preserveUnrecognizedDocumentFields(previous, replacement, schema); err == nil {
			t.Fatal("lossy unknown data replacement accepted")
		}
	}
}

func TestContentSchemaRecognitionDetectsNewerSettings(t *testing.T) {
	field := map[string]any{"key": "title", "label": "Title", "type": "text"}
	if !contentSchemaRecognized(models.JSONMap{"fields": []any{field}}) {
		t.Fatal("a schema this release fully understands was rejected")
	}
	for name, schema := range map[string]models.JSONMap{
		"unknown field type":      {"fields": []any{map[string]any{"key": "place", "label": "Place", "type": "geo_point"}}},
		"unknown field property":  {"fields": []any{map[string]any{"key": "title", "label": "Title", "type": "text", "unique": true}}},
		"unknown schema property": {"fields": []any{field}, "layout": "two_column"},
	} {
		if contentSchemaRecognized(schema) {
			t.Errorf("%s was treated as recognized", name)
		}
	}
}
