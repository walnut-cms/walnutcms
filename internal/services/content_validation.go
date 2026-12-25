package services

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
)

func validateSchema(schema models.ContentSchema) error {
	seen := make(map[string]struct{}, len(schema.Fields))
	for _, field := range schema.Fields {
		if _, exists := seen[field.Key]; exists {
			return apperror.Invalidf("duplicate field key %s", field.Key)
		}
		seen[field.Key] = struct{}{}
		if err := validateFieldDefinition(field); err != nil {
			return err
		}
	}
	return nil
}

func validateFieldDefinition(field models.ContentField) error {
	var walk func(models.ContentField, int) error
	walk = func(current models.ContentField, depth int) error {
		if !contentKeyPattern.MatchString(strings.TrimSpace(current.Key)) {
			return apperror.Invalidf("field key %s must use lowercase letters, numbers, and underscores", current.Key)
		}
		if strings.TrimSpace(current.Label) == "" {
			return apperror.Invalidf("field %s label is required", current.Key)
		}

		switch current.Type {
		case "text", "textarea", "rich_text", "number", "boolean", "date", "datetime", "json", "select", "media", "reference", "block_list":
		default:
			return apperror.Invalidf("field %s has unsupported type %s", current.Key, current.Type)
		}

		if current.Type == "select" && len(current.Options) == 0 {
			return apperror.Invalidf("field %s requires options", current.Key)
		}
		if current.Type == "reference" {
			for _, allowedType := range current.AllowedTypes {
				if !contentKeyPattern.MatchString(strings.TrimSpace(allowedType)) {
					return apperror.Invalidf("field %s has invalid allowed type %s", current.Key, allowedType)
				}
			}
		}
		if current.Type == "block_list" {
			if depth > 0 {
				return apperror.Invalidf("field %s cannot contain nested block lists", current.Key)
			}
			if len(current.Blocks) == 0 {
				return apperror.Invalidf("field %s requires at least one block", current.Key)
			}

			blockKeys := make(map[string]struct{}, len(current.Blocks))
			for _, block := range current.Blocks {
				if !contentKeyPattern.MatchString(strings.TrimSpace(block.Key)) {
					return apperror.Invalidf("block key %s must use lowercase letters, numbers, and underscores", block.Key)
				}
				if strings.TrimSpace(block.Label) == "" {
					return apperror.Invalidf("block %s label is required", block.Key)
				}
				if _, exists := blockKeys[block.Key]; exists {
					return apperror.Invalidf("duplicate block key %s", block.Key)
				}
				blockKeys[block.Key] = struct{}{}

				nestedKeys := make(map[string]struct{}, len(block.Fields))
				for _, nestedField := range block.Fields {
					if _, exists := nestedKeys[nestedField.Key]; exists {
						return apperror.Invalidf("duplicate block field key %s", nestedField.Key)
					}
					nestedKeys[nestedField.Key] = struct{}{}
					if err := walk(nestedField, depth+1); err != nil {
						return err
					}
				}
			}
		}

		return validateFieldConstraints(current)
	}

	return walk(field, 0)
}

func (s *ContentService) validateDocument(siteID string, schema models.ContentSchema, document models.JSONMap) error {
	if document == nil {
		document = models.JSONMap{}
	}

	fieldByKey := make(map[string]models.ContentField, len(schema.Fields))
	for _, field := range schema.Fields {
		fieldByKey[field.Key] = field
	}

	for key := range document {
		if _, ok := fieldByKey[key]; !ok {
			return apperror.Invalidf("field %s is not defined in schema", key)
		}
	}

	for _, field := range schema.Fields {
		value, exists := document[field.Key]
		if !exists || value == nil {
			if field.Required {
				return apperror.Invalidf("field %s is required", field.Key)
			}
			continue
		}
		if err := validateFieldValue(field, value); err != nil {
			return err
		}
	}

	return s.validateDocumentLinks(siteID, schema.Fields, document)
}

type fieldLinks struct {
	path  string
	field models.ContentField
	ids   []uuid.UUID
}

