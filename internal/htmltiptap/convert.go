// Package htmltiptap converts HTML (typically WordPress/Ghost post content)
// into TipTap/ProseMirror JSON documents compatible with the CMS editor.
package htmltiptap

import (
	stdhtml "html"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

const maxDepth = 50

// RewriteFunc maps an image src URL to its replacement (e.g. after uploading
// the file to object storage). Returning false leaves the URL untouched and
// records it as unresolved.
type RewriteFunc func(src string) (string, bool)

// ConvertWithImages parses HTML and returns a TipTap document
// ({"type":"doc",...}), rewriting image URLs through rewrite when it is
// non-nil. The second return value lists image URLs the rewrite callback
// declined to map. Malformed HTML degrades to a single paragraph of stripped
// text.
func ConvertWithImages(htmlContent string, rewrite RewriteFunc) (map[string]interface{}, []string) {
	root, err := html.Parse(strings.NewReader(htmlContent))
	if err != nil {
		return fallbackContent(htmlContent), nil
	}

	c := &converter{rewrite: rewrite}
	nodes := c.parseNodes(root, 0)
	if len(nodes) == 0 {
		nodes = []interface{}{map[string]interface{}{"type": "paragraph"}}
	}

	return map[string]interface{}{
		"type":    "doc",
		"content": nodes,
	}, c.unresolved
}

type converter struct {
	rewrite    RewriteFunc
	unresolved []string
}

func (c *converter) parseNodes(n *html.Node, depth int) []interface{} {
	var nodes []interface{}

	// Prevent stack overflow on deeply nested/malformed HTML
	if depth > maxDepth {
		return nodes
	}

	var process func(*html.Node)
	process = func(node *html.Node) {
		if node.Type == html.ElementNode {
			switch node.Data {
			case "p":
				// WordPress commonly wraps images in paragraphs
				// (<p><img/></p>). Images are block nodes in the editor schema,
				// so split the paragraph around them instead of dropping them.
				nodes = append(nodes, c.parseParagraph(node)...)

			case "h1", "h2", "h3", "h4", "h5", "h6":
				level := int(node.Data[1] - '0')
				content := parseInlineContent(node)
				if len(content) > 0 {
					nodes = append(nodes, map[string]interface{}{
						"type":    "heading",
						"attrs":   map[string]interface{}{"level": level},
						"content": content,
					})
				}

			case "ul", "ol":
				listType := "bulletList"
				if node.Data == "ol" {
					listType = "orderedList"
				}
				items := c.parseListItems(node, depth)
				if len(items) > 0 {
					nodes = append(nodes, map[string]interface{}{
						"type":    listType,
						"content": items,
					})
				}

			case "blockquote":
				content := c.parseContainer(node, depth)
				if len(content) > 0 {
					nodes = append(nodes, map[string]interface{}{
						"type":    "blockquote",
						"content": content,
					})
				}

			case "pre":
				code := getTextContent(node)
				codeBlock := map[string]interface{}{
					"type": "codeBlock",
					"content": []interface{}{
						map[string]interface{}{
							"type": "text",
							"text": code,
						},
					},
				}
				if language := codeLanguage(node); language != "" {
					codeBlock["attrs"] = map[string]interface{}{"language": language}
				}
				nodes = append(nodes, codeBlock)

			case "figure":
				if figureNode := c.parseFigure(node); figureNode != nil {
					nodes = append(nodes, figureNode)
				} else {
					// Figures also wrap tables, quotes, embeds, and nested
					// image figures (galleries); keep what they contain.
					nodes = append(nodes, c.parseContainer(node, depth)...)
				}

			case "iframe":
				// Embedded players have no editor node; keep their source as
				// a link instead of dropping the embed.
				if href, ok := sanitizeImageURL(getAttr(node, "src")); ok && strings.Contains(href, "://") {
					nodes = append(nodes, linkParagraph(href))
				}

			case "script", "style", "noscript", "template", "head", "object", "embed", "svg", "math", "form", "button", "select", "textarea":
				// Not content.

			case "img":
				if imgNode := c.parseImage(node, ""); imgNode != nil {
					nodes = append(nodes, imgNode)
				}

			case "hr":
				nodes = append(nodes, map[string]interface{}{
					"type": "horizontalRule",
				})

			case "table":
				var content []interface{}
				for child := node.FirstChild; child != nil; child = child.NextSibling {
					content = append(content, c.parseNodes(child, depth+1)...)
				}

				var rows []interface{}
				for _, child := range content {
					if childMap, ok := child.(map[string]interface{}); ok && childMap["type"] == "tableRow" {
						rows = append(rows, child)
					}
				}
				if len(rows) > 0 {
					nodes = append(nodes, map[string]interface{}{
						"type":    "table",
						"content": rows,
					})
				}

			case "thead", "tbody", "tfoot":
				for child := node.FirstChild; child != nil; child = child.NextSibling {
					process(child)
				}

			case "tr":
				var content []interface{}
				for child := node.FirstChild; child != nil; child = child.NextSibling {
					content = append(content, c.parseNodes(child, depth+1)...)
				}
				var cells []interface{}
				for _, child := range content {
					if childMap, ok := child.(map[string]interface{}); ok && (childMap["type"] == "tableHeader" || childMap["type"] == "tableCell") {
						cells = append(cells, child)
					}
				}
				if len(cells) > 0 {
					nodes = append(nodes, map[string]interface{}{
						"type":    "tableRow",
						"content": cells,
					})
				}

			case "th", "td":
				nodes = append(nodes, c.parseTableCell(node, depth))

			default:
				// div, section, body, figcaption, and any other container:
				// loose text inside it becomes paragraphs.
				nodes = append(nodes, c.parseContainer(node, depth)...)
			}
		} else if node.Type == html.DocumentNode {
			nodes = append(nodes, c.parseContainer(node, depth)...)
		}
	}

	process(n)
	return nodes
}

// inlineElements are phrasing elements: inside a block container, runs of
// them (and of text) form a paragraph.
var inlineElements = map[string]bool{
	"a": true, "abbr": true, "b": true, "bdi": true, "bdo": true, "br": true, "cite": true,
	"code": true, "data": true, "del": true, "dfn": true, "em": true, "font": true, "i": true,
	"ins": true, "kbd": true, "label": true, "mark": true, "q": true, "s": true, "samp": true,
	"small": true, "span": true, "strike": true, "strong": true, "sub": true, "sup": true,
	"time": true, "tt": true, "u": true, "var": true, "wbr": true, "img": true,
}

func isInline(node *html.Node) bool {
	switch node.Type {
	case html.TextNode:
		return true
	case html.ElementNode:
		return inlineElements[node.Data]
	}
	return false
}

// parseContainer converts the children of a block container. Block children
// convert on their own; consecutive text and inline children become a
// paragraph, as browsers render them. Without this, text written straight
// into a <div> or <body> (classic WordPress posts, figcaptions, quote
// citations) would be lost.
func (c *converter) parseContainer(container *html.Node, depth int) []interface{} {
	if depth > maxDepth {
		return nil
	}
	var nodes []interface{}
	var run []*html.Node
	flush := func() {
		nodes = append(nodes, c.inlineBlocks(run)...)
		run = nil
	}
	for child := container.FirstChild; child != nil; child = child.NextSibling {
		if isInline(child) {
			run = append(run, child)
			continue
		}
		flush()
		nodes = append(nodes, c.parseNodes(child, depth+1)...)
	}
	flush()
	return nodes
}

func linkParagraph(href string) map[string]interface{} {
	return map[string]interface{}{
		"type": "paragraph",
		"content": []interface{}{map[string]interface{}{
			"type": "text",
			"text": href,
			"marks": []map[string]interface{}{{
				"type": "link",
				"attrs": map[string]interface{}{
					"href":   href,
					"target": "_blank",
					"rel":    "noopener noreferrer nofollow",
				},
			}},
		}},
	}
}

func (c *converter) parseTableCell(node *html.Node, depth int) map[string]interface{} {
	cellAttrs := map[string]interface{}{
		"colspan":  1,
		"rowspan":  1,
		"colwidth": nil,
	}

	content := parseInlineContent(node)
	if len(content) > 0 {
		return map[string]interface{}{
			"type":  nodeTypeForCell(node.Data),
			"attrs": cellAttrs,
			"content": []interface{}{
				map[string]interface{}{
					"type":    "paragraph",
					"content": content,
				},
			},
		}
	}

	var blockContent []interface{}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		blockContent = append(blockContent, c.parseNodes(child, depth+1)...)
	}

	if len(blockContent) == 0 {
		// Empty cell - TipTap requires at least an empty paragraph
		return map[string]interface{}{
			"type":  nodeTypeForCell(node.Data),
			"attrs": cellAttrs,
			"content": []interface{}{
				map[string]interface{}{"type": "paragraph"},
			},
		}
	}

	hasBlock := false
	for _, block := range blockContent {
		if blockMap, ok := block.(map[string]interface{}); ok && blockMap["type"] == "paragraph" {
			hasBlock = true
			break
		}
	}
	if !hasBlock {
		blockContent = []interface{}{
			map[string]interface{}{
				"type":    "paragraph",
				"content": blockContent,
			},
		}
	}

	return map[string]interface{}{
		"type":    nodeTypeForCell(node.Data),
		"attrs":   cellAttrs,
		"content": blockContent,
	}
}

