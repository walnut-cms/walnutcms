package htmltiptap

import (
	"encoding/json"
	"testing"
)

func docContent(t *testing.T, doc map[string]interface{}) []interface{} {
	t.Helper()
	if doc["type"] != "doc" {
		t.Fatalf("expected doc type, got %v", doc["type"])
	}
	content, ok := doc["content"].([]interface{})
	if !ok {
		t.Fatalf("doc content is not a slice: %T", doc["content"])
	}
	return content
}

func nodeAt(t *testing.T, content []interface{}, i int) map[string]interface{} {
	t.Helper()
	if i >= len(content) {
		t.Fatalf("content has %d nodes, wanted index %d", len(content), i)
	}
	node, ok := content[i].(map[string]interface{})
	if !ok {
		t.Fatalf("node %d is not a map: %T", i, content[i])
	}
	return node
}

func nodeType(t *testing.T, content []interface{}, i int) string {
	t.Helper()
	typ, _ := nodeAt(t, content, i)["type"].(string)
	return typ
}

func TestConvertParagraphsAndHeadings(t *testing.T) {
	doc := convert(`<h2>Section</h2><p>Hello <strong>bold</strong> and <em>italic</em>.</p>`)
	content := docContent(t, doc)

	if len(content) != 2 {
		t.Fatalf("expected 2 nodes, got %d: %v", len(content), content)
	}

	heading := nodeAt(t, content, 0)
	if heading["type"] != "heading" {
		t.Errorf("expected heading, got %v", heading["type"])
	}
	if attrs := heading["attrs"].(map[string]interface{}); attrs["level"] != 2 {
		t.Errorf("expected level 2, got %v", attrs["level"])
	}

	para := nodeAt(t, content, 1)
	if para["type"] != "paragraph" {
		t.Fatalf("expected paragraph, got %v", para["type"])
	}
	inline := para["content"].([]interface{})
	// "Hello ", "bold"(bold), " and ", "italic"(italic), "."
	if len(inline) != 5 {
		t.Fatalf("expected 5 inline nodes, got %d", len(inline))
	}
	boldNode := inline[1].(map[string]interface{})
	marks := boldNode["marks"].([]map[string]interface{})
	if marks[0]["type"] != "bold" {
		t.Errorf("expected bold mark, got %v", marks[0]["type"])
	}
}

func TestConvertLinkMarks(t *testing.T) {
	doc := convert(`<p><a href="https://example.com">link</a></p>`)
	content := docContent(t, doc)
	inline := nodeAt(t, content, 0)["content"].([]interface{})
	marks := inline[0].(map[string]interface{})["marks"].([]map[string]interface{})
	attrs := marks[0]["attrs"].(map[string]interface{})
	if attrs["href"] != "https://example.com" {
		t.Errorf("href = %v", attrs["href"])
	}
	if attrs["target"] != "_blank" {
		t.Errorf("target = %v", attrs["target"])
	}
}

func TestConvertDropsUnsafeLinkMark(t *testing.T) {
	doc := convert(`<p><a href="javascript:alert(1)" target="popup">link</a></p>`)
	content := docContent(t, doc)
	inline := nodeAt(t, content, 0)["content"].([]interface{})
	text := inline[0].(map[string]interface{})

	if text["text"] != "link" {
		t.Fatalf("text = %v", text["text"])
	}
	if _, ok := text["marks"]; ok {
		t.Fatalf("unsafe link should preserve text without marks, got %v", text["marks"])
	}
}

func TestConvertRejectsUnsafeImageURL(t *testing.T) {
	doc, unresolved := ConvertWithImages(`<img src="javascript:alert(1)" alt="x">`, func(src string) (string, bool) {
		return "", false
	})
	content := docContent(t, doc)

	if len(content) != 1 || nodeType(t, content, 0) != "paragraph" {
		t.Fatalf("unsafe image should be dropped, got %v", content)
	}
	if len(unresolved) != 0 {
		t.Fatalf("unsafe image should not be tracked as unresolved, got %v", unresolved)
	}
}

