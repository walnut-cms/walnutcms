// Package content converts Ghost editor payloads to safe intermediate HTML.
package content

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	goldmarkhtml "github.com/yuin/goldmark/renderer/html"
)

func Convert(lexical, htmlContent, mobiledoc, plaintext string) (string, []string) {
	rendered, warnings := convert(lexical, htmlContent, mobiledoc, plaintext)
	return relativizeSiteLinks(rendered), warnings
}

func convert(lexical, htmlContent, mobiledoc, plaintext string) (string, []string) {
	if strings.TrimSpace(lexical) != "" {
		if rendered, warnings, err := renderLexical(lexical); err == nil {
			return rendered, warnings
		}
	}
	if strings.TrimSpace(htmlContent) != "" {
		return htmlContent, nil
	}
	if strings.TrimSpace(mobiledoc) != "" {
		if rendered, warnings, err := renderMobiledoc(mobiledoc); err == nil {
			return rendered, warnings
		}
	}
	if strings.TrimSpace(plaintext) != "" {
		return "<p>" + html.EscapeString(plaintext) + "</p>", []string{"rich content was unavailable; used plain text"}
	}
	return "", []string{"post had no convertible content"}
}

// siteLinkPattern matches links to the Ghost site itself. Ghost stores them
// with a __GHOST_URL__ placeholder for its own origin; on the new site they
// become root-relative links.
var siteLinkPattern = regexp.MustCompile(`(href=["'])__GHOST_URL__(/?)`)

func relativizeSiteLinks(rendered string) string {
	return siteLinkPattern.ReplaceAllString(rendered, "$1/")
}

// markdownRenderer renders Ghost Markdown cards. Raw HTML passes through:
// the CMS's HTML conversion keeps only the elements its editor supports.
var markdownRenderer = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(goldmarkhtml.WithUnsafe()),
)

func renderMarkdown(source string, warnings *[]string) string {
	var out bytes.Buffer
	if err := markdownRenderer.Convert([]byte(source), &out); err != nil {
		*warnings = append(*warnings, "Markdown card could not be rendered; kept as code")
		return "<pre>" + html.EscapeString(source) + "</pre>"
	}
	return out.String()
}

// figure renders an image with its alt text and caption. Ghost captions are
// HTML; the caption keeps their text.
func figure(src, alt, caption string) string {
	if !safeURL(src) {
		return ""
	}
	out := `<figure><img src="` + html.EscapeString(src) + `" alt="` + html.EscapeString(alt) + `">`
	if text := textOf(caption); text != "" {
		out += "<figcaption>" + html.EscapeString(text) + "</figcaption>"
	}
	return out + "</figure>"
}

var tagPattern = regexp.MustCompile(`<[^>]*>`)

// textOf returns the plain text of a Ghost HTML field.
func textOf(fragment string) string {
	return strings.TrimSpace(html.UnescapeString(tagPattern.ReplaceAllString(fragment, "")))
}

func linkParagraph(href, label string) string {
	if !safeURL(href) {
		return ""
	}
	if strings.TrimSpace(label) == "" {
		label = href
	}
	return `<p><a href="` + html.EscapeString(href) + `">` + html.EscapeString(label) + `</a></p>`
}

func stringField(node map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if value, ok := node[key].(string); ok && strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func metadataTitle(node map[string]interface{}) string {
	if metadata, ok := node["metadata"].(map[string]interface{}); ok {
		return stringField(metadata, "title")
	}
	return ""
}

func renderLexical(raw string) (string, []string, error) {
	var root map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &root); err != nil {
		return "", nil, err
	}
	if nested, ok := root["root"].(map[string]interface{}); ok {
		root = nested
	}
	var warnings []string
	return renderLexicalNode(root, &warnings), warnings, nil
}

