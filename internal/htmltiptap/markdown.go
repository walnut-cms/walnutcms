package htmltiptap

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
)

// Markdown support exists for the MCP server: language models read and write
// Markdown well and TipTap JSON poorly, so agents exchange rich text as
// Markdown and the CMS stores the editor's document format.

// The GFM extensions minus Linkify: a bare URL in text stays text, so text
// read from the editor comes back exactly as it was.
var markdownParser = goldmark.New(
	goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.TaskList),
	goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(underlineTagRenderer{}, 100))),
)

// underlineTagRenderer lets through the one piece of inline HTML the
// Markdown form uses: <u> and </u> around underlined text, which Markdown
// has no syntax for. All other raw HTML is still dropped.
type underlineTagRenderer struct{}

func (underlineTagRenderer) RegisterFuncs(registerer renderer.NodeRendererFuncRegisterer) {
	registerer.Register(ast.KindRawHTML, renderUnderlineTag)
}

func renderUnderlineTag(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkSkipChildren, nil
	}
	raw := node.(*ast.RawHTML)
	var tag strings.Builder
	for i := 0; i < raw.Segments.Len(); i++ {
		segment := raw.Segments.At(i)
		tag.Write(segment.Value(source))
	}
	switch value := strings.ToLower(tag.String()); value {
	case "<u>", "</u>":
		_, _ = w.WriteString(value)
	}
	return ast.WalkSkipChildren, nil
}

// FromMarkdown converts Markdown to a TipTap document. Raw HTML inside the
// Markdown is dropped by the parser, except <u> for underline; links pass
// through the same URL sanitizing as imported HTML.
func FromMarkdown(markdown string) (map[string]interface{}, error) {
	var html bytes.Buffer
	if err := markdownParser.Convert([]byte(markdown), &html); err != nil {
		return nil, err
	}
	document, _ := ConvertWithImages(html.String(), nil)
	return document, nil
}

func FromHTML(htmlContent string) map[string]interface{} {
	document, _ := ConvertWithImages(htmlContent, nil)
	return document
}

// ToMarkdown renders a TipTap document as Markdown. Unknown nodes keep their
// text so nothing an agent reads is silently lost.
func ToMarkdown(document interface{}) string {
	root, ok := asNode(document)
	if !ok {
		if text, isString := document.(string); isString {
			return text
		}
		return ""
	}
	var builder strings.Builder
	renderBlocks(&builder, children(root), "")
	return strings.TrimSpace(builder.String())
}

// KeepUnchangedBlocks returns updated with each top-level block that renders
// to the same Markdown as a block of previous replaced by that stored block.
// Markdown cannot carry everything the editor stores, such as table column
// widths, so an agent that edits one paragraph must not strip those from
// the blocks it left as it read them. previous may be any stored value; when
// it is not a document, updated is returned unchanged.
func KeepUnchangedBlocks(previous interface{}, updated map[string]interface{}) map[string]interface{} {
	stored, ok := asNode(previous)
	if !ok || updated == nil {
		return updated
	}
	available := map[string][]map[string]interface{}{}
	for _, block := range children(stored) {
		key := blockMarkdown(block)
		available[key] = append(available[key], block)
	}
	blocks := children(updated)
	content := make([]interface{}, 0, len(blocks))
	for _, block := range blocks {
		key := blockMarkdown(block)
		if matches := available[key]; len(matches) > 0 {
			content = append(content, matches[0])
			available[key] = matches[1:]
			continue
		}
		content = append(content, block)
	}
	result := make(map[string]interface{}, len(updated))
	for key, value := range updated {
		result[key] = value
	}
	result["content"] = content
	return result
}

func blockMarkdown(block map[string]interface{}) string {
	var builder strings.Builder
	renderBlock(&builder, block, "")
	return builder.String()
}

func asNode(value interface{}) (map[string]interface{}, bool) {
	switch node := value.(type) {
	case map[string]interface{}:
		return node, true
	default:
		return nil, false
	}
}

func children(node map[string]interface{}) []map[string]interface{} {
	return NodeList(node["content"])
}

// NodeList reads a list of nodes or marks. Stored documents decode as
// []interface{}; documents built by the converter use typed slices.
func NodeList(value interface{}) []map[string]interface{} {
	switch list := value.(type) {
	case []map[string]interface{}:
		return list
	case []interface{}:
		result := make([]map[string]interface{}, 0, len(list))
		for _, item := range list {
			if child, ok := asNode(item); ok {
				result = append(result, child)
			}
		}
		return result
	default:
		return nil
	}
}

func tiptapType(node map[string]interface{}) string {
	value, _ := node["type"].(string)
	return value
}