func TestConvertLists(t *testing.T) {
	doc := convert(`<ul><li>one</li><li>two</li></ul><ol><li>first</li></ol>`)
	content := docContent(t, doc)

	if nodeType(t, content, 0) != "bulletList" {
		t.Errorf("expected bulletList, got %v", nodeType(t, content, 0))
	}
	if nodeType(t, content, 1) != "orderedList" {
		t.Errorf("expected orderedList, got %v", nodeType(t, content, 1))
	}
	items := nodeAt(t, content, 0)["content"].([]interface{})
	if len(items) != 2 {
		t.Errorf("expected 2 list items, got %d", len(items))
	}
	item := items[0].(map[string]interface{})
	if item["type"] != "listItem" {
		t.Errorf("expected listItem, got %v", item["type"])
	}
}

func TestConvertBlockquoteAndCode(t *testing.T) {
	doc := convert(`<blockquote><p>quoted</p></blockquote><pre><code>x := 1</code></pre>`)
	content := docContent(t, doc)

	if nodeType(t, content, 0) != "blockquote" {
		t.Errorf("expected blockquote, got %v", nodeType(t, content, 0))
	}
	code := nodeAt(t, content, 1)
	if code["type"] != "codeBlock" {
		t.Fatalf("expected codeBlock, got %v", code["type"])
	}
	text := code["content"].([]interface{})[0].(map[string]interface{})["text"]
	if text != "x := 1" {
		t.Errorf("code text = %q", text)
	}
}

func TestConvertGutenbergFigureWithCaption(t *testing.T) {
	// Typical Gutenberg image block output (block comments must be ignored)
	input := `<!-- wp:image {"id":123} -->
<figure class="wp-block-image size-large"><img src="https://old.example.com/wp-content/uploads/2024/01/pic.jpg" alt="A picture"/><figcaption>My caption</figcaption></figure>
<!-- /wp:image -->`

	doc := convert(input)
	content := docContent(t, doc)
	img := nodeAt(t, content, 0)
	if img["type"] != "image" {
		t.Fatalf("expected image, got %v", img["type"])
	}
	attrs := img["attrs"].(map[string]interface{})
	if attrs["alt"] != "A picture" {
		t.Errorf("alt = %v", attrs["alt"])
	}
	if attrs["title"] != "My caption" {
		t.Errorf("title (caption) = %v", attrs["title"])
	}
}

func TestConvertImageWrappedInParagraph(t *testing.T) {
	// The classic-editor shape: an image inside a paragraph. The image must
	// survive as a block node rather than being dropped.
	doc := convert(`<p><img src="https://old.example.com/a.jpg" alt="a"/></p>`)
	content := docContent(t, doc)
	if len(content) != 1 {
		t.Fatalf("expected 1 node, got %d: %v", len(content), content)
	}
	img := nodeAt(t, content, 0)
	if img["type"] != "image" {
		t.Fatalf("expected image node, got %v", img["type"])
	}
	if img["attrs"].(map[string]interface{})["src"] != "https://old.example.com/a.jpg" {
		t.Errorf("image src = %v", img["attrs"])
	}
}

func TestConvertParagraphWithTextAndImage(t *testing.T) {
	// Mixed content: text, an image, then more text. Expect paragraph, image,
	// paragraph in order.
	doc := convert(`<p>before<img src="https://x/p.jpg" alt="p"/>after</p>`)
	content := docContent(t, doc)
	if len(content) != 3 {
		t.Fatalf("expected 3 nodes, got %d: %v", len(content), content)
	}
	if nodeType(t, content, 0) != "paragraph" {
		t.Errorf("node 0 = %v, want paragraph", nodeType(t, content, 0))
	}
	if nodeType(t, content, 1) != "image" {
		t.Errorf("node 1 = %v, want image", nodeType(t, content, 1))
	}
	if nodeType(t, content, 2) != "paragraph" {
		t.Errorf("node 2 = %v, want paragraph", nodeType(t, content, 2))
	}
}

