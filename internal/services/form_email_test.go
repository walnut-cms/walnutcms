package services

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func numberedAddresses(prefix string, count int) []string {
	addresses := make([]string, count)
	for i := range addresses {
		addresses[i] = fmt.Sprintf("%s%d@example.com", prefix, i)
	}
	return addresses
}

func TestEmailEnvelopeSplitsIntoAcceptedMessages(t *testing.T) {
	for name, test := range map[string]struct {
		to, cc, bcc int
		messages    int
	}{
		"fits":               {to: 10, cc: 20, bcc: 20, messages: 1},
		"too many":           {to: 60, cc: 60, bcc: 0, messages: 3},
		"only cc is left":    {to: 0, cc: 3, bcc: 2, messages: 1},
		"only bcc is left":   {to: 0, cc: 0, bcc: 4, messages: 4},
		"bcc past the limit": {to: 50, cc: 0, bcc: 2, messages: 3},
		"nobody":             {messages: 0},
	} {
		t.Run(name, func(t *testing.T) {
			envelope := emailEnvelope{
				To: numberedAddresses("to", test.to), Cc: numberedAddresses("cc", test.cc), Bcc: numberedAddresses("bcc", test.bcc),
			}
			messages := envelope.messages()
			if len(messages) != test.messages {
				t.Fatalf("got %d messages, want %d", len(messages), test.messages)
			}
			seen := map[string]bool{}
			for _, message := range messages {
				if len(message.To) == 0 || len(message.To)+len(message.Cc)+len(message.Bcc) > maxEmailRecipients {
					t.Fatalf("a provider would refuse %+v", message)
				}
				for _, address := range slices.Concat(message.To, message.Cc, message.Bcc) {
					if seen[address] {
						t.Fatalf("%s gets the message twice", address)
					}
					seen[address] = true
				}
				if len(message.To)+len(message.Cc) > 1 && slices.ContainsFunc(slices.Concat(message.To, message.Cc), func(address string) bool {
					return strings.HasPrefix(address, "bcc")
				}) {
					t.Fatalf("a hidden recipient became visible in %+v", message)
				}
			}
			if len(seen) != test.to+test.cc+test.bcc {
				t.Fatalf("reached %d of %d people", len(seen), test.to+test.cc+test.bcc)
			}
		})
	}
}

func TestInsertedAnswersCannotCarryLinks(t *testing.T) {
	for answer, want := range map[string]string{
		"Priya Shah":                   "Priya Shah",
		"Dr. A.B. Smith Jr.":           "Dr. A.B. Smith Jr.",
		"Hi https://evil.test/x there": "Hi there",
		"visit www.evil now":           "visit now",
		"win evil.com!":                "win",
		"(evil.co.uk/path)":            "",
		"mail other@evil.com":          "mail",
		"EVIL.COM":                     "",
		"пример.рф":                    "",
		"evil.github.io login":         "login",
		"ada@visitor.example":          "ada@visitor.example",
		"version 1.2.3 at 10.30":       "version 1.2.3 at 10.30",
		strings.Repeat("a", 150):       strings.Repeat("a", 100) + "…",
		"line one\nline two\t!":        "line one line two !",
	} {
		if got := insertableAnswer(answer, "ada@visitor.example"); got != want {
			t.Errorf("insertableAnswer(%q) = %q, want %q", answer, got, want)
		}
	}
}

func TestEmailDocumentRendersOnlyItsOwnMarkup(t *testing.T) {
	text := func(value string, marks ...any) map[string]any {
		return map[string]any{"type": "text", "text": value, "marks": marks}
	}
	document := map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "paragraph", "content": []any{
			text("Hello {name} <script>", map[string]any{"type": "bold"}, map[string]any{"type": "italic"}),
			map[string]any{"type": "hardBreak"},
			text("our site", map[string]any{"type": "link", "attrs": map[string]any{"href": `https://example.com/?a="b"&c`}}),
		}},
		map[string]any{"type": "orderedList", "content": []any{
			map[string]any{"type": "listItem", "content": []any{map[string]any{"type": "paragraph", "content": []any{text("First")}}}},
		}},
	}}
	if err := validateEmailDocument(document); err != nil {
		t.Fatal(err)
	}
	html := string(renderEmailDocument(document, func(text string) string { return strings.ReplaceAll(text, "{name}", "<b>Ada</b>") }))
	for _, want := range []string{
		"<strong><em>Hello &lt;b&gt;Ada&lt;/b&gt; &lt;script&gt;</em></strong><br>",
		`<a href="https://example.com/?a=&#34;b&#34;&amp;c"`, "<ol ", "First</p></li></ol>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in:\n%s", want, html)
		}
	}
	if got := emailDocumentText(document); got != "Hello {name} <script>\nour site\nFirst\n" {
		t.Errorf("text = %q", got)
	}

	for name, broken := range map[string]map[string]any{
		"not a document": {"type": "paragraph"},
		"image":          {"type": "doc", "content": []any{map[string]any{"type": "image"}}},
		"other mark":     {"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{text("x", map[string]any{"type": "strike"})}}}},
		"relative link":  {"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{text("x", map[string]any{"type": "link", "attrs": map[string]any{"href": "/about"}})}}}},
		"too long":       paragraphDocument(strings.Repeat("a", maxEmailDocumentBytes)),
	} {
		if err := validateEmailDocument(broken); err == nil {
			t.Errorf("expected %s to be refused", name)
		}
	}
}

func paragraphDocument(text string) map[string]any {
	return map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text}}},
	}}
}

func TestEmailSubjectIsOneSafeLine(t *testing.T) {
	if got := emailSubject("Hi\r\nBcc: x@example.com\x00", "fallback"); got != "Hi Bcc: x@example.com" {
		t.Errorf("got %q", got)
	}
	if got := emailSubject(" \n ", "New  response"); got != "New response" {
		t.Errorf("got %q", got)
	}
}

func TestVisitorInboxTreatsSpellingsOfOneAddressAlike(t *testing.T) {
	for address, want := range map[string]string{
		"Ada@Visitor.example":         "ada@visitor.example",
		"ada+news@visitor.example":    "ada@visitor.example",
		"a.da@visitor.example":        "a.da@visitor.example",
		"J.Doe@gmail.com":             "jdoe@gmail.com",
		"jd.oe+shop@googlemail.com":   "jdoe@gmail.com",
		"j.doe@gmail.com.example.com": "j.doe@gmail.com.example.com",
	} {
		if got := visitorInbox(address); got != want {
			t.Errorf("visitorInbox(%q) = %q, want %q", address, got, want)
		}
	}
}