// parseParagraph converts a <p>. With no block-level images it yields a single
// paragraph node; when images are present (e.g. <p><img/></p>), it splits into
// image nodes interleaved with paragraphs for the surrounding inline content.
func (c *converter) parseParagraph(node *html.Node) []interface{} {
	var children []*html.Node
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		children = append(children, child)
	}
	return c.inlineBlocks(children)
}

// inlineBlocks turns a run of inline siblings into a paragraph, promoting
// images (bare, in a figure, or wrapped in a link) to image blocks between
// paragraphs of the surrounding text.
func (c *converter) inlineBlocks(children []*html.Node) []interface{} {
	if len(children) == 0 {
		return nil
	}
	if !containsBlockImageIn(children) {
		content := parseInlineNodes(children)
		if len(content) == 0 {
			return nil
		}
		return []interface{}{map[string]interface{}{
			"type":    "paragraph",
			"content": content,
		}}
	}

	var nodes []interface{}
	var inlineRun []*html.Node

	flush := func() {
		if len(inlineRun) == 0 {
			return
		}
		content := parseInlineNodes(inlineRun)
		inlineRun = nil
		if len(content) > 0 {
			nodes = append(nodes, map[string]interface{}{
				"type":    "paragraph",
				"content": content,
			})
		}
	}

	for _, child := range children {
		if img := c.blockImageNode(child); img != nil {
			flush()
			nodes = append(nodes, img)
			continue
		}
		inlineRun = append(inlineRun, child)
	}
	flush()
	return nodes
}