// validateDocumentLinks checks every media and reference field, including
// fields nested in block lists, against the site's assets and entries. The
// document shape must already be valid. It issues at most one query for
// assets and one for entries, however many fields the document has.
func (s *ContentService) validateDocumentLinks(siteID string, fields []models.ContentField, document models.JSONMap) error {
	var media, references []fieldLinks
	err := walkDocumentFields(fields, document, "", func(path string, field models.ContentField, value any) error {
		if field.Type != "media" && field.Type != "reference" {
			return nil
		}
		rawIDs, err := validateStringArray(field, value)
		if err != nil {
			return err
		}
		links := fieldLinks{path: path, field: field, ids: make([]uuid.UUID, 0, len(rawIDs))}
		for _, rawID := range rawIDs {
			id, err := uuid.Parse(rawID)
			if err != nil {
				if field.Type == "media" {
					return apperror.Invalidf("field %s contains an invalid asset id", path)
				}
				return apperror.Invalidf("field %s contains an invalid reference id", path)
			}
			links.ids = append(links.ids, id)
		}
		if len(links.ids) == 0 {
			return nil
		}
		if field.Type == "media" {
			media = append(media, links)
		} else {
			references = append(references, links)
		}
		return nil
	})
	if err != nil {
		return err
	}

	if len(media) > 0 {
		var found []uuid.UUID
		if err := s.db.Model(&models.Asset{}).
			Where("site_id = ? AND id IN ? AND deletion_pending = FALSE", siteID, uniqueLinkIDs(media)).
			Pluck("id", &found).Error; err != nil {
			return err
		}
		existing := make(map[uuid.UUID]struct{}, len(found))
		for _, id := range found {
			existing[id] = struct{}{}
		}
		for _, links := range media {
			for _, id := range links.ids {
				if _, ok := existing[id]; !ok {
					return apperror.Invalidf("field %s contains one or more missing assets", links.path)
				}
			}
		}
	}

	if len(references) > 0 {
		var entries []models.ContentEntry
		if err := s.db.Select("id", "content_type_id").
			Preload("ContentType", func(db *gorm.DB) *gorm.DB { return db.Select("id", "key") }).
			Where("site_id = ? AND id IN ?", siteID, uniqueLinkIDs(references)).
			Find(&entries).Error; err != nil {
			return err
		}
		typeKeyByEntry := make(map[uuid.UUID]string, len(entries))
		for _, entry := range entries {
			typeKeyByEntry[entry.ID] = entry.ContentType.Key
		}
		for _, links := range references {
			for _, id := range links.ids {
				typeKey, ok := typeKeyByEntry[id]
				if !ok {
					return apperror.Invalidf("field %s contains one or more missing references", links.path)
				}
				if len(links.field.AllowedTypes) > 0 && !slices.Contains(links.field.AllowedTypes, typeKey) {
					return apperror.Invalidf("field %s references unsupported content type %s", links.path, typeKey)
				}
			}
		}
	}

	return nil
}

func uniqueLinkIDs(groups []fieldLinks) []uuid.UUID {
	seen := make(map[uuid.UUID]struct{})
	result := make([]uuid.UUID, 0)
	for _, group := range groups {
		for _, id := range group.ids {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				result = append(result, id)
			}
		}
	}
	return result
}

