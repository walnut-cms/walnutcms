package htmltiptap

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMarkdownRoundTrip(t *testing.T) {
	source := strings.Join([]string{
		"# Title",
		"",
		"Hello **bold** *italic* ~~gone~~ `x_y` [link](https://example.com) and a\\*star.",
		"",
		"- one",
		"- two",
		"  - nested",
		"",
		"1. first",
		"2. second",
		"",
		"> quote",
		"",
		"```go",
		"fmt.Println(1)",
		"```",
		"",
		"---",
		"",
		"| a | b |",
		"| --- | --- |",
		"| 1 | 2 |",
		"",
		"![alt](https://example.com/i.png)",
	}, "\n")
	document, err := FromMarkdown(source)
	if err != nil {
		t.Fatal(err)
	}
	if got := ToMarkdown(document); got != source {
		t.Fatalf("round trip changed the Markdown:\n--- got ---\n%s\n--- want ---\n%s", got, source)
	}

	// Stored documents come back from JSON with []interface{} and float64
	// values; rendering must not depend on the Go types the converter used.
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]interface{}
	if err := json.Unmarshal(encoded, &stored); err != nil {
		t.Fatal(err)
	}
	if got := ToMarkdown(stored); got != source {
		t.Fatalf("stored document renders differently:\n%s", got)
	}
}

func TestFromMarkdownDropsUnsafeContent(t *testing.T) {
	document, err := FromMarkdown("<script>alert(1)</script>\n\n[bad](javascript:alert(1)) <b>raw</b>")
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(document)
	for _, forbidden := range []string{"script", "javascript:", "alert(1)</", "<b>"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Errorf("converted document contains %q: %s", forbidden, encoded)
		}
	}
	if got := ToMarkdown(document); got != "bad raw" {
		t.Errorf("unsafe link rendered as %q", got)
	}
}

func TestToMarkdownEdgeCases(t *testing.T) {
	text := func(value string, marks ...string) map[string]interface{} {
		node := map[string]interface{}{"type": "text", "text": value}
		if len(marks) > 0 {
			list := []interface{}{}
			for _, mark := range marks {
				list = append(list, map[string]interface{}{"type": mark})
			}
			node["marks"] = list
		}
		return node
	}
	paragraph := func(content ...interface{}) map[string]interface{} {
		return map[string]interface{}{"type": "paragraph", "content": content}
	}
	document := map[string]interface{}{"type": "doc", "content": []interface{}{
		paragraph(text("a "), text("bold ", "bold"), text("b")),
		paragraph(text("use `x`", "code")),
		map[string]interface{}{"type": "codeBlock", "content": []interface{}{text("```\ninner\n```")}},
		paragraph(map[string]interface{}{"type": "text", "text": "site", "marks": []interface{}{
			map[string]interface{}{"type": "link", "attrs": map[string]interface{}{"href": "https://example.com/a (1)"}},
		}}),
	}}
	want := strings.Join([]string{
		"a **bold** b",
		"",
		"`` use `x` ``",
		"",
		"````",
		"```",
		"inner",
		"```",
		"````",
		"",
		"[site](<https://example.com/a (1)>)",
	}, "\n")
	if got := ToMarkdown(document); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if ToMarkdown(nil) != "" || ToMarkdown("plain") != "plain" {
		t.Error("non-document values must render as their text")
	}
}

func TestConvertKeepsSpacesBetweenInlineElements(t *testing.T) {
	document := convert(`<p><strong>bold</strong> <em>italic</em></p>`)
	if got := ToMarkdown(document); got != "**bold** *italic*" {
		t.Errorf("got %q", got)
	}
}

func TestConvertNestedListsAndCodeLanguage(t *testing.T) {
	document := convert(`<ul><li>parent<ul><li>child</li></ul></li><li><p>loose</p></li></ul><pre><code class="language-go">x</code></pre>`)
	content := docContent(t, document)
	item := nodeAt(t, content, 0)["content"].([]interface{})[0].(map[string]interface{})
	blocks := item["content"].([]interface{})
	if len(blocks) != 2 || blocks[0].(map[string]interface{})["type"] != "paragraph" || blocks[1].(map[string]interface{})["type"] != "bulletList" {
		t.Fatalf("nested list flattened: %v", blocks)
	}
	code := nodeAt(t, content, 1)
	if attrs, _ := code["attrs"].(map[string]interface{}); attrs["language"] != "go" {
		t.Errorf("code language lost: %v", code)
	}
	nestedOnly := convert(`<ul><li><ul><li>deep</li></ul></li></ul>`)
	first := nodeAt(t, docContent(t, nestedOnly), 0)["content"].([]interface{})[0].(map[string]interface{})
	if first["content"].([]interface{})[0].(map[string]interface{})["type"] != "paragraph" {
		t.Error("list item must start with a paragraph")
	}
}

