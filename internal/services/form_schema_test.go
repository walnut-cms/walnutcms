package services

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/models"
)

func validTestSchema() *FormSchema {
	return &FormSchema{Fields: []FormField{
		{Key: "name", Label: "Name", Type: "text", Required: true},
		{Key: "email", Label: "Email", Type: "email", Required: true},
		{Key: "topic", Label: "Topic", Type: "select", Options: []FormFieldOption{
			{Label: "Sales", Value: "sales"},
			{Label: "Support", Value: "support"},
		}},
		{Key: "message", Label: "Message", Type: "textarea"},
		{Key: "consent", Label: "I agree", Type: "checkbox", Required: true},
	}}
}

func TestParseFormSchema(t *testing.T) {
	t.Run("nil map yields empty schema", func(t *testing.T) {
		schema, err := ParseFormSchema(nil)
		if err != nil || len(schema.Fields) != 0 {
			t.Fatalf("expected empty schema, got %v, err %v", schema, err)
		}
	})

	t.Run("valid raw map round-trips", func(t *testing.T) {
		schema, err := ParseFormSchema(map[string]interface{}{
			"ignored": true,
			"fields": []interface{}{
				map[string]interface{}{"key": "email", "label": "Email", "type": "email", "required": true, "ignored": true},
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(schema.Fields) != 1 || schema.Fields[0].Key != "email" || !schema.Fields[0].Required {
			t.Fatalf("unexpected schema: %+v", schema)
		}
		normalized, err := schema.ToJSONMap()
		if err != nil {
			t.Fatalf("normalize schema: %v", err)
		}
		if _, exists := normalized["ignored"]; exists {
			t.Fatal("expected unknown schema keys to be dropped")
		}
	})

	t.Run("non-array fields rejected", func(t *testing.T) {
		if _, err := ParseFormSchema(map[string]interface{}{"fields": "nope"}); !errors.Is(err, ErrFormSchemaInvalid) {
			t.Fatalf("expected ErrFormSchemaInvalid, got %v", err)
		}
	})
}

func TestValidateFormSchema(t *testing.T) {
	if err := ValidateFormSchema(validTestSchema()); err != nil {
		t.Fatalf("valid schema rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*FormSchema)
	}{
		{"empty fields", func(s *FormSchema) { s.Fields = nil }},
		{"duplicate keys", func(s *FormSchema) { s.Fields[1].Key = "name" }},
		{"bad key chars", func(s *FormSchema) { s.Fields[0].Key = "Full Name" }},
		{"key too long", func(s *FormSchema) { s.Fields[0].Key = strings.Repeat("a", 65) }},
		{"missing label", func(s *FormSchema) { s.Fields[0].Label = "  " }},
		{"label too long", func(s *FormSchema) { s.Fields[0].Label = strings.Repeat("a", 201) }},
		{"placeholder too long", func(s *FormSchema) { s.Fields[0].Placeholder = strings.Repeat("a", 201) }},
		{"unsupported type", func(s *FormSchema) { s.Fields[0].Type = "file" }},
		{"select without options", func(s *FormSchema) { s.Fields[2].Options = nil }},
		{"select option missing value", func(s *FormSchema) { s.Fields[2].Options[0].Value = "" }},
		{"select duplicate option values", func(s *FormSchema) { s.Fields[2].Options[1].Value = "sales" }},
		{"select option label too long", func(s *FormSchema) { s.Fields[2].Options[0].Label = strings.Repeat("a", 201) }},
		{"select option value too long", func(s *FormSchema) { s.Fields[2].Options[0].Value = strings.Repeat("a", 201) }},
		{"too many select options", func(s *FormSchema) {
			s.Fields[2].Options = make([]FormFieldOption, 101)
		}},
		{"options on non-select", func(s *FormSchema) {
			s.Fields[0].Options = []FormFieldOption{{Label: "A", Value: "a"}}
		}},
		{"too many fields", func(s *FormSchema) {
			s.Fields = make([]FormField, 51)
			for i := range s.Fields {
				s.Fields[i] = FormField{Key: "f" + strings.Repeat("a", i%60), Label: "F", Type: "text"}
			}
		}},
	}

	t.Run("limits count Unicode characters rather than bytes", func(t *testing.T) {
		schema := validTestSchema()
		schema.Fields[0].Label = strings.Repeat("界", 200)
		schema.Fields[0].Placeholder = strings.Repeat("界", 200)
		schema.Fields[2].Options[0].Label = strings.Repeat("界", 200)
		if err := ValidateFormSchema(schema); err != nil {
			t.Fatalf("expected Unicode values at the character limit to pass: %v", err)
		}
	})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			schema := validTestSchema()
			tc.mutate(schema)
			if err := ValidateFormSchema(schema); !errors.Is(err, ErrFormSchemaInvalid) {
				t.Fatalf("expected ErrFormSchemaInvalid, got %v", err)
			}
		})
	}
}

func TestValidateFormFieldValue(t *testing.T) {
	selectField := FormField{Key: "topic", Type: "select", Options: []FormFieldOption{{Label: "Sales", Value: "sales"}}}

	valid := []struct {
		name       string
		field      FormField
		value      interface{}
		normalized interface{}
	}{
		{"text", FormField{Key: "f", Type: "text"}, "hello", "hello"},
		{"textarea", FormField{Key: "f", Type: "textarea"}, strings.Repeat("a", 2000), strings.Repeat("a", 2000)},
		{"email", FormField{Key: "f", Type: "email"}, "user@example.com", "user@example.com"},
		{"phone", FormField{Key: "f", Type: "phone"}, "+1 (555) 123-4567", "+1 (555) 123-4567"},
		{"number json", FormField{Key: "f", Type: "number"}, float64(42), float64(42)},
		{"number GraphQL int", FormField{Key: "f", Type: "number"}, int(42), float64(42)},
		{"number GraphQL int64", FormField{Key: "f", Type: "number"}, int64(42), float64(42)},
		{"number string", FormField{Key: "f", Type: "number"}, "3.14", 3.14},
		{"select", selectField, "sales", "sales"},
		{"checkbox optional false", FormField{Key: "f", Type: "checkbox"}, false, false},
		{"checkbox required true", FormField{Key: "f", Type: "checkbox", Required: true}, true, true},
		{"date", FormField{Key: "f", Type: "date"}, "2026-07-15", "2026-07-15"},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			got, err := validateFormFieldValue(tc.field, tc.value)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.normalized {
				t.Fatalf("expected %v, got %v", tc.normalized, got)
			}
		})
	}

	invalid := []struct {
		name  string
		field FormField
		value interface{}
	}{
		{"text too long", FormField{Key: "f", Type: "text"}, strings.Repeat("a", 1001)},
		{"text non-string", FormField{Key: "f", Type: "text"}, 5.0},
		{"email malformed", FormField{Key: "f", Type: "email"}, "not-an-email"},
		{"email display name", FormField{Key: "f", Type: "email"}, "User <user@example.com>"},
		{"phone letters", FormField{Key: "f", Type: "phone"}, "call me"},
		{"phone too few digits", FormField{Key: "f", Type: "phone"}, "+1 23"},
		{"number bad string", FormField{Key: "f", Type: "number"}, "abc"},
		{"number NaN string", FormField{Key: "f", Type: "number"}, "NaN"},
		{"number infinite JSON value", FormField{Key: "f", Type: "number"}, math.Inf(1)},
		{"number bool", FormField{Key: "f", Type: "number"}, true},
		{"select unknown option", selectField, "marketing"},
		{"select non-string", selectField, 1.0},
		{"checkbox string", FormField{Key: "f", Type: "checkbox"}, "true"},
		{"checkbox required false", FormField{Key: "f", Type: "checkbox", Required: true}, false},
		{"date bad format", FormField{Key: "f", Type: "date"}, "15/07/2026"},
		{"date non-string", FormField{Key: "f", Type: "date"}, 20260715.0},
	}

	t.Run("text limit counts Unicode characters", func(t *testing.T) {
		value := strings.Repeat("界", maxFormTextChars)
		got, err := validateFormFieldValue(FormField{Key: "f", Type: "text"}, value)
		if err != nil || got != value {
			t.Fatalf("expected Unicode text at the character limit to pass, got %v, err %v", got, err)
		}
	})
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if _, err := validateFormFieldValue(tc.field, tc.value); !errors.Is(err, ErrFormValidation) {
				t.Fatalf("expected ErrFormValidation, got %v", err)
			}
		})
	}
}

func TestValidateFormPayloadDropsOptionalEmptyValues(t *testing.T) {
	form := &models.Form{Schema: models.JSONMap{
		"fields": []interface{}{
			map[string]interface{}{
				"key": "topic", "label": "Topic", "type": "select",
				"options": []interface{}{map[string]interface{}{"label": "Sales", "value": "sales"}},
			},
			map[string]interface{}{"key": "note", "label": "Note", "type": "text"},
		},
	}}
	payload := map[string]interface{}{"topic": "   ", "note": nil}

	if err := validateFormPayload(form, payload); err != nil {
		t.Fatalf("expected optional empty values to be accepted: %v", err)
	}
	if len(payload) != 0 {
		t.Fatalf("expected optional empty values to be removed, got %#v", payload)
	}
}
