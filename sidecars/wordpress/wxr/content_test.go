package wxr

import (
	"strings"
	"testing"
)

func TestWpautopClassicContent(t *testing.T) {
	got := wpautop("First line\nsecond line\n\nSecond paragraph with <a href=\"https://x.test\">link</a>.\n<h2>Heading</h2>\nAfter heading\n<pre>keep\n\nthis</pre>")
	for _, want := range []string{
		"<p>First line<br />\nsecond line</p>",
		"<p>Second paragraph with <a href=\"https://x.test\">link</a>.</p>",
		"<h2>Heading</h2>",
		"<p>After heading</p>",
		"<pre>keep\n\nthis</pre>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("wpautop output missing %q:\n%s", want, got)
		}
	}
}

func TestRenderContentLeavesBlockContentStructure(t *testing.T) {
	raw := "<!-- wp:paragraph -->\n<p>One</p>\n<!-- /wp:paragraph -->\n\n<!-- wp:paragraph -->\n<p>Two</p>\n<!-- /wp:paragraph -->"
	got, warnings := renderContent(raw, "1", newMediaIndex())
	if got != raw || len(warnings) != 0 {
		t.Fatalf("block content changed: %q %v", got, warnings)
	}
}

func TestRenderContentEmbedsBecomeLinks(t *testing.T) {
	got, warnings := renderContent("Intro\n\nhttps://www.youtube.com/watch?v=abc\n\n[embed]https://vimeo.com/1[/embed]", "1", newMediaIndex())
	for _, want := range []string{
		`<a href="https://www.youtube.com/watch?v=abc">`,
		`<a href="https://vimeo.com/1">`,
		"<p>Intro</p>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if len(warnings) != 2 {
		t.Errorf("warnings = %v, want one per embed", warnings)
	}
}

func TestRenderContentCaptionAndGallery(t *testing.T) {
	media := newMediaIndex()
	media.add(attachment{id: "10", url: "https://old.test/a.jpg", alt: "A", caption: "First", parent: "5", menuOrder: 2})
	media.add(attachment{id: "11", url: "https://old.test/b.jpg", parent: "5", menuOrder: 1})
	media.add(attachment{id: "12", url: "https://old.test/c.jpg", parent: "6"})

	raw := `[caption id="attachment_9" width="300"]<img src="https://old.test/x.jpg" alt="x" /> Caption text[/caption]` + "\n\n[gallery]\n\n[gallery ids=\"12\"]\n\n[[gallery]]"
	got, warnings := renderContent(raw, "5", media)
	if len(warnings) != 0 {
		t.Errorf("unexpected warnings %v", warnings)
	}
	for _, want := range []string{
		`<figure><img src="https://old.test/x.jpg" alt="x" /><figcaption>Caption text</figcaption></figure>`,
		`<img src="https://old.test/b.jpg" alt="">`,
		`<img src="https://old.test/a.jpg" alt="A"><figcaption>First</figcaption>`,
		`<img src="https://old.test/c.jpg"`,
		"[gallery]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Index(got, "b.jpg") > strings.Index(got, "a.jpg") {
		t.Errorf("gallery ignored menu order: %s", got)
	}
}

func TestRenderContentWarnsOnUnknownShortcodes(t *testing.T) {
	got, warnings := renderContent(`Price [price currency="usd"] and a note [sic].`, "1", newMediaIndex())
	if !strings.Contains(got, `[price currency="usd"]`) || !strings.Contains(got, "[sic]") {
		t.Fatalf("text changed: %s", got)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "[price]") {
		t.Fatalf("warnings = %v", warnings)
	}
}
