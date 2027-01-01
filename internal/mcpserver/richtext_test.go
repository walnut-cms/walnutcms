package mcpserver

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/models"
)

func landingType() *models.ContentType {
	return &models.ContentType{Schema: models.JSONMap{"fields": []interface{}{
		map[string]interface{}{"key": "title", "type": "text"},
		map[string]interface{}{"key": "body", "type": "rich_text"},
		map[string]interface{}{"key": "sections", "type": "block_list", "blocks": []interface{}{
			map[string]interface{}{"key": "quote", "fields": []interface{}{
				map[string]interface{}{"key": "author", "type": "text"},
				map[string]interface{}{"key": "text", "type": "rich_text"},
			}},
			map[string]interface{}{"key": "code", "fields": []interface{}{
				map[string]interface{}{"key": "text", "type": "text"},
			}},
		}},
	}}}
}

func richDoc(blocks ...interface{}) map[string]interface{} {
	return map[string]interface{}{"type": "doc", "content": blocks}
}

func paragraph(text string) map[string]interface{} {
	return map[string]interface{}{"type": "paragraph", "content": []interface{}{
		map[string]interface{}{"type": "text", "text": text},
	}}
}

// wideTable has a column width, which Markdown cannot carry.
func wideTable(text string, width float64) map[string]interface{} {
	return map[string]interface{}{"type": "table", "content": []interface{}{
		map[string]interface{}{"type": "tableRow", "content": []interface{}{map[string]interface{}{
			"type":    "tableHeader",
			"attrs":   map[string]interface{}{"colspan": 1.0, "rowspan": 1.0, "colwidth": []interface{}{width}},
			"content": []interface{}{paragraph(text)},
		}}},
	}}
}

func quote(id string, text interface{}) map[string]interface{} {
	return map[string]interface{}{"id": id, "_blockType": "quote", "author": "**Ada**", "text": text}
}