// Text that looks like Markdown or HTML must come back exactly as typed,
// including at the start of a line after a hard break.
func TestMarkdownKeepsLiteralText(t *testing.T) {
	texts := []string{
		"Type <draft> here", "1 < 2 and 3 > 2", "&copy; 2026 & co", "x&#169;y", "a <!-- c --> b",
		"<https://example.com>", "https://example.com stays text", "www.example.com",
		"# not a heading", "1. not a list", "2026) also not", "- not a list", "+ plus", "> not a quote",
		"~~not struck~~", "---", "===", "```", "a *b* c", `trailing \`,
	}
	for _, text := range texts {
		for _, doc := range []map[string]interface{}{
			{"type": "doc", "content": []interface{}{
				map[string]interface{}{"type": "paragraph", "content": []interface{}{
					map[string]interface{}{"type": "text", "text": text},
				}},
			}},
			{"type": "doc", "content": []interface{}{
				map[string]interface{}{"type": "paragraph", "content": []interface{}{
					map[string]interface{}{"type": "text", "text": "first"},
					map[string]interface{}{"type": "hardBreak"},
					map[string]interface{}{"type": "text", "text": text},
				}},
			}},
		} {
			markdown := ToMarkdown(doc)
			back, err := FromMarkdown(markdown)
			if err != nil {
				t.Fatal(err)
			}
			want, _ := json.Marshal(doc)
			got, _ := json.Marshal(back)
			if string(want) != string(got) {
				t.Errorf("%q: Markdown %q came back as %s", text, markdown, got)
			}
		}
	}
}

// Underline and image titles have no plain Markdown form the parser keeps,
// so they travel as <u> and as the image title; both must come back intact.
func TestMarkdownKeepsUnderlineAndImageTitle(t *testing.T) {
	document := map[string]interface{}{"type": "doc", "content": []interface{}{
		map[string]interface{}{"type": "paragraph", "content": []interface{}{
			map[string]interface{}{"type": "text", "text": "plain "},
			map[string]interface{}{"type": "text", "text": "under", "marks": []interface{}{
				map[string]interface{}{"type": "underline"},
			}},
		}},
		map[string]interface{}{"type": "image", "attrs": map[string]interface{}{
			"src": "https://example.com/i.png", "alt": "alt", "title": `A "quoted" & titled image`,
		}},
	}}
	markdown := ToMarkdown(document)
	want := "plain <u>under</u>\n\n" + `![alt](https://example.com/i.png "A \"quoted\" \& titled image")`
	if markdown != want {
		t.Fatalf("got:\n%s\nwant:\n%s", markdown, want)
	}
	back, err := FromMarkdown(markdown)
	if err != nil {
		t.Fatal(err)
	}
	if again := ToMarkdown(back); again != markdown {
		t.Fatalf("round trip changed the Markdown:\n%s", again)
	}
	encoded, _ := json.Marshal(back)
	if !strings.Contains(string(encoded), `"underline"`) {
		t.Errorf("converted document lost the underline: %s", encoded)
	}
	image := back["content"].([]interface{})[1].(map[string]interface{})
	if title := attrString(image, "title"); title != `A "quoted" & titled image` {
		t.Errorf("image title came back as %q", title)
	}

	// Only the underline tag passes; other raw HTML is still dropped.
	other, err := FromMarkdown("<u>kept</u> <span>dropped</span> <b>bold</b>")
	if err != nil {
		t.Fatal(err)
	}
	if got := ToMarkdown(other); got != "<u>kept</u> dropped bold" {
		t.Errorf("raw HTML other than <u> rendered as %q", got)
	}
}

// An agent edits one block of a field; the blocks it left as it read them
// keep what Markdown cannot carry, such as table column widths.
func TestKeepUnchangedBlocks(t *testing.T) {
	cell := func(kind, text string, width interface{}) interface{} {
		return map[string]interface{}{
			"type":  kind,
			"attrs": map[string]interface{}{"colspan": 1, "rowspan": 1, "colwidth": width},
			"content": []interface{}{map[string]interface{}{"type": "paragraph", "content": []interface{}{
				map[string]interface{}{"type": "text", "text": text},
			}}},
		}
	}
	table := map[string]interface{}{"type": "table", "content": []interface{}{
		map[string]interface{}{"type": "tableRow", "content": []interface{}{cell("tableHeader", "a", []interface{}{240.0})}},
		map[string]interface{}{"type": "tableRow", "content": []interface{}{cell("tableCell", "1", []interface{}{240.0})}},
	}}
	stored := map[string]interface{}{"type": "doc", "content": []interface{}{
		map[string]interface{}{"type": "paragraph", "content": []interface{}{
			map[string]interface{}{"type": "text", "text": "Old intro"},
		}},
		table,
	}}
	edited := strings.Replace(ToMarkdown(stored), "Old intro", "New intro", 1)
	converted, err := FromMarkdown(edited)
	if err != nil {
		t.Fatal(err)
	}
	merged := KeepUnchangedBlocks(stored, converted)
	content := merged["content"].([]interface{})
	if len(content) != 2 {
		t.Fatalf("unexpected blocks %v", content)
	}
	if got := ToMarkdown(map[string]interface{}{"type": "doc", "content": content[:1]}); got != "New intro" {
		t.Errorf("edited block not taken from the update: %q", got)
	}
	encoded, _ := json.Marshal(content[1])
	if !strings.Contains(string(encoded), `"colwidth":[240]`) {
		t.Errorf("unchanged table lost its column widths: %s", encoded)
	}
	if got := KeepUnchangedBlocks("not a document", converted); got["content"] == nil {
		t.Error("a non-document previous value must leave the update as it is")
	}
}
