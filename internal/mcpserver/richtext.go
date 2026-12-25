package mcpserver

import (
	"fmt"

	"github.com/walnut-cms/walnutcms/internal/htmltiptap"
	"github.com/walnut-cms/walnutcms/internal/models"
)

// Agents read and write rich text as Markdown (or HTML on request); the CMS
// stores the editor's TipTap documents. Only top-level rich_text fields are
// converted. Other field types pass through unchanged.

func richTextFields(contentType *models.ContentType) map[string]bool {
	keys := map[string]bool{}
	fields, _ := contentType.Schema["fields"].([]interface{})
	for _, raw := range fields {
		field, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		if fieldType, _ := field["type"].(string); fieldType == "rich_text" {
			if key, _ := field["key"].(string); key != "" {
				keys[key] = true
			}
		}
	}
	return keys
}

// documentForAgent renders rich text fields of a stored document as
// Markdown.
func documentForAgent(contentType *models.ContentType, document models.JSONMap) map[string]interface{} {
	result := make(map[string]interface{}, len(document))
	richText := richTextFields(contentType)
	for key, value := range document {
		if richText[key] {
			result[key] = htmltiptap.ToMarkdown(value)
			continue
		}
		result[key] = value
	}
	return result
}

// documentFromAgent converts rich text strings to TipTap documents. format
// is "markdown" (the default) or "html". Objects are taken as TipTap JSON.
// previous is the stored document being edited, or nil for a new entry: a
// block the agent left as it read it keeps its stored form, so what
// Markdown cannot carry, such as table column widths, survives an edit
// elsewhere in the field.
func documentFromAgent(contentType *models.ContentType, fields map[string]interface{}, format string, previous models.JSONMap) (models.JSONMap, error) {
	if format == "" {
		format = "markdown"
	}
	if format != "markdown" && format != "html" {
		return nil, fmt.Errorf("rich_text_format must be markdown or html")
	}
	richText := richTextFields(contentType)
	document := make(models.JSONMap, len(fields))
	for key, value := range fields {
		text, isString := value.(string)
		if !richText[key] || !isString {
			document[key] = value
			continue
		}
		var converted map[string]interface{}
		if format == "html" {
			converted = htmltiptap.FromHTML(text)
		} else {
			var err error
			if converted, err = htmltiptap.FromMarkdown(text); err != nil {
				return nil, fmt.Errorf("field %s: %w", key, err)
			}
		}
		document[key] = htmltiptap.KeepUnchangedBlocks(previous[key], converted)
	}
	return document, nil
}