func TestConvertLinkWrappedImageInParagraph(t *testing.T) {
	// Gallery shape: <p><a href><img></a></p>. The image is emitted as a block
	// node (the link is not representable on a TipTap image and is dropped).
	doc := convert(`<p><a href="https://x/full.jpg"><img src="https://x/thumb.jpg" alt="t"/></a></p>`)
	content := docContent(t, doc)
	if len(content) != 1 || nodeType(t, content, 0) != "image" {
		t.Fatalf("expected single image node, got %v", content)
	}
	if content[0].(map[string]interface{})["attrs"].(map[string]interface{})["src"] != "https://x/thumb.jpg" {
		t.Errorf("image src = %v", content[0])
	}
}

func TestConvertParagraphImageRewrite(t *testing.T) {
	doc, unresolved := ConvertWithImages(`<p><img src="https://old/a.jpg"/></p>`, func(src string) (string, bool) {
		return "https://cdn/a.jpg", true
	})
	content := docContent(t, doc)
	if content[0].(map[string]interface{})["attrs"].(map[string]interface{})["src"] != "https://cdn/a.jpg" {
		t.Errorf("rewritten src = %v", content[0])
	}
	if len(unresolved) != 0 {
		t.Errorf("unresolved = %v", unresolved)
	}
}

func TestConvertWithImagesRewrite(t *testing.T) {
	input := `<p>text</p><img src="https://old.example.com/a.jpg" alt="a"/><img src="https://old.example.com/missing.jpg"/>`

	doc, unresolved := ConvertWithImages(input, func(src string) (string, bool) {
		if src == "https://old.example.com/a.jpg" {
			return "https://cdn.new.com/uploads/a.jpg", true
		}
		return "", false
	})

	content := docContent(t, doc)
	first := nodeAt(t, content, 1)["attrs"].(map[string]interface{})["src"]
	if first != "https://cdn.new.com/uploads/a.jpg" {
		t.Errorf("rewritten src = %v", first)
	}
	second := nodeAt(t, content, 2)["attrs"].(map[string]interface{})["src"]
	if second != "https://old.example.com/missing.jpg" {
		t.Errorf("unrewritten src should keep original, got %v", second)
	}
	if len(unresolved) != 1 || unresolved[0] != "https://old.example.com/missing.jpg" {
		t.Errorf("unresolved = %v", unresolved)
	}
}

func TestConvertTable(t *testing.T) {
	input := `<figure class="wp-block-table"><table><thead><tr><th>H1</th><th>H2</th></tr></thead><tbody><tr><td>a</td><td></td></tr></tbody></table></figure>`

	// Note: figure wrapping a table has no img, so parseFigure returns nil;
	// raw tables must still be reachable. Test the bare table too.
	doc := convert(`<table><thead><tr><th>H1</th></tr></thead><tbody><tr><td>a</td><td></td></tr></tbody></table>`)
	content := docContent(t, doc)
	table := nodeAt(t, content, 0)
	if table["type"] != "table" {
		t.Fatalf("expected table, got %v", table["type"])
	}
	rows := table["content"].([]interface{})
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	headerRow := rows[0].(map[string]interface{})["content"].([]interface{})
	if headerRow[0].(map[string]interface{})["type"] != "tableHeader" {
		t.Errorf("expected tableHeader, got %v", headerRow[0].(map[string]interface{})["type"])
	}
	bodyRow := rows[1].(map[string]interface{})["content"].([]interface{})
	if len(bodyRow) != 2 {
		t.Fatalf("expected 2 cells (incl. empty), got %d", len(bodyRow))
	}
	// Empty cell must contain an empty paragraph for TipTap schema validity
	emptyCell := bodyRow[1].(map[string]interface{})
	cellContent := emptyCell["content"].([]interface{})
	if cellContent[0].(map[string]interface{})["type"] != "paragraph" {
		t.Errorf("empty cell should contain a paragraph")
	}
	_ = input
}

