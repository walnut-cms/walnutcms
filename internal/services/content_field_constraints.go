package services

import (
	"encoding/json"
	"regexp"
	"strconv"
	"unicode/utf8"

	lru "github.com/hashicorp/golang-lru/v2"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
)

const (
	maxFieldHelpTextChars = 500
	maxFieldPatternChars  = 500
)

// fieldSupportsLengthConstraints reports whether min_length, max_length, and
// pattern apply to the field type.
func fieldSupportsLengthConstraints(fieldType string) bool {
	return fieldType == "text" || fieldType == "textarea"
}

// fieldSupportsDefault reports whether the field type can declare a
// default_value. Rich text, JSON, links, and block lists have no default.
func fieldSupportsDefault(fieldType string) bool {
	switch fieldType {
	case "text", "textarea", "number", "boolean", "date", "datetime", "select":
		return true
	default:
		return false
	}
}

// validateFieldConstraints checks the constraint properties of one field
// definition: they must apply to the field type, be internally consistent, and
// accept the field's own default value.
func validateFieldConstraints(field models.ContentField) error {
	if utf8.RuneCountInString(field.HelpText) > maxFieldHelpTextChars {
		return apperror.Invalidf("field %s help text is too long (max %d characters)", field.Key, maxFieldHelpTextChars)
	}

	if field.Min != nil || field.Max != nil {
		if field.Type != "number" {
			return apperror.Invalidf("field %s: min and max apply only to number fields", field.Key)
		}
		if field.Min != nil && field.Max != nil && *field.Min > *field.Max {
			return apperror.Invalidf("field %s: min cannot be greater than max", field.Key)
		}
	}

	if field.MinLength != nil || field.MaxLength != nil || field.Pattern != "" {
		if !fieldSupportsLengthConstraints(field.Type) {
			return apperror.Invalidf("field %s: min_length, max_length, and pattern apply only to text and textarea fields", field.Key)
		}
		if field.MinLength != nil && *field.MinLength < 0 {
			return apperror.Invalidf("field %s: min_length cannot be negative", field.Key)
		}
		if field.MaxLength != nil && *field.MaxLength < 1 {
			return apperror.Invalidf("field %s: max_length must be at least 1", field.Key)
		}
		if field.MinLength != nil && field.MaxLength != nil && *field.MinLength > *field.MaxLength {
			return apperror.Invalidf("field %s: min_length cannot be greater than max_length", field.Key)
		}
	}
	if field.Pattern != "" {
		if len(field.Pattern) > maxFieldPatternChars {
			return apperror.Invalidf("field %s pattern is too long (max %d characters)", field.Key, maxFieldPatternChars)
		}
		if _, err := compiledFieldPattern(field.Pattern); err != nil {
			return apperror.Invalidf("field %s pattern is not a valid regular expression", field.Key)
		}
	}

	if field.DefaultValue != nil {
		if !fieldSupportsDefault(field.Type) {
			return apperror.Invalidf("field %s: %s fields cannot have a default value", field.Key, field.Type)
		}
		if err := validateFieldValue(field, field.DefaultValue); err != nil {
			return apperror.Invalidf("field %s default value is invalid: %w", field.Key, err)
		}
	}
	return nil
}

// validateTextConstraints enforces min_length, max_length, and pattern. An
// empty string counts as no value: required decides whether that is allowed.
func validateTextConstraints(field models.ContentField, value string) error {
	if value == "" {
		return nil
	}
	if field.MinLength != nil || field.MaxLength != nil {
		length := utf8.RuneCountInString(value)
		if field.MinLength != nil && length < *field.MinLength {
			return apperror.Invalidf("field %s must be at least %d characters", field.Key, *field.MinLength)
		}
		if field.MaxLength != nil && length > *field.MaxLength {
			return apperror.Invalidf("field %s must be at most %d characters", field.Key, *field.MaxLength)
		}
	}
	if field.Pattern != "" {
		// RE2 matching is linear in the input, so a stored pattern cannot
		// stall a request.
		pattern, err := compiledFieldPattern(field.Pattern)
		if err != nil {
			return apperror.Invalidf("field %s has an invalid pattern", field.Key)
		}
		if !pattern.MatchString(value) {
			return apperror.Invalidf("field %s does not match the required format", field.Key)
		}
	}
	return nil
}

// fieldPatterns caches compiled field patterns, so a save that checks many
// values (array fields, block lists) compiles each pattern once per process.
// The bound keeps patterns that schemas no longer use from accumulating.
var fieldPatterns, _ = lru.New[string, *regexp.Regexp](512)

func compiledFieldPattern(source string) (*regexp.Regexp, error) {
	if cached, ok := fieldPatterns.Get(source); ok {
		return cached, nil
	}
	pattern, err := regexp.Compile(source)
	if err != nil {
		return nil, err
	}
	fieldPatterns.Add(source, pattern)
	return pattern, nil
}

// validateNumberConstraints enforces min and max on a value that isNumber
// already accepted.
func validateNumberConstraints(field models.ContentField, value any) error {
	if field.Min == nil && field.Max == nil {
		return nil
	}
	number, ok := numberValue(value)
	if !ok {
		return apperror.Invalidf("field %s must be a number", field.Key)
	}
	if field.Min != nil && number < *field.Min {
		return apperror.Invalidf("field %s must be at least %s", field.Key, formatConstraintNumber(*field.Min))
	}
	if field.Max != nil && number > *field.Max {
		return apperror.Invalidf("field %s must be at most %s", field.Key, formatConstraintNumber(*field.Max))
	}
	return nil
}

func formatConstraintNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

// numberValue converts any numeric value a decoded document can hold. It is
// the single definition of what counts as a number field value.
func numberValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int8:
		return float64(typed), true
	case int16:
		return float64(typed), true
	case int32:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case uint:
		return float64(typed), true
	case uint8:
		return float64(typed), true
	case uint16:
		return float64(typed), true
	case uint32:
		return float64(typed), true
	case uint64:
		return float64(typed), true
	case json.Number:
		parsed, err := typed.Float64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

// applyFieldDefaults returns document with each field's default_value filled
// in where the key is absent, including fields of block list items. A key that
// is present, even as null, is left alone: the caller chose that value. The
// input document is not modified.
func applyFieldDefaults(fields []models.ContentField, document map[string]interface{}) map[string]interface{} {
	result := make(map[string]interface{}, len(document)+len(fields))
	for key, value := range document {
		result[key] = value
	}
	for _, field := range fields {
		value, exists := result[field.Key]
		if !exists {
			if field.DefaultValue != nil {
				result[field.Key] = field.DefaultValue
			}
			continue
		}
		if field.Type != "block_list" {
			continue
		}
		items, ok := value.([]interface{})
		if !ok {
			continue
		}
		blocks := make(map[string]models.ContentBlock, len(field.Blocks))
		for _, block := range field.Blocks {
			blocks[block.Key] = block
		}
		filled := make([]interface{}, len(items))
		for index, rawItem := range items {
			filled[index] = rawItem
			item, ok := rawItem.(map[string]interface{})
			if !ok {
				continue
			}
			blockType, _ := item["_blockType"].(string)
			if block, ok := blocks[blockType]; ok {
				filled[index] = applyFieldDefaults(block.Fields, item)
			}
		}
		result[field.Key] = filled
	}
	return result
}
