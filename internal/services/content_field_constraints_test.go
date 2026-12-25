package services

import (
	"reflect"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
)

func constraintInt(value int) *int           { return &value }
func constraintFloat(value float64) *float64 { return &value }

func TestValidateFieldDefinitionConstraints(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		field   models.ContentField
		wantErr string
	}{
		{
			name:  "text with length bounds and pattern",
			field: models.ContentField{Key: "sku", Label: "SKU", Type: "text", MinLength: constraintInt(3), MaxLength: constraintInt(12), Pattern: `^[A-Z0-9-]+$`},
		},
		{
			name:  "number with bounds and default",
			field: models.ContentField{Key: "rating", Label: "Rating", Type: "number", Min: constraintFloat(1), Max: constraintFloat(5), DefaultValue: float64(3)},
		},
		{
			name:    "min greater than max",
			field:   models.ContentField{Key: "rating", Label: "Rating", Type: "number", Min: constraintFloat(6), Max: constraintFloat(5)},
			wantErr: "min cannot be greater than max",
		},
		{
			name:    "number bounds on a text field",
			field:   models.ContentField{Key: "title", Label: "Title", Type: "text", Min: constraintFloat(1)},
			wantErr: "apply only to number fields",
		},
		{
			name:    "length bounds on a number field",
			field:   models.ContentField{Key: "rating", Label: "Rating", Type: "number", MaxLength: constraintInt(5)},
			wantErr: "apply only to text and textarea fields",
		},
		{
			name:    "negative min length",
			field:   models.ContentField{Key: "title", Label: "Title", Type: "text", MinLength: constraintInt(-1)},
			wantErr: "min_length cannot be negative",
		},
		{
			name:    "min length greater than max length",
			field:   models.ContentField{Key: "title", Label: "Title", Type: "text", MinLength: constraintInt(10), MaxLength: constraintInt(5)},
			wantErr: "min_length cannot be greater than max_length",
		},
		{
			name:    "invalid pattern",
			field:   models.ContentField{Key: "title", Label: "Title", Type: "text", Pattern: `([a-z`},
			wantErr: "not a valid regular expression",
		},
		{
			name:    "default violating a constraint",
			field:   models.ContentField{Key: "rating", Label: "Rating", Type: "number", Max: constraintFloat(5), DefaultValue: float64(9)},
			wantErr: "default value is invalid",
		},
		{
			name:    "default outside select options",
			field:   models.ContentField{Key: "tone", Label: "Tone", Type: "select", Options: []models.ContentOption{{Label: "Warm", Value: "warm"}}, DefaultValue: "cold"},
			wantErr: "default value is invalid",
		},
		{
			name:    "default on an unsupported type",
			field:   models.ContentField{Key: "cover", Label: "Cover", Type: "media", DefaultValue: "x"},
			wantErr: "cannot have a default value",
		},
		{
			name:    "help text too long",
			field:   models.ContentField{Key: "title", Label: "Title", Type: "text", HelpText: strings.Repeat("a", maxFieldHelpTextChars+1)},
			wantErr: "help text is too long",
		},
		{
			name: "constraints on a block field",
			field: models.ContentField{Key: "sections", Label: "Sections", Type: "block_list", Blocks: []models.ContentBlock{{
				Key: "hero", Label: "Hero",
				Fields: []models.ContentField{{Key: "heading", Label: "Heading", Type: "text", MinLength: constraintInt(9), MaxLength: constraintInt(2)}},
			}}},
			wantErr: "min_length cannot be greater than max_length",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			err := validateFieldDefinition(test.field)
			if test.wantErr == "" {
				if err != nil {
					t.Fatalf("validateFieldDefinition() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("validateFieldDefinition() error = %v, want it to contain %q", err, test.wantErr)
			}
			if !apperror.IsInvalid(err) {
				t.Fatalf("validateFieldDefinition() error = %v, want a client-facing validation error", err)
			}
		})
	}
}