func renderLexicalNode(node map[string]interface{}, warnings *[]string) string {
	typeName, _ := node["type"].(string)
	children := renderChildren(node, warnings)
	switch typeName {
	case "root":
		return children
	case "paragraph":
		return "<p>" + children + "</p>"
	case "heading", "extended-heading":
		tag, _ := node["tag"].(string)
		if len(tag) != 2 || tag[0] != 'h' || tag[1] < '1' || tag[1] > '6' {
			tag = "h2"
		}
		return "<" + tag + ">" + children + "</" + tag + ">"
	case "quote", "extended-quote", "aside":
		return "<blockquote><p>" + children + "</p></blockquote>"
	case "list":
		tag, _ := node["tag"].(string)
		if tag != "ol" {
			tag = "ul"
		}
		return "<" + tag + ">" + children + "</" + tag + ">"
	case "listitem":
		return "<li>" + children + "</li>"
	case "link", "extended-link":
		href, _ := node["url"].(string)
		if strings.HasPrefix(href, "#/portal") {
			*warnings = append(*warnings, "Ghost member portal link was removed")
			return children
		}
		if strings.TrimSpace(href) == "" {
			return children
		}
		if !safeLinkURL(href) {
			*warnings = append(*warnings, "unsafe Ghost link was removed")
			return children
		}
		return `<a href="` + html.EscapeString(href) + `">` + children + `</a>`
	case "text", "extended-text", "tab":
		text, _ := node["text"].(string)
		out := html.EscapeString(text)
		format := int(number(node["format"]))
		if format&16 != 0 {
			out = "<code>" + out + "</code>"
		}
		if format&8 != 0 {
			out = "<u>" + out + "</u>"
		}
		if format&4 != 0 {
			out = "<s>" + out + "</s>"
		}
		if format&2 != 0 {
			out = "<em>" + out + "</em>"
		}
		if format&1 != 0 {
			out = "<strong>" + out + "</strong>"
		}
		return out
	case "linebreak":
		return "<br>"
	case "horizontalrule":
		return "<hr>"
	case "codeblock", "code":
		code, _ := node["code"].(string)
		if code == "" {
			code, _ = node["text"].(string)
		}
		class := ""
		if language, _ := node["language"].(string); codeLanguagePattern.MatchString(language) {
			class = ` class="language-` + language + `"`
		}
		return "<pre><code" + class + ">" + html.EscapeString(code) + "</code></pre>"
	case "image":
		return figure(stringField(node, "src", "url"), stringField(node, "alt", "altText"), stringField(node, "caption"))
	case "gallery":
		var out strings.Builder
		if images, ok := node["images"].([]interface{}); ok {
			for _, raw := range images {
				if image, ok := raw.(map[string]interface{}); ok {
					out.WriteString(figure(stringField(image, "src"), stringField(image, "alt"), stringField(image, "caption")))
				}
			}
		}
		if caption := textOf(stringField(node, "caption")); caption != "" {
			out.WriteString("<p><em>" + html.EscapeString(caption) + "</em></p>")
		}
		return out.String()
	case "html":
		rawHTML, _ := node["html"].(string)
		return rawHTML
	case "markdown":
		markdown, _ := node["markdown"].(string)
		return renderMarkdown(markdown, warnings)
	case "bookmark":
		href := stringField(node, "url")
		out := linkParagraph(href, firstNonEmpty(metadataTitle(node), stringField(node, "title"), href))
		if caption := textOf(stringField(node, "caption")); caption != "" && out != "" {
			out += "<p><em>" + html.EscapeString(caption) + "</em></p>"
		}
		return out
	case "embed":
		href := stringField(node, "url")
		out := linkParagraph(href, firstNonEmpty(metadataTitle(node), href))
		if out == "" {
			*warnings = append(*warnings, "Ghost embed without a URL was removed")
			return ""
		}
		*warnings = append(*warnings, "embed "+href+" imported as a link")
		if caption := textOf(stringField(node, "caption")); caption != "" {
			out += "<p><em>" + html.EscapeString(caption) + "</em></p>"
		}
		return out
	case "video", "audio", "file":
		href := stringField(node, "src")
		out := linkParagraph(href, firstNonEmpty(stringField(node, "title", "fileTitle", "fileName"), href))
		if out == "" {
			*warnings = append(*warnings, fmt.Sprintf("Ghost %s card without a source was removed", typeName))
			return ""
		}
		*warnings = append(*warnings, fmt.Sprintf("%s %s imported as a link", typeName, href))
		if caption := textOf(stringField(node, "caption", "fileCaption")); caption != "" {
			out += "<p><em>" + html.EscapeString(caption) + "</em></p>"
		}
		return out
	case "button":
		return linkParagraph(stringField(node, "buttonUrl", "url"), stringField(node, "buttonText", "title"))
	case "callout":
		text := stringField(node, "calloutText")
		if !strings.Contains(text, "<p") {
			text = "<p>" + text + "</p>"
		}
		if emoji := strings.TrimSpace(stringField(node, "calloutEmoji")); emoji != "" {
			text = strings.Replace(text, ">", ">"+html.EscapeString(emoji)+" ", 1)
		}
		return "<blockquote>" + text + children + "</blockquote>"
	case "toggle":
		out := ""
		if heading := textOf(stringField(node, "heading")); heading != "" {
			out = "<p><strong>" + html.EscapeString(heading) + "</strong></p>"
		}
		return out + stringField(node, "content") + children
	case "header":
		out := ""
		if header := textOf(stringField(node, "header")); header != "" {
			out += "<h2>" + html.EscapeString(header) + "</h2>"
		}
		if subheader := textOf(stringField(node, "subheader")); subheader != "" {
			out += "<p>" + html.EscapeString(subheader) + "</p>"
		}
		if enabled, _ := node["buttonEnabled"].(bool); enabled {
			out += linkParagraph(stringField(node, "buttonUrl"), stringField(node, "buttonText"))
		}
		return out
	case "product":
		out := figure(stringField(node, "productImageSrc"), "", "")
		if title := textOf(stringField(node, "productTitle")); title != "" {
			out += "<h3>" + html.EscapeString(title) + "</h3>"
		}
		out += stringField(node, "productDescription")
		if enabled, _ := node["productButtonEnabled"].(bool); enabled {
			out += linkParagraph(stringField(node, "productUrl"), stringField(node, "productButton"))
		}
		return out
	case "call-to-action":
		out := stringField(node, "textValue")
		if enabled, _ := node["showButton"].(bool); enabled {
			out += linkParagraph(stringField(node, "buttonUrl"), stringField(node, "buttonText"))
		}
		return out
	case "paywall":
		// Marks where Ghost's free preview ends; the CMS has no paywall.
		return ""
	case "signup":
		*warnings = append(*warnings, "Ghost signup form card was removed")
		return ""
	case "email", "email-cta":
		*warnings = append(*warnings, "Ghost email-only card was removed")
		return ""
	case "":
		return children
	default:
		if text, ok := node["text"].(string); ok {
			// Inline nodes such as mentions and hashtags carry their text.
			return html.EscapeString(text)
		}
		*warnings = append(*warnings, fmt.Sprintf("unsupported Ghost card %q was simplified", typeName))
		if children != "" {
			return children
		}
		if href, _ := node["url"].(string); safeURL(href) {
			return `<p><a href="` + html.EscapeString(href) + `">` + html.EscapeString(href) + `</a></p>`
		}
	}
	return children
}