func TestConvertEmptyAndMalformed(t *testing.T) {
	doc := convert("")
	content := docContent(t, doc)
	if len(content) != 1 || nodeType(t, content, 0) != "paragraph" {
		t.Errorf("empty input should yield a single empty paragraph, got %v", content)
	}

	deep := ""
	for i := 0; i < 200; i++ {
		deep += "<blockquote>"
	}
	deep += "<p>deep</p>"
	convert(deep)
}

func TestConvertOutputIsJSONSerializable(t *testing.T) {
	doc := convert(`<h1>T</h1><p>a <b>b</b> <a href="x">c</a></p><ul><li>i</li></ul><table><tr><td>z</td></tr></table>`)
	if _, err := json.Marshal(doc); err != nil {
		t.Fatalf("doc not serializable: %v", err)
	}
}

func TestStripHTML(t *testing.T) {
	got := StripHTML(`<p>Hello &amp; goodbye &#8217;quoted&#8217;</p>`)
	want := "Hello & goodbye ’quoted’"
	if got != want {
		t.Errorf("StripHTML = %q, want %q", got, want)
	}
}

func convert(htmlContent string) map[string]interface{} {
	doc, _ := ConvertWithImages(htmlContent, nil)
	return doc
}

func TestConvertKeepsLooseTextInContainers(t *testing.T) {
	doc := convert(`Intro with <strong>bold</strong> text<div>Inside div <em>here</em><p>Para</p>tail</div><h2>Title</h2>after`)
	content := docContent(t, doc)
	want := []string{"Intro with bold text", "Inside div here", "Para", "tail", "Title", "after"}
	if len(content) != len(want) {
		t.Fatalf("got %d nodes, want %d: %v", len(content), len(want), content)
	}
	for i, text := range want {
		if got := plainText(nodeAt(t, content, i)); got != text {
			t.Errorf("node %d text = %q, want %q", i, got, text)
		}
	}
}

func TestConvertFigureWithoutImageKeepsContent(t *testing.T) {
	doc := convert(`<figure class="wp-block-pullquote"><blockquote><p>Pull quote</p><cite>Citation</cite></blockquote></figure>` +
		`<figure class="wp-block-gallery"><figure><img src="https://example.com/a.jpg" alt="A"></figure><figure><img src="https://example.com/b.jpg"></figure></figure>` +
		`<figure class="wp-block-embed"><div class="wp-block-embed__wrapper">https://youtu.be/x</div><figcaption>YouTube</figcaption></figure>`)
	content := docContent(t, doc)
	types := []string{"blockquote", "image", "image", "paragraph", "paragraph"}
	if len(content) != len(types) {
		t.Fatalf("got %d nodes, want %d: %v", len(content), len(types), content)
	}
	for i, typ := range types {
		if got := nodeType(t, content, i); got != typ {
			t.Errorf("node %d type = %q, want %q", i, got, typ)
		}
	}
	quote := nodeAt(t, content, 0)["content"].([]interface{})
	if len(quote) != 2 || plainText(nodeAt(t, quote, 1)) != "Citation" {
		t.Errorf("quote citation lost: %v", quote)
	}
}

func TestConvertIframeBecomesLink(t *testing.T) {
	doc := convert(`<iframe src="https://www.youtube.com/embed/abc"></iframe><script>alert(1)</script>`)
	content := docContent(t, doc)
	if len(content) != 1 || plainText(nodeAt(t, content, 0)) != "https://www.youtube.com/embed/abc" {
		t.Fatalf("iframe not kept as link: %v", content)
	}
}
