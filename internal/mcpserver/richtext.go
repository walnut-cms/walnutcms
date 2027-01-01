package mcpserver

import (
	"encoding/json"
	"fmt"
	"maps"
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
	matches, err := matchStoredItems(field, items, storedItems, path)
	if err != nil {
		return nil, err
	}
	result := slices.Clone(items)
	for index, raw := range items {
		item, _ := raw.(map[string]interface{})
		blockType, _ := item["_blockType"].(string)
		position := slices.IndexFunc(field.Blocks, func(block models.ContentBlock) bool { return block.Key == blockType })
		if position < 0 {
			continue
		}
		var storedItem map[string]interface{}
		if match := matches[index]; match >= 0 {
			storedItem, _ = storedItems[match].(map[string]interface{})
		}
		converted, err := convertRichText(field.Blocks[position].Fields, item, storedItem, path, convert)
		if err != nil {
			return nil, err
		}
		result[index] = converted
	}
	return result, nil
}

// matchStoredItems returns the index of the stored item each sent one stands
// for, or -1. An id decides when there is one. Without it, an item stands for
// the stored one it repeats unchanged, else for the one whose place it takes.
func matchStoredItems(field models.ContentField, items, stored []interface{}, path string) ([]int, error) {
	storedByID := make(map[string]int, len(stored))
	for index, raw := range stored {
		if id := itemID(raw); id != "" {
			storedByID[id] = index
		}
	}
	matches := make([]int, len(items))
	taken := make([]bool, len(stored))
	complete := true
	for index, raw := range items {
		match, found := storedByID[itemID(raw)]
		if !found {
			matches[index], complete = -1, false
			continue
		}
		matches[index], taken[match] = match, true
	}
	if complete || len(stored) == 0 {
		return matches, nil
	}

	shown, err := convertBlockRichText(field, stored, nil, path, renderRichText)
	if err != nil {
		return nil, err
	}
	sentContent, storedContent := itemContents(items), itemContents(shown.([]interface{}))

	// Items that read the same can be formatted differently. Pairing from the
	// end first, then in order, tells them apart on both sides of an edit.
	for index, match := len(items)-1, len(stored)-1; index >= 0 && match >= 0; index, match = index-1, match-1 {
		if matches[index] == match {
			continue
		}
		if matches[index] >= 0 || taken[match] || sentContent[index] != storedContent[match] {
			break
		}
		matches[index], taken[match] = match, true
	}
	first := make(map[string]int, len(stored))
	free := make(map[string][]int, len(stored))
	for index, content := range storedContent {
		if _, seen := first[content]; !seen {
			first[content] = index
		}
		if !taken[index] {
			free[content] = append(free[content], index)
		}
	}
	for index, content := range sentContent {
		if same := free[content]; matches[index] < 0 && len(same) > 0 {
			matches[index], taken[same[0]] = same[0], true
			free[content] = same[1:]
		}
	}
	for index, content := range sentContent {
		if matches[index] >= 0 {
			continue
		}
		if original, found := first[content]; found {
			matches[index] = original // A further copy keeps the form of the original.
		} else if index < len(stored) && !taken[index] {
			matches[index] = index
		}
	}
	return matches, nil
}

func itemID(raw interface{}) string {
	item, _ := raw.(map[string]interface{})
	id, _ := item["id"].(string)
	return id
}

// itemContents returns a comparable form of each item, leaving out its id.
func itemContents(items []interface{}) []string {
	contents := make([]string, len(items))
	for index, raw := range items {
		encoded, _ := json.Marshal(withoutID(raw)) // Decoded JSON always encodes.
		contents[index] = string(encoded)
	}
	return contents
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