func TestValidateFieldValueConstraints(t *testing.T) {
	t.Parallel()
	text := models.ContentField{Key: "sku", Label: "SKU", Type: "text", MinLength: constraintInt(3), MaxLength: constraintInt(5), Pattern: `^[A-Z]+$`}
	number := models.ContentField{Key: "rating", Label: "Rating", Type: "number", Min: constraintFloat(1), Max: constraintFloat(5)}
	tags := models.ContentField{Key: "tags", Label: "Tags", Type: "text", Multiple: true, MaxLength: constraintInt(4)}

	tests := []struct {
		name    string
		field   models.ContentField
		value   any
		wantErr string
	}{
		{name: "text within bounds", field: text, value: "ABCD"},
		{name: "empty text skips constraints", field: text, value: ""},
		{name: "text too short", field: text, value: "AB", wantErr: "at least 3 characters"},
		{name: "text too long", field: text, value: "ABCDEF", wantErr: "at most 5 characters"},
		{name: "text failing pattern", field: text, value: "abcd", wantErr: "does not match the required format"},
		{name: "length counts characters, not bytes", field: models.ContentField{Key: "name", Label: "Name", Type: "text", MaxLength: constraintInt(3)}, value: "héé"},
		{name: "number within bounds", field: number, value: float64(5)},
		{name: "number below min", field: number, value: float64(0.5), wantErr: "at least 1"},
		{name: "number above max", field: number, value: float64(5.5), wantErr: "at most 5"},
		{name: "integer value above max", field: number, value: 9, wantErr: "at most 5"},
		{name: "each array item is checked", field: tags, value: []interface{}{"news", "sports"}, wantErr: "at most 4 characters"},
		{name: "array within bounds", field: tags, value: []interface{}{"news", "tech"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			err := validateFieldValue(test.field, test.value)
			if test.wantErr == "" {
				if err != nil {
					t.Fatalf("validateFieldValue() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("validateFieldValue() error = %v, want it to contain %q", err, test.wantErr)
			}
		})
	}
}

func TestApplyFieldDefaults(t *testing.T) {
	t.Parallel()
	fields := []models.ContentField{
		{Key: "title", Label: "Title", Type: "text"},
		{Key: "status", Label: "Status", Type: "select", DefaultValue: "new"},
		{Key: "featured", Label: "Featured", Type: "boolean", DefaultValue: true},
		{Key: "rating", Label: "Rating", Type: "number", DefaultValue: float64(3)},
		{Key: "sections", Label: "Sections", Type: "block_list", Blocks: []models.ContentBlock{{
			Key: "hero", Label: "Hero",
			Fields: []models.ContentField{
				{Key: "heading", Label: "Heading", Type: "text"},
				{Key: "align", Label: "Align", Type: "select", DefaultValue: "left"},
			},
		}}},
	}
	document := map[string]interface{}{
		"title":    "Hello",
		"featured": false,
		"rating":   nil,
		"sections": []interface{}{
			map[string]interface{}{"_blockType": "hero", "heading": "Welcome"},
			map[string]interface{}{"_blockType": "hero", "align": "right"},
			map[string]interface{}{"_blockType": "unknown"},
		},
	}

	got := applyFieldDefaults(fields, document)

	want := map[string]interface{}{
		"title":    "Hello",
		"status":   "new",
		"featured": false,
		"rating":   nil,
		"sections": []interface{}{
			map[string]interface{}{"_blockType": "hero", "heading": "Welcome", "align": "left"},
			map[string]interface{}{"_blockType": "hero", "align": "right"},
			map[string]interface{}{"_blockType": "unknown"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("applyFieldDefaults() = %#v, want %#v", got, want)
	}
	if _, exists := document["status"]; exists {
		t.Fatal("applyFieldDefaults() modified the input document")
	}
	firstBlock := document["sections"].([]interface{})[0].(map[string]interface{})
	if _, exists := firstBlock["align"]; exists {
		t.Fatal("applyFieldDefaults() modified an input block item")
	}
}
