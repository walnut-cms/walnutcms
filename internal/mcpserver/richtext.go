package mcpserver

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/htmltiptap"
	"github.com/walnut-cms/walnutcms/internal/models"
)

// Agents read and write rich text as Markdown (or HTML on request); the CMS
// stores the editor's TipTap documents. Rich text is converted wherever the
// schema allows it, including inside block lists. Other field types pass
// through unchanged.

// richTextConverter converts one rich text value. stored is the value of the
// same field in the document being edited, or nil when there is none.
type richTextConverter func(path string, value, stored interface{}) (interface{}, error)

// convertRichText returns a copy of document with convert applied to every
// rich text value. stored is the document being edited, or nil. Neither
// document is changed.
func convertRichText(fields []models.ContentField, document, stored map[string]interface{}, path string, convert richTextConverter) (map[string]interface{}, error) {
	result := make(map[string]interface{}, len(document))
	maps.Copy(result, document)
	for _, field := range fields {
		value, ok := document[field.Key]
		if !ok || value == nil {
			continue
		}
		var err error
		switch field.Type {
		case "rich_text":
			result[field.Key], err = convert(path+field.Key, value, stored[field.Key])
		case "block_list":
			result[field.Key], err = convertBlockRichText(field, value, stored[field.Key], path+field.Key+".", convert)
		}
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

// convertBlockRichText converts the items of one block list. Items the schema
// does not describe are left for the content service to refuse.
func convertBlockRichText(field models.ContentField, value, stored interface{}, path string, convert richTextConverter) (interface{}, error) {
	items, ok := value.([]interface{})
	if !ok {
		return value, nil
	}
	storedItems, _ := stored.([]interface{})
	storedByID := make(map[string]map[string]interface{}, len(storedItems))
	for _, raw := range storedItems {
		item, _ := raw.(map[string]interface{})
		if id, _ := item["id"].(string); id != "" {
			storedByID[id] = item
		}
	}
	var shown []interface{} // the stored items as the agent reads them, without ids
	result := slices.Clone(items)
	for index, raw := range items {
		item, _ := raw.(map[string]interface{})
		blockType, _ := item["_blockType"].(string)
		position := slices.IndexFunc(field.Blocks, func(block models.ContentBlock) bool { return block.Key == blockType })
		if position < 0 {
			continue
		}
		id, _ := item["id"].(string)
		storedItem, found := storedByID[id]
		if !found && len(storedItems) > 0 {
			if shown == nil {
				rendered, err := convertBlockRichText(field, stored, nil, path, renderRichText)
				if err != nil {
					return nil, err
				}
				shown, _ = rendered.([]interface{})
				for i, raw := range shown {
					shown[i] = withoutID(raw)
				}
			}
			if match := matchWithoutID(withoutID(item), shown, index); match >= 0 {
				storedItem, _ = storedItems[match].(map[string]interface{})
			}
		}
		converted, err := convertRichText(field.Blocks[position].Fields, item, storedItem, path, convert)
		if err != nil {
			return nil, err
		}
		result[index] = converted
	}
	return result, nil
}

// matchWithoutID finds the stored item a sent one stands for when no id says
// so: the one it repeats unchanged, trying the same position first, else the
// one it takes the place of. It returns -1 when there is neither.
func matchWithoutID(sent interface{}, shown []interface{}, position int) int {
	repeats := func(item interface{}) bool { return reflect.DeepEqual(item, sent) }
	if position < len(shown) && repeats(shown[position]) {
		return position
	}
	if match := slices.IndexFunc(shown, repeats); match >= 0 || position >= len(shown) {
		return match
	}
	return position
}

func withoutID(raw interface{}) interface{} {
	item, ok := raw.(map[string]interface{})
	if !ok {
		return raw
	}
	item = maps.Clone(item)
	delete(item, "id")
	return item
}

func renderRichText(_ string, value, _ interface{}) (interface{}, error) {
	return htmltiptap.ToMarkdown(value), nil
}

// documentForAgent renders the rich text of a stored document as Markdown.
func documentForAgent(contentType *models.ContentType, document models.JSONMap) (map[string]interface{}, error) {
	schema, err := contentType.DecodeSchema()
	if err != nil {
		return nil, toolError(err, "content type")
	}
	return convertRichText(schema.Fields, document, nil, "", renderRichText)
}

// documentFromAgent converts rich text strings to TipTap documents. format
// is "markdown" (the default) or "html". Objects are taken as TipTap JSON.
// previous is the stored document being edited, or nil for a new entry. Text
// the agent left as it read it keeps its stored form, so what Markdown cannot
// carry, such as table column widths, survives an edit elsewhere: a block
// list is sent whole, so most of its text is usually unchanged.
func documentFromAgent(contentType *models.ContentType, fields map[string]interface{}, format string, previous models.JSONMap) (models.JSONMap, error) {
	if format == "" {
		format = "markdown"
	}
	if format != "markdown" && format != "html" {
		return nil, fmt.Errorf("rich_text_format must be markdown or html")
	}
	schema, err := contentType.DecodeSchema()
	if err != nil {
		return nil, toolError(err, "content type")
	}
	return convertRichText(schema.Fields, fields, previous, "", func(path string, value, stored interface{}) (interface{}, error) {
		text, ok := value.(string)
		if !ok {
			return value, nil
		}
		if document, ok := stored.(map[string]interface{}); ok && strings.TrimSpace(text) == htmltiptap.ToMarkdown(document) {
			return document, nil
		}
		var converted map[string]interface{}
		if format == "html" {
			converted = htmltiptap.FromHTML(text)
		} else {
			var err error
			if converted, err = htmltiptap.FromMarkdown(text); err != nil {
				return nil, fmt.Errorf("field %s: %w", path, err)
			}
		}
		return htmltiptap.KeepUnchangedBlocks(stored, converted), nil
	})
}