func renderChildren(node map[string]interface{}, warnings *[]string) string {
	var out strings.Builder
	children, _ := node["children"].([]interface{})
	for _, raw := range children {
		if child, ok := raw.(map[string]interface{}); ok {
			out.WriteString(renderLexicalNode(child, warnings))
		}
	}
	return out.String()
}

func renderMobiledoc(raw string) (string, []string, error) {
	var doc struct {
		Sections []json.RawMessage   `json:"sections"`
		Cards    [][]json.RawMessage `json:"cards"`
		Markups  [][]interface{}     `json:"markups"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return "", nil, err
	}
	var out strings.Builder
	var warnings []string
	for _, sectionRaw := range doc.Sections {
		var section []interface{}
		if json.Unmarshal(sectionRaw, &section) != nil || len(section) == 0 {
			continue
		}
		kind := int(number(section[0]))
		switch kind {
		case 1:
			tag := "p"
			if len(section) > 1 {
				if value, ok := section[1].(string); ok && value != "" {
					tag = value
				}
			}
			var text strings.Builder
			if len(section) > 2 {
				if markers, ok := section[2].([]interface{}); ok {
					for _, markerRaw := range markers {
						if marker, ok := markerRaw.([]interface{}); ok && len(marker) > 3 {
							if value, ok := marker[3].(string); ok {
								indices, _ := marker[1].([]interface{})
								text.WriteString(applyMobiledocMarkups(html.EscapeString(value), indices, doc.Markups, &warnings))
							}
						}
					}
				}
			}
			out.WriteString("<" + tag + ">" + text.String() + "</" + tag + ">")
		case 10:
			if len(section) < 2 {
				continue
			}
			index := int(number(section[1]))
			if index < 0 || index >= len(doc.Cards) || len(doc.Cards[index]) < 2 {
				continue
			}
			var name string
			var payload map[string]interface{}
			_ = json.Unmarshal(doc.Cards[index][0], &name)
			_ = json.Unmarshal(doc.Cards[index][1], &payload)
			out.WriteString(renderLegacyCard(name, payload, &warnings))
		}
	}
	return out.String(), warnings, nil
}

func applyMobiledocMarkups(value string, indices []interface{}, markups [][]interface{}, warnings *[]string) string {
	for index := len(indices) - 1; index >= 0; index-- {
		markupIndex := int(number(indices[index]))
		if markupIndex < 0 || markupIndex >= len(markups) || len(markups[markupIndex]) == 0 {
			continue
		}
		name, _ := markups[markupIndex][0].(string)
		switch name {
		case "strong", "b":
			value = "<strong>" + value + "</strong>"
		case "em", "i":
			value = "<em>" + value + "</em>"
		case "u":
			value = "<u>" + value + "</u>"
		case "s", "strike":
			value = "<s>" + value + "</s>"
		case "code":
			value = "<code>" + value + "</code>"
		case "a":
			if len(markups[markupIndex]) > 1 {
				if attrs, ok := markups[markupIndex][1].([]interface{}); ok {
					for i := 0; i+1 < len(attrs); i += 2 {
						key, _ := attrs[i].(string)
						href, _ := attrs[i+1].(string)
						if key == "href" && safeURL(href) {
							value = `<a href="` + html.EscapeString(href) + `">` + value + `</a>`
						}
					}
				}
			}
		default:
			*warnings = append(*warnings, fmt.Sprintf("unsupported Mobiledoc markup %q was removed", name))
		}
	}
	return value
}

func renderLegacyCard(name string, payload map[string]interface{}, warnings *[]string) string {
	switch name {
	case "image":
		if out := figure(stringField(payload, "src"), stringField(payload, "alt"), stringField(payload, "caption")); out != "" {
			return out
		}
	case "html":
		value, _ := payload["html"].(string)
		return value
	case "markdown", "card-markdown":
		value, _ := payload["markdown"].(string)
		return renderMarkdown(value, warnings)
	case "hr":
		return "<hr>"
	case "code":
		value, _ := payload["code"].(string)
		return "<pre><code>" + html.EscapeString(value) + "</code></pre>"
	case "embed", "bookmark":
		href, _ := payload["url"].(string)
		if safeURL(href) {
			return `<p><a href="` + html.EscapeString(href) + `">` + html.EscapeString(href) + `</a></p>`
		}
	}
	*warnings = append(*warnings, fmt.Sprintf("unsupported legacy Ghost card %q was simplified", name))
	return ""
}

var codeLanguagePattern = regexp.MustCompile(`^[A-Za-z0-9_+#.-]{1,40}$`)

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// safeLinkURL also accepts the in-page, query, mail, and phone links a
// link may use but an image source may not.
func safeLinkURL(value string) bool {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "#") || strings.HasPrefix(value, "?") {
		return true
	}
	if parsed, err := url.Parse(value); err == nil && (parsed.Scheme == "mailto" || parsed.Scheme == "tel") {
		return true
	}
	return safeURL(value)
}

func safeURL(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	if strings.HasPrefix(value, "/") || strings.HasPrefix(value, "__GHOST_URL__/") {
		return true
	}
	parsed, err := url.Parse(value)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https")
}

func number(value interface{}) float64 {
	if n, ok := value.(float64); ok {
		return n
	}
	return 0
}
