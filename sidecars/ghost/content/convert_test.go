package content

import (
	"strings"
	"testing"
)

func TestLexicalConversion(t *testing.T) {
	raw := `{"root":{"type":"root","children":[{"type":"paragraph","children":[{"type":"text","text":"Bold","format":1}]},{"type":"bookmark","url":"https://example.com","title":"Example"}]}}`
	got, warnings := Convert(raw, "", "", "")
	if len(warnings) != 0 {
		t.Fatalf("warnings=%v", warnings)
	}
	if !strings.Contains(got, "<strong>Bold</strong>") || !strings.Contains(got, "https://example.com") {
		t.Fatalf("conversion=%s", got)
	}
}

func TestUnsupportedLexicalCardWarns(t *testing.T) {
	raw := `{"root":{"type":"root","children":[{"type":"mystery","url":"https://example.com"}]}}`
	got, warnings := Convert(raw, "", "", "")
	if len(warnings) != 1 || !strings.Contains(got, "https://example.com") {
		t.Fatalf("got=%s warnings=%v", got, warnings)
	}
}

func TestLexicalCardsKeepTheirContent(t *testing.T) {
	raw := `{"root":{"type":"root","children":[
		{"type":"extended-heading","tag":"h2","children":[{"type":"extended-text","text":"Heading"}]},
		{"type":"extended-quote","children":[{"type":"extended-text","text":"Quoted"}]},
		{"type":"callout","calloutText":"<p>Callout <b>text</b></p>","calloutEmoji":"💡"},
		{"type":"toggle","heading":"<span>Toggle heading</span>","content":"<p>Toggle body</p>"},
		{"type":"button","buttonText":"Subscribe","buttonUrl":"https://example.com/subscribe"},
		{"type":"image","src":"https://example.com/a.jpg","alt":"Alt text","caption":"<span>Caption</span>"},
		{"type":"markdown","markdown":"## MD heading\n\n- item **bold**"},
		{"type":"paragraph","children":[{"type":"link","url":"__GHOST_URL__/about/","children":[{"type":"text","text":"About"}]}]},
		{"type":"paywall"}
	]}}`
	got, warnings := Convert(raw, "", "", "")
	if len(warnings) != 0 {
		t.Errorf("warnings=%v", warnings)
	}
	for _, want := range []string{
		"<h2>Heading</h2>",
		"<blockquote><p>Quoted</p></blockquote>",
		"<p>💡 Callout <b>text</b></p>",
		"<p><strong>Toggle heading</strong></p><p>Toggle body</p>",
		`<a href="https://example.com/subscribe">Subscribe</a>`,
		`alt="Alt text"><figcaption>Caption</figcaption>`,
		"<h2>MD heading</h2>",
		"<strong>bold</strong>",
		`<a href="/about/">About</a>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "__GHOST_URL__") {
		t.Errorf("site placeholder left in links: %s", got)
	}
}