// roundTrip decodes a document from its JSON, as reading it from the database
// or from an app's request does.
func roundTrip(t *testing.T, document map[string]interface{}) map[string]interface{} {
	t.Helper()
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func sectionsOf(t *testing.T, document map[string]interface{}) []map[string]interface{} {
	t.Helper()
	items, ok := document["sections"].([]interface{})
	if !ok {
		t.Fatalf("sections = %#v", document["sections"])
	}
	sections := make([]map[string]interface{}, len(items))
	for index, item := range items {
		sections[index] = item.(map[string]interface{})
	}
	return sections
}

func TestRichTextInsideBlockListsIsConverted(t *testing.T) {
	for _, tc := range []struct{ format, text string }{
		{"", "Some **bold** text"},
		{"markdown", "Some **bold** text"},
		{"html", "<p>Some <strong>bold</strong> text</p>"},
	} {
		sent := map[string]interface{}{"body": tc.text, "sections": []interface{}{
			quote("a", tc.text),
			map[string]interface{}{"_blockType": "code", "text": tc.text},
		}}
		stored, err := documentFromAgent(landingType(), sent, tc.format, nil)
		if err != nil {
			t.Fatal(err)
		}
		sections := sectionsOf(t, stored)
		if !reflect.DeepEqual(sections[0]["text"], stored["body"]) {
			t.Errorf("format %q: nested rich text = %#v, want the same document as the top-level field %#v", tc.format, sections[0]["text"], stored["body"])
		}
		// A text field stays text, even when another block uses its key for
		// rich text.
		if sections[0]["author"] != "**Ada**" || sections[1]["text"] != tc.text {
			t.Errorf("format %q: text fields changed: %#v", tc.format, sections)
		}
		if sent["sections"].([]interface{})[0].(map[string]interface{})["text"] != tc.text {
			t.Errorf("format %q: the app's input was changed", tc.format)
		}

		shown, err := documentForAgent(landingType(), roundTrip(t, stored))
		if err != nil {
			t.Fatal(err)
		}
		if got := sectionsOf(t, shown)[0]["text"]; got != "Some **bold** text" {
			t.Errorf("format %q: the app reads %#v back", tc.format, got)
		}
	}
}

func TestReadingLeavesTheStoredDocumentUnchanged(t *testing.T) {
	stored := roundTrip(t, map[string]interface{}{"sections": []interface{}{quote("a", richDoc(paragraph("Hello")))}})
	before := roundTrip(t, stored)
	if _, err := documentForAgent(landingType(), stored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored, before) {
		t.Errorf("stored document changed to %#v", stored)
	}
}

// A block list is sent whole, so an app that edits one block also sends back
// the text of all the others. Those must not lose what Markdown cannot carry.
func TestUnchangedTextInsideBlockListsKeepsItsStoredForm(t *testing.T) {
	stored := roundTrip(t, map[string]interface{}{"sections": []interface{}{
		// Markdown drops the empty paragraph as well as the column width.
		quote("a", richDoc(paragraph("First"), map[string]interface{}{"type": "paragraph"}, wideTable("One", 240))),
		quote("b", richDoc(paragraph("Second"), wideTable("Two", 320))),
	}})
	original := sectionsOf(t, stored)

	read := func() []map[string]interface{} {
		shown, err := documentForAgent(landingType(), stored)
		if err != nil {
			t.Fatal(err)
		}
		return sectionsOf(t, roundTrip(t, shown))
	}
	write := func(items ...interface{}) []map[string]interface{} {
		t.Helper()
		changed, err := documentFromAgent(landingType(), map[string]interface{}{"sections": items}, "", stored)
		if err != nil {
			t.Fatal(err)
		}
		return sectionsOf(t, changed)
	}

	t.Run("one block edited", func(t *testing.T) {
		items := read()
		items[1]["text"] = "Edited\n\n" + items[1]["text"].(string)[len("Second\n\n"):]
		written := write(items[0], items[1])
		if !reflect.DeepEqual(written[0], original[0]) {
			t.Errorf("untouched block = %#v, want %#v", written[0], original[0])
		}
		want := richDoc(paragraph("Edited"), wideTable("Two", 320))
		if got := roundTrip(t, written[1])["text"]; !reflect.DeepEqual(got, roundTrip(t, want)) {
			t.Errorf("edited block = %#v, want %#v", got, want)
		}
	})
	t.Run("blocks reordered around a new one", func(t *testing.T) {
		items := read()
		written := write(items[1], map[string]interface{}{"_blockType": "quote", "text": "New"}, items[0])
		if !reflect.DeepEqual(written[0], original[1]) || !reflect.DeepEqual(written[2], original[0]) {
			t.Errorf("moved blocks = %#v", written)
		}
	})
	t.Run("ids left out", func(t *testing.T) {
		items := read()
		delete(items[0], "id")
		if written := write(items[0], items[1]); !reflect.DeepEqual(written[0]["text"], original[0]["text"]) {
			t.Errorf("block without an id = %#v", written[0])
		}
	})
	t.Run("ids left out after a removed block", func(t *testing.T) {
		items := read()
		delete(items[1], "id")
		if written := write(items[1]); !reflect.DeepEqual(written[0]["text"], original[1]["text"]) {
			t.Errorf("moved block without an id = %#v", written[0])
		}
	})
}

// The dashboard gives an id only to the blocks it adds, so one an app created
// without an id has none, however much an editor has formatted it since.
func TestBlocksStoredWithoutIDsKeepTheirFormWhenMoved(t *testing.T) {
	block := func(text string, width float64) map[string]interface{} {
		item := quote("", richDoc(paragraph(text), wideTable("Cell", width)))
		delete(item, "id")
		return item
	}
	stored := roundTrip(t, map[string]interface{}{"sections": []interface{}{
		block("First", 100), block("Same", 200), block("Same", 300), block("Last", 400),
	}})
	original := sectionsOf(t, stored)
	for _, tc := range []struct {
		name string
		sent []int
	}{
		{"unmoved", []int{0, 1, 2, 3}},
		{"first removed", []int{1, 2, 3}},
		{"reordered", []int{3, 1, 2, 0}},
		{"new block first", []int{-1, 0, 1, 2, 3}},
		{"new block before the twins", []int{0, -1, 1, 2, 3}},
		{"first twin replaced", []int{0, -1, 2, 3}},
		{"twin copied", []int{0, 1, 2, 3, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shown, err := documentForAgent(landingType(), stored)
			if err != nil {
				t.Fatal(err)
			}
			read := sectionsOf(t, roundTrip(t, shown))
			var sent []interface{}
			for _, index := range tc.sent {
				if index < 0 {
					sent = append(sent, map[string]interface{}{"_blockType": "quote", "text": "New"})
					continue
				}
				sent = append(sent, read[index])
			}
			changed, err := documentFromAgent(landingType(), map[string]interface{}{"sections": sent}, "", stored)
			if err != nil {
				t.Fatal(err)
			}
			written := sectionsOf(t, changed)
			for position, index := range tc.sent {
				if index >= 0 && !reflect.DeepEqual(written[position], original[index]) {
					t.Errorf("block %d = %#v, want %#v", index, written[position], original[index])
				}
			}
		})
	}
}

func TestBlockWithoutIDDoesNotTakeTheFormOfOneSentWithItsID(t *testing.T) {
	stored := roundTrip(t, map[string]interface{}{"sections": []interface{}{
		quote("a", richDoc(wideTable("Same", 200))), quote("b", richDoc(wideTable("Same", 300))),
	}})
	shown, err := documentForAgent(landingType(), stored)
	if err != nil {
		t.Fatal(err)
	}
	read := sectionsOf(t, roundTrip(t, shown))
	delete(read[1], "id")
	changed, err := documentFromAgent(landingType(), map[string]interface{}{"sections": []interface{}{read[1], read[0]}}, "", stored)
	if err != nil {
		t.Fatal(err)
	}
	original, written := sectionsOf(t, stored), sectionsOf(t, changed)
	if !reflect.DeepEqual(written[0]["text"], original[1]["text"]) || !reflect.DeepEqual(written[1], original[0]) {
		t.Errorf("swapped blocks = %#v", written)
	}
}

// Older versions stored nested rich text as the raw string the app sent, which
// the editor shows as empty. Sending it back unchanged must repair it.
func TestRawTextStoredByOlderVersionsIsRepaired(t *testing.T) {
	stored := models.JSONMap{"sections": []interface{}{quote("a", "Some **bold** text")}}
	shown, err := documentForAgent(landingType(), stored)
	if err != nil {
		t.Fatal(err)
	}
	if got := sectionsOf(t, shown)[0]["text"]; got != "Some **bold** text" {
		t.Fatalf("the app reads %#v", got)
	}
	written, err := documentFromAgent(landingType(), shown, "", stored)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := sectionsOf(t, written)[0]["text"].(map[string]interface{}); !ok {
		t.Errorf("stored text = %#v, want an editor document", sectionsOf(t, written)[0]["text"])
	}
}

// Values that do not fit the schema reach the content service as sent, so its
// validation can name the problem.
func TestValuesOutsideTheSchemaPassThrough(t *testing.T) {
	sent := map[string]interface{}{
		"unknown": "x",
		"body":    nil,
		"sections": []interface{}{
			"not a block",
			map[string]interface{}{"text": "no type"},
			map[string]interface{}{"_blockType": "missing", "text": "x"},
			map[string]interface{}{"_blockType": "quote", "text": nil, "extra": "x"},
		},
	}
	for _, stored := range []models.JSONMap{nil, {"sections": "not a list"}, {"sections": []interface{}{"x", nil}}} {
		written, err := documentFromAgent(landingType(), sent, "", stored)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(map[string]interface{}(written), sent) {
			t.Errorf("written = %#v, want %#v", written, sent)
		}
	}
	written, err := documentFromAgent(landingType(), map[string]interface{}{"sections": "text"}, "", nil)
	if err != nil || written["sections"] != "text" {
		t.Errorf("a block list that is not a list = %#v, %v", written, err)
	}
}
