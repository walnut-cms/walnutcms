package services

import (
	"encoding/json"
	"html/template"
	"net/url"
	"slices"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/htmltiptap"
)

const (
	maxEmailDocumentBytes = 64 * 1024
	maxEmailDocumentDepth = 12
)

// emailDocumentChildren lists the TipTap nodes an email body may contain and
// what each may hold. Mail apps render these the same way; the rest of the
// content editor's nodes are left out on purpose.
var emailDocumentChildren = map[string][]string{
	"doc":         {"paragraph", "bulletList", "orderedList"},
	"paragraph":   {"text", "hardBreak"},
	"bulletList":  {"listItem"},
	"orderedList": {"listItem"},
	"listItem":    {"paragraph", "bulletList", "orderedList"},
	"text":        nil,
	"hardBreak":   nil,
}

var emailDocumentMarks = []string{"bold", "italic", "link"}

func validateEmailDocument(document map[string]interface{}) error {
	encoded, err := json.Marshal(document)
	if err != nil || len(encoded) > maxEmailDocumentBytes {
		return apperror.Invalid("the email message is too long")
	}
	if document["type"] != "doc" {
		return apperror.Invalid("the email message must be a rich text document")
	}
	return validateEmailNode(document, 0)
}

func validateEmailNode(node map[string]interface{}, depth int) error {
	if depth > maxEmailDocumentDepth {
		return apperror.Invalid("the email message is nested too deeply")
	}
	nodeType, _ := node["type"].(string)
	for _, mark := range htmltiptap.NodeList(node["marks"]) {
		markType, _ := mark["type"].(string)
		if !slices.Contains(emailDocumentMarks, markType) {
			return apperror.Invalidf("an email message cannot use %q text", markType)
		}
		if markType == "link" && emailLinkURL(mark) == "" {
			return apperror.Invalid("links in an email message must start with https://, http:// or mailto:")
		}
	}
	for _, child := range htmltiptap.NodeList(node["content"]) {
		childType, _ := child["type"].(string)
		if !slices.Contains(emailDocumentChildren[nodeType], childType) {
			return apperror.Invalidf("an email message cannot contain %q there", childType)
		}
		if err := validateEmailNode(child, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// emailLinkURL returns the link's address, or "" when it could not work or is
// unsafe in an email, where relative links lead nowhere.
func emailLinkURL(mark map[string]interface{}) string {
	attrs, _ := mark["attrs"].(map[string]interface{})
	href, _ := attrs["href"].(string)
	href = strings.TrimSpace(href)
	parsed, err := url.Parse(href)
	if err != nil {
		return ""
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		if parsed.Host == "" {
			return ""
		}
	case "mailto":
	default:
		return ""
	}
	return href
}

// emailDocumentText is the document's text, one line per block.
func emailDocumentText(document map[string]interface{}) string {
	var text strings.Builder
	var walk func(map[string]interface{})
	walk = func(node map[string]interface{}) {
		if value, ok := node["text"].(string); ok {
			text.WriteString(value)
		}
		for _, child := range htmltiptap.NodeList(node["content"]) {
			walk(child)
		}
		if node["type"] == "paragraph" || node["type"] == "hardBreak" {
			text.WriteByte('\n')
		}
	}
	walk(document)
	return text.String()
}

// renderEmailDocument returns the document as HTML with inline styles, which
// is all mail apps apply. fill replaces placeholders in each run of text; its
// result is escaped here.
func renderEmailDocument(document map[string]interface{}, fill func(string) string) template.HTML {
	var body strings.Builder
	renderEmailBlocks(&body, htmltiptap.NodeList(document["content"]), fill, false)
	return template.HTML(body.String())
}

func renderEmailBlocks(body *strings.Builder, blocks []map[string]interface{}, fill func(string) string, inList bool) {
	for i, block := range blocks {
		margin := "16px"
		if inList {
			margin = "6px"
		}
		if i == len(blocks)-1 && !inList {
			margin = "0"
		}
		switch block["type"] {
		case "paragraph":
			body.WriteString(`<p dir="auto" style="margin:0 0 ` + margin + `;font-size:16px;line-height:25px;color:#18181b">`)
			content := htmltiptap.NodeList(block["content"])
			if len(content) == 0 {
				body.WriteString("&nbsp;")
			}
			for _, inline := range content {
				renderEmailInline(body, inline, fill)
			}
			body.WriteString("</p>")
		case "bulletList", "orderedList":
			tag := "ul"
			if block["type"] == "orderedList" {
				tag = "ol"
			}
			body.WriteString("<" + tag + ` dir="auto" style="margin:0 0 ` + margin + `;padding:0 24px;font-size:16px;line-height:25px;color:#18181b">`)
			for _, item := range htmltiptap.NodeList(block["content"]) {
				body.WriteString("<li>")
				renderEmailBlocks(body, htmltiptap.NodeList(item["content"]), fill, true)
				body.WriteString("</li>")
			}
			body.WriteString("</" + tag + ">")
		}
	}
}

func renderEmailInline(body *strings.Builder, node map[string]interface{}, fill func(string) string) {
	if node["type"] == "hardBreak" {
		body.WriteString("<br>")
		return
	}
	text, _ := node["text"].(string)
	open, closing := "", ""
	for _, mark := range htmltiptap.NodeList(node["marks"]) {
		switch mark["type"] {
		case "bold":
			open, closing = open+"<strong>", "</strong>"+closing
		case "italic":
			open, closing = open+"<em>", "</em>"+closing
		case "link":
			if href := emailLinkURL(mark); href != "" {
				open += `<a href="` + template.HTMLEscapeString(href) + `" style="color:#18181b;text-decoration:underline">`
				closing = "</a>" + closing
			}
		}
	}
	body.WriteString(open + template.HTMLEscapeString(fill(text)) + closing)
}