func attr(node map[string]interface{}, key string) interface{} {
	attrs, _ := node["attrs"].(map[string]interface{})
	if attrs == nil {
		return nil
	}
	return attrs[key]
}

func attrString(node map[string]interface{}, key string) string {
	value, _ := attr(node, key).(string)
	return value
}

// attrInt reads a numeric attribute, which is float64 after JSON decoding
// and int when built in Go.
func attrInt(node map[string]interface{}, key string) (int, bool) {
	switch value := attr(node, key).(type) {
	case float64:
		return int(value), true
	case int:
		return value, true
	default:
		return 0, false
	}
}

func renderBlocks(builder *strings.Builder, nodes []map[string]interface{}, indent string) {
	for index, node := range nodes {
		if index > 0 {
			builder.WriteString("\n")
			if indent == "" {
				builder.WriteString("\n")
			}
		}
		renderBlock(builder, node, indent)
	}
}

func renderBlock(builder *strings.Builder, node map[string]interface{}, indent string) {
	switch tiptapType(node) {
	case "paragraph":
		builder.WriteString(indent + escapeLineStarts(renderInline(children(node))))
	case "heading":
		level, _ := attrInt(node, "level")
		if level < 1 || level > 6 {
			level = 1
		}
		builder.WriteString(indent + strings.Repeat("#", level) + " " + renderInline(children(node)))
	case "blockquote":
		var inner strings.Builder
		renderBlocks(&inner, children(node), "")
		for i, line := range strings.Split(inner.String(), "\n") {
			if i > 0 {
				builder.WriteString("\n")
			}
			builder.WriteString(indent + "> " + line)
		}
	case "bulletList", "orderedList":
		ordered := tiptapType(node) == "orderedList"
		start := 1
		if value, ok := attrInt(node, "start"); ok && value > 0 {
			start = value
		}
		for i, item := range children(node) {
			if i > 0 {
				builder.WriteString("\n")
			}
			marker := "- "
			if ordered {
				marker = fmt.Sprintf("%d. ", start+i)
			}
			renderListItem(builder, item, indent, marker)
		}
	case "codeBlock":
		code := plainText(node)
		fence := "```"
		for strings.Contains(code, fence) {
			fence += "`"
		}
		language := attrString(node, "language")
		if strings.ContainsAny(language, "` \n") {
			language = ""
		}
		builder.WriteString(indent + fence + language + "\n")
		for _, line := range strings.Split(code, "\n") {
			builder.WriteString(indent + line + "\n")
		}
		builder.WriteString(indent + fence)
	case "horizontalRule":
		builder.WriteString(indent + "---")
	case "image":
		builder.WriteString(indent + markdownImage(node))
	case "table":
		renderTable(builder, node, indent)
	default:
		if inner := children(node); len(inner) > 0 {
			renderBlocks(builder, inner, indent)
			return
		}
		builder.WriteString(indent + plainText(node))
	}
}

func renderListItem(builder *strings.Builder, item map[string]interface{}, indent, marker string) {
	blocks := children(item)
	continuation := indent + strings.Repeat(" ", len(marker))
	for i, block := range blocks {
		if i == 0 && tiptapType(block) == "paragraph" {
			builder.WriteString(indent + marker + escapeLineStarts(renderInline(children(block))))
			continue
		}
		switch {
		case i == 0:
			builder.WriteString(indent + marker + "\n")
		case tiptapType(block) == "bulletList" || tiptapType(block) == "orderedList":
			builder.WriteString("\n")
		default:
			// A blank line keeps a second paragraph from joining the first.
			builder.WriteString("\n\n")
		}
		renderBlock(builder, block, continuation)
	}
	if len(blocks) == 0 {
		builder.WriteString(indent + strings.TrimRight(marker, " "))
	}
}

func renderTable(builder *strings.Builder, node map[string]interface{}, indent string) {
	rows := children(node)
	for rowIndex, row := range rows {
		cells := children(row)
		parts := make([]string, 0, len(cells))
		for _, cell := range cells {
			var inner strings.Builder
			renderBlocks(&inner, children(cell), "")
			parts = append(parts, strings.ReplaceAll(strings.ReplaceAll(inner.String(), "\n", " "), "|", "\\|"))
		}
		if rowIndex > 0 {
			builder.WriteString("\n")
		}
		builder.WriteString(indent + "| " + strings.Join(parts, " | ") + " |")
		if rowIndex == 0 {
			separators := make([]string, len(cells))
			for i := range separators {
				separators[i] = "---"
			}
			builder.WriteString("\n" + indent + "| " + strings.Join(separators, " | ") + " |")
		}
	}
}