// containsBlockImageIn reports whether inline siblings hold an image that
// should be promoted to a block node: a direct <img>/<figure>, or an <a>
// wrapping an img.
func containsBlockImageIn(children []*html.Node) bool {
	for _, child := range children {
		if child.Type != html.ElementNode {
			continue
		}
		switch child.Data {
		case "img", "figure":
			return true
		case "a":
			for sub := child.FirstChild; sub != nil; sub = sub.NextSibling {
				if sub.Type == html.ElementNode && sub.Data == "img" {
					return true
				}
			}
		}
	}
	return false
}

// blockImageNode returns an image node when child is an <img>, a <figure>, or
// an <a> wrapping only an <img> (link dropped — TipTap images carry no link).
// It returns nil for anything else so the caller keeps it as inline content.
func (c *converter) blockImageNode(child *html.Node) map[string]interface{} {
	if child.Type != html.ElementNode {
		return nil
	}
	switch child.Data {
	case "img":
		return c.parseImage(child, "")
	case "figure":
		return c.parseFigure(child)
	case "a":
		var img *html.Node
		onlyImage := true
		for sub := child.FirstChild; sub != nil; sub = sub.NextSibling {
			switch {
			case sub.Type == html.ElementNode && sub.Data == "img":
				img = sub
			case sub.Type == html.TextNode && strings.TrimSpace(sub.Data) != "":
				onlyImage = false
			case sub.Type == html.ElementNode:
				onlyImage = false
			}
		}
		if img != nil && onlyImage {
			return c.parseImage(img, "")
		}
	}
	return nil
}

func parseInlineContent(n *html.Node) []interface{} {
	var children []*html.Node
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		children = append(children, child)
	}
	return parseInlineNodes(children)
}

func parseInlineNodes(siblings []*html.Node) []interface{} {
	var content []interface{}

	var process func(*html.Node, []map[string]interface{})
	process = func(node *html.Node, marks []map[string]interface{}) {
		if node.Type == html.TextNode {
			text := node.Data
			if strings.TrimSpace(text) == "" && text != "" {
				// Whitespace between inline elements separates words
				// ("<b>a</b> <i>b</i>"); trimInlineWhitespace drops it at
				// the edges of the block.
				text = " "
			}
			if text != "" {
				textNode := map[string]interface{}{
					"type": "text",
					"text": text,
				}
				if len(marks) > 0 {
					textNode["marks"] = marks
				}
				content = append(content, textNode)
			}
		} else if node.Type == html.ElementNode {
			newMarks := make([]map[string]interface{}, len(marks))
			copy(newMarks, marks)

			switch node.Data {
			case "strong", "b":
				newMarks = append(newMarks, map[string]interface{}{"type": "bold"})
			case "em", "i":
				newMarks = append(newMarks, map[string]interface{}{"type": "italic"})
			case "u":
				newMarks = append(newMarks, map[string]interface{}{"type": "underline"})
			case "s", "strike", "del":
				newMarks = append(newMarks, map[string]interface{}{"type": "strike"})
			case "code":
				newMarks = append(newMarks, map[string]interface{}{"type": "code"})
			case "a":
				if href, ok := sanitizeLinkURL(getAttr(node, "href")); ok {
					newMarks = append(newMarks, map[string]interface{}{
						"type": "link",
						"attrs": map[string]interface{}{
							"href":   href,
							"target": sanitizeTarget(getAttr(node, "target")),
							"rel":    "noopener noreferrer nofollow",
						},
					})
				}
			case "br":
				content = append(content, map[string]interface{}{"type": "hardBreak"})
				return
			}

			for child := node.FirstChild; child != nil; child = child.NextSibling {
				process(child, newMarks)
			}
		}
	}

	for _, child := range siblings {
		process(child, nil)
	}

	return trimInlineWhitespace(content)
}

