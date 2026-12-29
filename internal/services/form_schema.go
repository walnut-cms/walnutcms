package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/walnut-cms/walnutcms/internal/models"
)

const (
	maxFormSchemaFields     = 50
	maxFormFieldKeyChars    = 64
	maxFormFieldLabelChars  = 200
	maxFormPlaceholderChars = 200
	maxFormSelectOptions    = 100
	maxFormOptionValueChars = 200
)

var ErrFormSchemaInvalid = errors.New("form schema invalid")

var formKeyPattern = regexp.MustCompile(`^[a-z0-9_]+$`)

var formFieldTypes = map[string]struct{}{
	"text":     {},
	"textarea": {},
	"email":    {},
	"phone":    {},
	"number":   {},
	"select":   {},
	"checkbox": {},
	"date":     {},
}

type FormFieldOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type FormField struct {
	Key         string            `json:"key"`
	Label       string            `json:"label"`
	Type        string            `json:"type"`
	Required    bool              `json:"required,omitempty"`
	Placeholder string            `json:"placeholder,omitempty"`
	Options     []FormFieldOption `json:"options,omitempty"`
}

type FormSchema struct {
	Fields []FormField `json:"fields"`
}

func (s *FormSchema) field(key string) *FormField {
	for i := range s.Fields {
		if s.Fields[i].Key == key {
			return &s.Fields[i]
		}
	}
	return nil
}

// ParseFormSchema converts a raw schema map (as decoded from a request body or
// stored jsonb) into a typed FormSchema. Unknown keys are dropped.
func ParseFormSchema(raw map[string]interface{}) (*FormSchema, error) {
	schema := &FormSchema{}
	if raw == nil {
		return schema, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormSchemaInvalid, err)
	}
	if err := json.Unmarshal(data, schema); err != nil {
		return nil, fmt.Errorf("%w: fields must be an array of field definitions", ErrFormSchemaInvalid)
	}
	return schema, nil
}

// ValidateFormSchema enforces the canonical rules for form field definitions:
// at least one field, valid keys/labels/types, and select-specific option
// requirements. All errors wrap ErrFormSchemaInvalid.
func ValidateFormSchema(schema *FormSchema) error {
	if schema == nil || len(schema.Fields) == 0 {
		return fmt.Errorf("%w: at least one field is required", ErrFormSchemaInvalid)
	}
	if len(schema.Fields) > maxFormSchemaFields {
		return fmt.Errorf("%w: too many fields (max %d)", ErrFormSchemaInvalid, maxFormSchemaFields)
	}

	seen := make(map[string]struct{}, len(schema.Fields))
	for _, field := range schema.Fields {
		if !formKeyPattern.MatchString(field.Key) || len(field.Key) > maxFormFieldKeyChars {
			return fmt.Errorf("%w: field key %q must use lowercase letters, numbers, and underscores (max %d chars)", ErrFormSchemaInvalid, field.Key, maxFormFieldKeyChars)
		}
		if _, exists := seen[field.Key]; exists {
			return fmt.Errorf("%w: duplicate field key %q", ErrFormSchemaInvalid, field.Key)
		}
		seen[field.Key] = struct{}{}

		if strings.TrimSpace(field.Label) == "" {
			return fmt.Errorf("%w: field %q label is required", ErrFormSchemaInvalid, field.Key)
		}
		if utf8.RuneCountInString(field.Label) > maxFormFieldLabelChars {
			return fmt.Errorf("%w: field %q label is too long (max %d chars)", ErrFormSchemaInvalid, field.Key, maxFormFieldLabelChars)
		}
		if utf8.RuneCountInString(field.Placeholder) > maxFormPlaceholderChars {
			return fmt.Errorf("%w: field %q placeholder is too long (max %d chars)", ErrFormSchemaInvalid, field.Key, maxFormPlaceholderChars)
		}
		if _, ok := formFieldTypes[field.Type]; !ok {
			return fmt.Errorf("%w: field %q has unsupported type %q", ErrFormSchemaInvalid, field.Key, field.Type)
		}

		if field.Type == "select" {
			if err := validateFormSelectOptions(field); err != nil {
				return err
			}
		} else if len(field.Options) > 0 {
			return fmt.Errorf("%w: field %q of type %q must not define options", ErrFormSchemaInvalid, field.Key, field.Type)
		}
	}
	return nil
}

func validateFormSelectOptions(field FormField) error {
	if len(field.Options) == 0 {
		return fmt.Errorf("%w: field %q requires at least one option", ErrFormSchemaInvalid, field.Key)
	}
	if len(field.Options) > maxFormSelectOptions {
		return fmt.Errorf("%w: field %q has too many options (max %d)", ErrFormSchemaInvalid, field.Key, maxFormSelectOptions)
	}
	values := make(map[string]struct{}, len(field.Options))
	for _, option := range field.Options {
		if strings.TrimSpace(option.Label) == "" || strings.TrimSpace(option.Value) == "" {
			return fmt.Errorf("%w: field %q options require a label and value", ErrFormSchemaInvalid, field.Key)
		}
		if utf8.RuneCountInString(option.Label) > maxFormOptionValueChars || utf8.RuneCountInString(option.Value) > maxFormOptionValueChars {
			return fmt.Errorf("%w: field %q has an option longer than %d chars", ErrFormSchemaInvalid, field.Key, maxFormOptionValueChars)
		}
		if _, exists := values[option.Value]; exists {
			return fmt.Errorf("%w: field %q has duplicate option value %q", ErrFormSchemaInvalid, field.Key, option.Value)
		}
		values[option.Value] = struct{}{}
	}
	return nil
}

func (s *FormSchema) ToJSONMap() (models.JSONMap, error) {
	data, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return models.JSONMap(out), nil
}