func renderInline(nodes []map[string]interface{}) string {
	var builder strings.Builder
	for _, node := range nodes {
		switch tiptapType(node) {
		case "text":
			text, _ := node["text"].(string)
			builder.WriteString(applyMarks(text, node))
		case "hardBreak":
			builder.WriteString("  \n")
		case "image":
			builder.WriteString(markdownImage(node))
		default:
			builder.WriteString(plainText(node))
		}
	}
	return builder.String()
}

// applyMarks renders a text node with its marks. Emphasis markers must touch
// the text, so surrounding spaces stay outside them.
func applyMarks(raw string, node map[string]interface{}) string {
	marks := NodeList(node["marks"])
	if len(marks) == 0 || strings.TrimSpace(raw) == "" {
		return escapeMarkdownText(raw)
	}
	core := strings.TrimSpace(raw)
	start := strings.Index(raw, core)
	leading, trailing := raw[:start], raw[start+len(core):]

	has := map[string]bool{}
	link := ""
	for _, mark := range marks {
		has[tiptapType(mark)] = true
		if tiptapType(mark) == "link" {
			link = attrString(mark, "href")
		}
	}
	text := escapeMarkdownText(core)
	if has["code"] {
		text = codeSpan(core)
	}
	if has["italic"] {
		text = "*" + text + "*"
	}
	if has["bold"] {
		text = "**" + text + "**"
	}
	if has["strike"] {
		text = "~~" + text + "~~"
	}
	if has["underline"] {
		text = "<u>" + text + "</u>"
	}
	if link != "" {
		text = "[" + text + "](" + markdownURL(link) + ")"
	}
	return escapeMarkdownText(leading) + text + escapeMarkdownText(trailing)
}

// codeSpan wraps text in enough backticks that backticks inside it survive.
func codeSpan(text string) string {
	fence := "`"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		return fence + " " + text + " " + fence
	}
	return fence + text + fence
}

// markdownImage renders an image with its alt text and, when it has one, its
// title.
func markdownImage(node map[string]interface{}) string {
	destination := markdownURL(attrString(node, "src"))
	if title := attrString(node, "title"); title != "" {
		destination += ` "` + imageTitleEscaper.Replace(title) + `"`
	}
	return fmt.Sprintf("![%s](%s)", escapeMarkdownText(attrString(node, "alt")), destination)
}

// imageTitleEscaper keeps a title literal inside its double quotes. A blank
// line would end the title, so line breaks become spaces.
var imageTitleEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "&", `\&`, "\r\n", " ", "\n", " ", "\r", " ")

// markdownURL keeps link destinations with spaces or parentheses intact.
func markdownURL(href string) string {
	if strings.ContainsAny(href, " ()<>") {
		return "<" + strings.NewReplacer("<", "%3C", ">", "%3E").Replace(href) + ">"
	}
	return href
}

var markdownEscaper = strings.NewReplacer(
	`\`, `\\`, "*", `\*`, "_", `\_`, "`", "\\`", "[", `\[`, "]", `\]`, "~", `\~`,
)

var (
	// A "<" that could open an HTML tag, comment, or autolink. A "<" before
	// a space or digit is never markup and stays readable.
	markupOpen = regexp.MustCompile(`<([A-Za-z/!?])`)
	// An "&" that would be read as a character reference.
	entityStart = regexp.MustCompile(`&(#?[A-Za-z0-9]+;)`)
	// Text at the start of a line that would begin a block: a heading,
	// quote, list item, thematic break, or setext underline.
	blockMarker   = regexp.MustCompile(`(?m)^( {0,3})([#>+=-])`)
	orderedMarker = regexp.MustCompile(`(?m)^( {0,3}\d{1,9})([.)])`)
)

// escapeMarkdownText escapes text so the parser reads it back literally.
func escapeMarkdownText(text string) string {
	text = markdownEscaper.Replace(text)
	text = markupOpen.ReplaceAllString(text, `\<$1`)
	return entityStart.ReplaceAllString(text, `\&$1`)
}

// escapeLineStarts escapes text at the start of each line of a paragraph
// that the parser would otherwise read as the start of another block.
func escapeLineStarts(text string) string {
	text = blockMarker.ReplaceAllString(text, `$1\$2`)
	return orderedMarker.ReplaceAllString(text, `$1\$2`)
}

func plainText(node map[string]interface{}) string {
	if text, ok := node["text"].(string); ok {
		return text
	}
	var builder strings.Builder
	for i, child := range children(node) {
		if i > 0 && tiptapType(child) != "text" && tiptapType(child) != "hardBreak" {
			builder.WriteString("\n")
		}
		if tiptapType(child) == "hardBreak" {
			builder.WriteString("\n")
			continue
		}
		builder.WriteString(plainText(child))
	}
	return builder.String()
}