// trimInlineWhitespace drops whitespace-only text at the start and end of a
// block's inline content, and at the start of each line after a hard break
// (the newline that follows <br> in source HTML), where it carries no
// meaning.
func trimInlineWhitespace(content []interface{}) []interface{} {
	blank := func(node interface{}) bool {
		textNode, ok := node.(map[string]interface{})
		if !ok || textNode["type"] != "text" {
			return false
		}
		text, _ := textNode["text"].(string)
		return strings.TrimSpace(text) == ""
	}
	trimmed := content[:0:0]
	for i, node := range content {
		if i > 0 {
			if previous, ok := trimmed[len(trimmed)-1].(map[string]interface{}); ok && previous["type"] == "hardBreak" {
				if blank(node) {
					continue
				}
				trimText(node, strings.TrimLeftFunc)
			}
		}
		trimmed = append(trimmed, node)
	}
	content = trimmed
	for len(content) > 0 && blank(content[0]) {
		content = content[1:]
	}
	for len(content) > 0 && blank(content[len(content)-1]) {
		content = content[:len(content)-1]
	}
	if len(content) == 0 {
		return nil
	}
	trimText(content[0], strings.TrimLeftFunc)
	trimText(content[len(content)-1], strings.TrimRightFunc)
	return content
}

func trimText(node interface{}, trim func(string, func(rune) bool) string) {
	if textNode, ok := node.(map[string]interface{}); ok && textNode["type"] == "text" {
		if text, ok := textNode["text"].(string); ok {
			textNode["text"] = trim(text, unicode.IsSpace)
		}
	}
}

// listItemBlocks are the elements that start a new block inside <li>, such
// as a nested list; any other content is inline text of a paragraph.
var listItemBlocks = map[string]bool{
	"p": true, "ul": true, "ol": true, "blockquote": true, "pre": true, "table": true, "hr": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "figure": true, "div": true,
}

func (c *converter) parseListItems(n *html.Node, depth int) []interface{} {
	var items []interface{}

	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode && child.Data == "li" {
			if content := c.parseListItemContent(child, depth); len(content) > 0 {
				items = append(items, map[string]interface{}{
					"type":    "listItem",
					"content": content,
				})
			}
		}
	}

	return items
}

// parseListItemContent keeps nested lists and paragraphs inside a list item
// as blocks. The editor requires a list item to start with a paragraph.
func (c *converter) parseListItemContent(item *html.Node, depth int) []interface{} {
	var blocks []interface{}
	var inlineRun []*html.Node
	flush := func() {
		if content := parseInlineNodes(inlineRun); len(content) > 0 {
			blocks = append(blocks, map[string]interface{}{
				"type":    "paragraph",
				"content": content,
			})
		}
		inlineRun = nil
	}
	for child := item.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode && listItemBlocks[child.Data] {
			flush()
			blocks = append(blocks, c.parseNodes(child, depth+1)...)
			continue
		}
		inlineRun = append(inlineRun, child)
	}
	flush()
	if len(blocks) == 0 {
		return nil
	}
	if first, ok := blocks[0].(map[string]interface{}); !ok || first["type"] != "paragraph" {
		blocks = append([]interface{}{map[string]interface{}{"type": "paragraph"}}, blocks...)
	}
	return blocks
}

var codeLanguagePattern = regexp.MustCompile(`^[A-Za-z0-9_+#.-]{1,40}$`)

// codeLanguage reads the language from <pre><code class="language-go">, the
// form Markdown renderers and most highlighters use.
func codeLanguage(pre *html.Node) string {
	for child := pre.FirstChild; child != nil; child = child.NextSibling {
		if child.Type != html.ElementNode || child.Data != "code" {
			continue
		}
		for _, class := range strings.Fields(getAttr(child, "class")) {
			if language, ok := strings.CutPrefix(class, "language-"); ok && codeLanguagePattern.MatchString(language) {
				return language
			}
		}
	}
	return ""
}