// walkDocumentFields visits every schema field that has a non-nil value in
// document and descends into block_list items whose block type the schema
// defines. path is the dotted key path ("blocks.image") used in messages.
// Values are passed as stored; callers validate shapes they depend on.
func walkDocumentFields(fields []models.ContentField, document map[string]interface{}, prefix string, visit func(path string, field models.ContentField, value any) error) error {
	for _, field := range fields {
		value, ok := document[field.Key]
		if !ok || value == nil {
			continue
		}
		path := field.Key
		if prefix != "" {
			path = prefix + "." + field.Key
		}
		if err := visit(path, field, value); err != nil {
			return err
		}
		if field.Type != "block_list" {
			continue
		}
		items, _ := value.([]interface{})
		if len(items) == 0 {
			continue
		}
		blocks := make(map[string]models.ContentBlock, len(field.Blocks))
		for _, block := range field.Blocks {
			blocks[block.Key] = block
		}
		for _, rawItem := range items {
			item, ok := rawItem.(map[string]interface{})
			if !ok {
				continue
			}
			blockType, _ := item["_blockType"].(string)
			block, ok := blocks[blockType]
			if !ok {
				continue
			}
			if err := walkDocumentFields(block.Fields, item, path, visit); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateFieldValue(field models.ContentField, value any) error {
	if field.Multiple && field.Type != "block_list" {
		items, ok := value.([]interface{})
		if !ok {
			stringItems, stringErr := interfaceArrayToStrings(value)
			if stringErr != nil {
				return apperror.Invalidf("field %s must be an array", field.Key)
			}

			items = make([]interface{}, 0, len(stringItems))
			for _, item := range stringItems {
				items = append(items, item)
			}
		}

		singleField := field
		singleField.Multiple = false
		for _, item := range items {
			if err := validateFieldValue(singleField, item); err != nil {
				return err
			}
		}
		return nil
	}

	switch field.Type {
	case "text", "textarea":
		raw, ok := value.(string)
		if !ok {
			return apperror.Invalidf("field %s must be a string", field.Key)
		}
		if err := validateTextConstraints(field, raw); err != nil {
			return err
		}
	case "rich_text":
		switch value.(type) {
		case string, map[string]interface{}, models.JSONMap, []interface{}:
		default:
			return apperror.Invalidf("field %s must be a rich text value", field.Key)
		}
	case "number":
		if !isNumber(value) {
			return apperror.Invalidf("field %s must be a number", field.Key)
		}
		if err := validateNumberConstraints(field, value); err != nil {
			return err
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return apperror.Invalidf("field %s must be a boolean", field.Key)
		}
	case "date":
		raw, ok := value.(string)
		if !ok {
			return apperror.Invalidf("field %s must be a date string", field.Key)
		}
		if _, err := time.Parse("2006-01-02", raw); err != nil {
			return apperror.Invalidf("field %s must use YYYY-MM-DD", field.Key)
		}
	case "datetime":
		raw, ok := value.(string)
		if !ok {
			return apperror.Invalidf("field %s must be an ISO datetime string", field.Key)
		}
		if _, err := time.Parse(time.RFC3339, raw); err != nil {
			if _, errNano := time.Parse(time.RFC3339Nano, raw); errNano != nil {
				return apperror.Invalidf("field %s must use RFC3339 datetime format", field.Key)
			}
		}
	case "json":
		if _, err := json.Marshal(value); err != nil {
			return apperror.Invalidf("field %s must contain valid JSON data", field.Key)
		}
	case "select":
		raw, ok := value.(string)
		if !ok {
			return apperror.Invalidf("field %s must be a string", field.Key)
		}
		valid := false
		for _, option := range field.Options {
			if option.Value == raw {
				valid = true
				break
			}
		}
		if !valid {
			return apperror.Invalidf("field %s contains an unsupported option", field.Key)
		}
	case "media", "reference":
		raw, ok := value.(string)
		if !ok || strings.TrimSpace(raw) == "" {
			return apperror.Invalidf("field %s must be a string id", field.Key)
		}
	case "block_list":
		items, ok := value.([]interface{})
		if !ok {
			return apperror.Invalidf("field %s must be an array of blocks", field.Key)
		}

		blockByKey := make(map[string]models.ContentBlock, len(field.Blocks))
		for _, block := range field.Blocks {
			blockByKey[block.Key] = block
		}

		for _, rawItem := range items {
			itemMap, ok := rawItem.(map[string]interface{})
			if !ok {
				return apperror.Invalidf("field %s contains an invalid block item", field.Key)
			}

			blockType, ok := itemMap["_blockType"].(string)
			if !ok || strings.TrimSpace(blockType) == "" {
				return apperror.Invalidf("field %s block items require _blockType", field.Key)
			}

			block, ok := blockByKey[blockType]
			if !ok {
				return apperror.Invalidf("field %s contains an unknown block type %s", field.Key, blockType)
			}

			nestedByKey := make(map[string]models.ContentField, len(block.Fields))
			for _, nestedField := range block.Fields {
				nestedByKey[nestedField.Key] = nestedField
			}

			for nestedKey := range itemMap {
				if nestedKey == "_blockType" || nestedKey == "id" {
					continue
				}
				if _, ok := nestedByKey[nestedKey]; !ok {
					return apperror.Invalidf("field %s contains an unknown block field %s", field.Key, nestedKey)
				}
			}

			for _, nestedField := range block.Fields {
				nestedValue, exists := itemMap[nestedField.Key]
				if (!exists || nestedValue == nil) && nestedField.Required {
					return apperror.Invalidf("field %s.%s is required", field.Key, nestedField.Key)
				}
				if exists && nestedValue != nil {
					if err := validateFieldValue(nestedField, nestedValue); err != nil {
						return err
					}
				}
			}
		}
	}

	return nil
}

func validateStringArray(field models.ContentField, value any) ([]string, error) {
	if field.Multiple {
		return interfaceArrayToStrings(value)
	}

	raw, ok := value.(string)
	if !ok {
		return nil, apperror.Invalidf("field %s must be a string", field.Key)
	}
	return []string{raw}, nil
}

func interfaceArrayToStrings(value any) ([]string, error) {
	switch typed := value.(type) {
	case []string:
		return append([]string{}, typed...), nil
	case []interface{}:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			raw, ok := item.(string)
			if !ok {
				return nil, apperror.Invalid("array values must be strings")
			}
			result = append(result, raw)
		}
		return result, nil
	default:
		return nil, apperror.Invalid("value must be an array of strings")
	}
}

func isNumber(value any) bool {
	_, ok := numberValue(value)
	return ok
}

func decodeSchema(input models.JSONMap) (models.ContentSchema, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return models.ContentSchema{}, err
	}

	if len(payload) == 0 || string(payload) == "null" {
		return models.ContentSchema{Fields: []models.ContentField{}}, nil
	}

	var schema models.ContentSchema
	if err := json.Unmarshal(payload, &schema); err != nil {
		return models.ContentSchema{}, err
	}
	if schema.Fields == nil {
		schema.Fields = []models.ContentField{}
	}
	return schema, nil
}

func schemaToMap(schema models.ContentSchema) (models.JSONMap, error) {
	payload, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}

	var result models.JSONMap
	if err := json.Unmarshal(payload, &result); err != nil {
		return nil, err
	}
	return result, nil
}