func (c *converter) parseFigure(n *html.Node) map[string]interface{} {
	var imgSrc, imgAlt, caption string

	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode {
			switch child.Data {
			case "img":
				imgSrc = getAttr(child, "src")
				imgAlt = getAttr(child, "alt")
			case "figcaption":
				caption = getTextContent(child)
			case "a":
				for linked := child.FirstChild; linked != nil; linked = linked.NextSibling {
					if linked.Type == html.ElementNode && linked.Data == "img" {
						imgSrc = getAttr(linked, "src")
						imgAlt = getAttr(linked, "alt")
					}
				}
			}
		}
	}

	if imgSrc == "" {
		return nil
	}

	return c.parseImage(&html.Node{
		Type: html.ElementNode,
		Data: "img",
		Attr: []html.Attribute{
			{Key: "src", Val: imgSrc},
			{Key: "alt", Val: imgAlt},
		},
	}, caption)
}

func (c *converter) parseImage(n *html.Node, caption string) map[string]interface{} {
	src := getAttr(n, "src")
	alt := getAttr(n, "alt")
	if caption == "" {
		caption = getAttr(n, "title")
	}

	if src == "" {
		return nil
	}

	if c.rewrite != nil {
		if newURL, ok := c.rewrite(src); ok {
			src = newURL
		} else {
			safeSrc, ok := sanitizeImageURL(src)
			if !ok {
				return nil
			}
			c.unresolved = append(c.unresolved, safeSrc)
			src = safeSrc
		}
	}
	var ok bool
	src, ok = sanitizeImageURL(src)
	if !ok {
		return nil
	}

	return map[string]interface{}{
		"type": "image",
		"attrs": map[string]interface{}{
			"src":   src,
			"alt":   alt,
			"title": caption,
		},
	}
}

func sanitizeLinkURL(raw string) (string, bool) {
	return sanitizeURL(raw, map[string]struct{}{
		"http":   {},
		"https":  {},
		"mailto": {},
		"tel":    {},
	}, true)
}

func sanitizeImageURL(raw string) (string, bool) {
	return sanitizeURL(raw, map[string]struct{}{
		"http":  {},
		"https": {},
	}, true)
}

func sanitizeURL(raw string, allowedSchemes map[string]struct{}, allowRelative bool) (string, bool) {
	value := strings.TrimSpace(raw)
	if value == "" || strings.ContainsAny(value, " \t\r\n\\") || strings.ContainsFunc(value, unicode.IsControl) {
		return "", false
	}
	if strings.HasPrefix(value, "//") {
		return "", false
	}

	if allowRelative && (strings.HasPrefix(value, "/") || strings.HasPrefix(value, ".") || strings.HasPrefix(value, "#") || strings.HasPrefix(value, "?")) {
		return value, true
	}

	parsed, err := url.Parse(value)
	if err != nil {
		return "", false
	}
	if parsed.Scheme != "" {
		_, ok := allowedSchemes[strings.ToLower(parsed.Scheme)]
		return value, ok
	}
	if allowRelative {
		return value, true
	}
	return "", false
}

func sanitizeTarget(raw string) string {
	switch strings.TrimSpace(raw) {
	case "_self", "_parent", "_top":
		return strings.TrimSpace(raw)
	default:
		return "_blank"
	}
}

func getAttr(n *html.Node, key string) string {
	for _, attr := range n.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func getTextContent(n *html.Node) string {
	var text strings.Builder
	var extract func(*html.Node)
	extract = func(node *html.Node) {
		if node.Type == html.TextNode {
			text.WriteString(node.Data)
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			extract(child)
		}
	}
	extract(n)
	return strings.TrimSpace(text.String())
}

func fallbackContent(htmlContent string) map[string]interface{} {
	return map[string]interface{}{
		"type": "doc",
		"content": []interface{}{
			map[string]interface{}{
				"type": "paragraph",
				"content": []interface{}{
					map[string]interface{}{
						"type": "text",
						"text": StripHTML(htmlContent),
					},
				},
			},
		},
	}
}

func nodeTypeForCell(tagName string) string {
	if tagName == "th" {
		return "tableHeader"
	}
	return "tableCell"
}

var tagPattern = regexp.MustCompile(`<[^>]*>`)

func StripHTML(htmlStr string) string {
	text := tagPattern.ReplaceAllString(htmlStr, "")
	return stdhtml.UnescapeString(strings.TrimSpace(text))
}
