package wxr

import (
	"fmt"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// WordPress stores post_content before its display filters run. The theme
// applies them on every page view: oEmbed turns a URL on its own line into an
// embed, shortcodes expand, and wpautop turns blank-line separated text of
// classic-editor posts into paragraphs. renderContent applies the parts of that
// pipeline the CMS can represent, so imported posts keep their text.

// attachment is the part of a media library item posts refer to.
type attachment struct {
	id        string
	url       string
	alt       string
	caption   string
	parent    string
	menuOrder int
}

// mediaIndex resolves attachment ids used by [gallery] shortcodes.
type mediaIndex struct {
	byID     map[string]attachment
	byParent map[string][]string
}

func newMediaIndex() *mediaIndex {
	return &mediaIndex{byID: map[string]attachment{}, byParent: map[string][]string{}}
}

func (m *mediaIndex) add(item attachment) {
	if item.id == "" || item.url == "" {
		return
	}
	if _, exists := m.byID[item.id]; !exists && item.parent != "" && item.parent != "0" {
		m.byParent[item.parent] = append(m.byParent[item.parent], item.id)
	}
	m.byID[item.id] = item
}

// children returns a post's attached media in WordPress gallery order.
func (m *mediaIndex) children(parent string) []string {
	ids := append([]string(nil), m.byParent[parent]...)
	sort.SliceStable(ids, func(i, j int) bool {
		left, right := m.byID[ids[i]], m.byID[ids[j]]
		if left.menuOrder != right.menuOrder {
			return left.menuOrder < right.menuOrder
		}
		return numericLess(left.id, right.id)
	})
	return ids
}

func numericLess(left, right string) bool {
	leftNumber, leftErr := strconv.Atoi(left)
	rightNumber, rightErr := strconv.Atoi(right)
	if leftErr == nil && rightErr == nil {
		return leftNumber < rightNumber
	}
	return left < right
}

// renderContent converts raw post_content into the HTML WordPress would show.
func renderContent(raw, postID string, media *mediaIndex) (string, []string) {
	if strings.TrimSpace(raw) == "" {
		return raw, nil
	}
	var warnings []string
	content := strings.ReplaceAll(raw, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")
	// WordPress's order: oEmbed, then wpautop, then shortcodes, so shortcode
	// output is never re-paragraphed.
	content = autoEmbed(content, &warnings)
	if !strings.Contains(content, "<!-- wp:") {
		// Block editor content is already structured; wpautop only ever
		// applies to classic-editor posts.
		content = shortcodeUnautop(wpautop(content))
	}
	content = expandShortcodes(content, postID, media, &warnings)
	return content, warnings
}

// standaloneShortcode matches a paragraph wpautop wrapped around nothing but
// a shortcode.
var standaloneShortcode = regexp.MustCompile(`(?s)<p>\s*(\[[A-Za-z0-9_-]+[^\]]*\](?:.*?\[/[A-Za-z0-9_-]+\])?)\s*</p>`)

// shortcodeUnautop ports shortcode_unautop(): a shortcode alone in its
// paragraph renders blocks (figures, galleries) that must not sit in a <p>.
func shortcodeUnautop(content string) string {
	return standaloneShortcode.ReplaceAllStringFunc(content, func(match string) string {
		inner := standaloneShortcode.FindStringSubmatch(match)[1]
		if strings.Contains(inner, "<p>") || strings.Contains(inner, "</p>") {
			return match
		}
		return inner
	})
}

// standaloneURL matches a URL alone on its line, the form WordPress turns
// into an oEmbed.
var standaloneURL = regexp.MustCompile(`(?m)^([ \t]*)(https?://[^\s<>"]+)([ \t]*)$`)

// autoEmbed keeps oEmbed URLs as links: the CMS has no embed node, and a
// link keeps the reference visible and editable.
func autoEmbed(content string, warnings *[]string) string {
	return standaloneURL.ReplaceAllStringFunc(content, func(match string) string {
		parts := standaloneURL.FindStringSubmatch(match)
		*warnings = append(*warnings, "embed "+html.UnescapeString(parts[2])+" imported as a link")
		return parts[1] + embedLink(parts[2]) + parts[3]
	})
}

func embedLink(rawURL string) string {
	decoded := html.UnescapeString(rawURL)
	escaped := html.EscapeString(decoded)
	return `<p><a href="` + escaped + `">` + escaped + `</a></p>`
}

// enclosingShortcodes wrap content up to a [/name] closing tag.
var enclosingShortcodes = map[string]bool{"caption": true, "wp_caption": true, "embed": true, "audio": true, "video": true}

var knownShortcodes = map[string]bool{
	"caption": true, "wp_caption": true, "gallery": true, "embed": true,
	"audio": true, "video": true, "playlist": true,
}

var shortcodeName = regexp.MustCompile(`^[A-Za-z0-9_-]+`)

type shortcode struct {
	name      string
	attrs     map[string]string
	positions []string
	content   string
	enclosed  bool
}

// expandShortcodes replaces core shortcodes with HTML. Unknown shortcodes
// stay as text: they came from plugins whose output cannot be rebuilt.
func expandShortcodes(content, postID string, media *mediaIndex, warnings *[]string) string {
	var out strings.Builder
	unknown := map[string]bool{}
	for index := 0; index < len(content); {
		open := strings.IndexByte(content[index:], '[')
		if open < 0 {
			out.WriteString(content[index:])
			break
		}
		open += index
		out.WriteString(content[index:open])
		// [[name]] is WordPress's escape for a literal [name].
		if open+1 < len(content) && content[open+1] == '[' {
			if _, end, ok := parseShortcode(content, open+1); ok && end < len(content) && content[end] == ']' {
				out.WriteString(content[open+1 : end])
				index = end + 1
				continue
			}
		}
		code, end, ok := parseShortcode(content, open)
		if !ok {
			out.WriteByte('[')
			index = open + 1
			continue
		}
		if !knownShortcodes[code.name] {
			if code.enclosed || len(code.attrs) > 0 {
				unknown[code.name] = true
			}
			out.WriteString(content[open:end])
			index = end
			continue
		}
		out.WriteString(renderShortcode(code, postID, media, warnings))
		index = end
	}
	names := make([]string, 0, len(unknown))
	for name := range unknown {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		*warnings = append(*warnings, fmt.Sprintf("unsupported shortcode [%s] kept as text", name))
	}
	return out.String()
}

// parseShortcode reads the shortcode that starts at content[open] == '['.
// end is the index just past it (past [/name] for enclosing shortcodes).
func parseShortcode(content string, open int) (shortcode, int, bool) {
	rest := content[open+1:]
	name := shortcodeName.FindString(rest)
	if name == "" || strings.HasPrefix(rest, "/") {
		return shortcode{}, 0, false
	}
	position := open + 1 + len(name)
	closing := -1
	quote := byte(0)
	for cursor := position; cursor < len(content); cursor++ {
		char := content[cursor]
		switch {
		case quote != 0:
			if char == quote {
				quote = 0
			}
		case char == '"' || char == '\'':
			quote = char
		case char == '[' || char == '\n' && cursor-position > 4096:
			return shortcode{}, 0, false
		case char == ']':
			closing = cursor
		}
		if closing >= 0 {
			break
		}
	}
	if closing < 0 {
		return shortcode{}, 0, false
	}
	// The name must end at whitespace, '/', or ']' ("[gallery-x" is a
	// different shortcode than "[gallery").
	if position < closing {
		if next := content[position]; next != ' ' && next != '\t' && next != '\n' && next != '/' {
			return shortcode{}, 0, false
		}
	}
	rawAttrs := strings.TrimSpace(content[position:closing])
	selfClosing := strings.HasSuffix(rawAttrs, "/")
	rawAttrs = strings.TrimSuffix(rawAttrs, "/")
	code := shortcode{name: strings.ToLower(name)}
	code.attrs, code.positions = parseShortcodeAttrs(rawAttrs)
	end := closing + 1
	if !selfClosing && enclosingShortcodes[code.name] {
		closeTag := "[/" + name + "]"
		if closeAt := strings.Index(content[end:], closeTag); closeAt >= 0 {
			code.content = content[end : end+closeAt]
			code.enclosed = true
			end += closeAt + len(closeTag)
		}
	} else if !selfClosing {
		if closeAt := strings.Index(content[end:], "[/"+name+"]"); closeAt >= 0 {
			// An unknown enclosing shortcode: report it, keep its text.
			code.enclosed = true
		}
	}
	return code, end, true
}

var shortcodeAttr = regexp.MustCompile(`([\w-]+)\s*=\s*"([^"]*)"|([\w-]+)\s*=\s*'([^']*)'|([\w-]+)\s*=\s*([^\s'"]+)|"([^"]*)"|'([^']*)'|(\S+)`)

func parseShortcodeAttrs(raw string) (map[string]string, []string) {
	attrs := map[string]string{}
	var positions []string
	for _, match := range shortcodeAttr.FindAllStringSubmatch(raw, -1) {
		switch {
		case match[1] != "":
			attrs[strings.ToLower(match[1])] = html.UnescapeString(match[2])
		case match[3] != "":
			attrs[strings.ToLower(match[3])] = html.UnescapeString(match[4])
		case match[5] != "":
			attrs[strings.ToLower(match[5])] = html.UnescapeString(match[6])
		case match[7] != "":
			positions = append(positions, html.UnescapeString(match[7]))
		case match[8] != "":
			positions = append(positions, html.UnescapeString(match[8]))
		case match[9] != "":
			positions = append(positions, html.UnescapeString(match[9]))
		}
	}
	return attrs, positions
}

func renderShortcode(code shortcode, postID string, media *mediaIndex, warnings *[]string) string {
	switch code.name {
	case "caption", "wp_caption":
		return renderCaption(code)
	case "gallery":
		return renderGallery(code, postID, media, warnings)
	case "embed":
		link := strings.TrimSpace(code.content)
		if link == "" {
			link = code.attrs["src"]
		}
		if !isHTTPURL(link) {
			*warnings = append(*warnings, "empty [embed] shortcode was removed")
			return ""
		}
		*warnings = append(*warnings, "embed "+link+" imported as a link")
		return embedLink(link)
	case "audio", "video":
		link := mediaShortcodeURL(code)
		if link == "" {
			*warnings = append(*warnings, fmt.Sprintf("[%s] shortcode without a source was removed", code.name))
			return ""
		}
		*warnings = append(*warnings, fmt.Sprintf("%s %s imported as a link", code.name, link))
		return embedLink(link)
	case "playlist":
		*warnings = append(*warnings, "[playlist] shortcode was removed; the CMS has no playlist block")
		return ""
	}
	return ""
}

// renderCaption turns [caption]<img>text[/caption] into a figure. The
// caption comes from the caption attribute or from text after the image.
func renderCaption(code shortcode) string {
	inner := strings.TrimSpace(code.content)
	caption := code.attrs["caption"]
	if caption == "" {
		if split := strings.LastIndex(inner, ">"); split >= 0 && split < len(inner)-1 {
			caption = strings.TrimSpace(inner[split+1:])
			inner = strings.TrimSpace(inner[:split+1])
		}
	}
	if caption == "" {
		return "<figure>" + inner + "</figure>"
	}
	return "<figure>" + inner + "<figcaption>" + caption + "</figcaption></figure>"
}

func renderGallery(code shortcode, postID string, media *mediaIndex, warnings *[]string) string {
	var ids []string
	switch {
	case code.attrs["ids"] != "":
		ids = splitIDs(code.attrs["ids"])
	case code.attrs["include"] != "":
		ids = splitIDs(code.attrs["include"])
	default:
		parent := postID
		if code.attrs["id"] != "" {
			parent = code.attrs["id"]
		}
		ids = media.children(parent)
	}
	excluded := map[string]bool{}
	for _, id := range splitIDs(code.attrs["exclude"]) {
		excluded[id] = true
	}
	var out strings.Builder
	missing := 0
	for _, id := range ids {
		if excluded[id] {
			continue
		}
		item, ok := media.byID[id]
		if !ok {
			missing++
			continue
		}
		out.WriteString(`<figure><img src="` + html.EscapeString(item.url) + `" alt="` + html.EscapeString(item.alt) + `">`)
		if item.caption != "" {
			out.WriteString("<figcaption>" + html.EscapeString(item.caption) + "</figcaption>")
		}
		out.WriteString("</figure>")
	}
	if missing > 0 {
		*warnings = append(*warnings, fmt.Sprintf("gallery skipped %d image(s) missing from the export", missing))
	}
	if out.Len() == 0 {
		*warnings = append(*warnings, "[gallery] shortcode had no images in the export and was removed")
		return ""
	}
	return out.String()
}

func splitIDs(raw string) []string {
	var ids []string
	for _, part := range strings.Split(raw, ",") {
		if id := strings.TrimSpace(part); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func mediaShortcodeURL(code shortcode) string {
	for _, key := range []string{"src", "mp3", "m4a", "ogg", "wav", "wma", "mp4", "m4v", "webm", "ogv", "wmv", "flv"} {
		if isHTTPURL(code.attrs[key]) {
			return code.attrs[key]
		}
	}
	for _, value := range code.positions {
		if isHTTPURL(value) {
			return value
		}
	}
	if link := strings.TrimSpace(code.content); isHTTPURL(link) {
		return link
	}
	return ""
}

func isHTTPURL(value string) bool {
	value = strings.TrimSpace(value)
	return strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://")
}

const autopBlocks = `(?:table|thead|tfoot|caption|col|colgroup|tbody|tr|td|th|div|dl|dd|dt|ul|ol|li|pre|form|map|area|blockquote|address|style|p|h[1-6]|hr|fieldset|legend|section|article|aside|hgroup|header|footer|nav|figure|figcaption|details|menu|summary)`

var (
	autopPre             = regexp.MustCompile(`(?s)<pre[\s>].*?</pre>`)
	autopDoubleBr        = regexp.MustCompile(`<br\s*/?>\s*<br\s*/?>`)
	autopBlockOpen       = regexp.MustCompile(`(<` + autopBlocks + `[\s/>])`)
	autopBlockClose      = regexp.MustCompile(`(</` + autopBlocks + `>)`)
	autopHr              = regexp.MustCompile(`(<hr\s*?/?>)`)
	autopTag             = regexp.MustCompile(`<[^>]*>`)
	autopManyBreaks      = regexp.MustCompile(`\n\n+`)
	autopSplit           = regexp.MustCompile(`\n\s*\n`)
	autopEmptyP          = regexp.MustCompile(`<p>\s*</p>`)
	autopUnclosed        = regexp.MustCompile(`<p>([^<]+)</(div|address|form)>`)
	autopWrappedBlock    = regexp.MustCompile(`<p>\s*(</?` + autopBlocks + `[^>]*>)\s*</p>`)
	autopWrappedLi       = regexp.MustCompile(`<p>(<li.+?)</p>`)
	autopQuoteOpen       = regexp.MustCompile(`(?i)<p><blockquote([^>]*)>`)
	autopPBeforeBlock    = regexp.MustCompile(`<p>\s*(</?` + autopBlocks + `[^>]*>)`)
	autopPAfterBlock     = regexp.MustCompile(`(</?` + autopBlocks + `[^>]*>)\s*</p>`)
	autopPreserve        = regexp.MustCompile(`(?s)<(script|style|svg|math)[\s>].*?</(?:script|style|svg|math)>`)
	autopNewline         = regexp.MustCompile(`(<br />)?[ \t]*\n`)
	autopBrAfterBlock    = regexp.MustCompile(`(</?` + autopBlocks + `[^>]*>)\s*<br />`)
	autopBrBeforeBlock   = regexp.MustCompile(`<br />(\s*</?(?:p|li|div|dl|dd|dt|th|pre|td|ul|ol)[^>]*>)`)
	autopTrailingNewline = regexp.MustCompile(`\n</p>$`)
)

// wpautop ports WordPress's wpautop(): blank lines separate paragraphs and
// single newlines become <br />, outside of block-level elements and <pre>.
func wpautop(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	text += "\n"

	var preBlocks []string
	text = autopPre.ReplaceAllStringFunc(text, func(match string) string {
		preBlocks = append(preBlocks, match)
		return fmt.Sprintf("<pre wp-pre-tag-%d></pre>", len(preBlocks)-1)
	})

	text = autopDoubleBr.ReplaceAllString(text, "\n\n")
	text = autopBlockOpen.ReplaceAllString(text, "\n\n$1")
	text = autopBlockClose.ReplaceAllString(text, "$1\n\n")
	text = autopHr.ReplaceAllString(text, "$1\n\n")
	// Newlines inside tags (multi-line attributes) are not line breaks.
	text = autopTag.ReplaceAllStringFunc(text, func(tag string) string {
		return strings.ReplaceAll(tag, "\n", " <!-- wpnl --> ")
	})
	text = autopManyBreaks.ReplaceAllString(text, "\n\n")

	var paragraphs strings.Builder
	for _, paragraph := range autopSplit.Split(text, -1) {
		if paragraph == "" {
			continue
		}
		paragraphs.WriteString("<p>" + strings.Trim(paragraph, "\n") + "</p>\n")
	}
	text = paragraphs.String()

	text = autopEmptyP.ReplaceAllString(text, "")
	text = autopUnclosed.ReplaceAllString(text, "<p>$1</p></$2>")
	text = autopWrappedBlock.ReplaceAllString(text, "$1")
	text = autopWrappedLi.ReplaceAllString(text, "$1")
	text = autopQuoteOpen.ReplaceAllString(text, "<blockquote$1><p>")
	text = strings.ReplaceAll(text, "</blockquote></p>", "</p></blockquote>")
	text = autopPBeforeBlock.ReplaceAllString(text, "$1")
	text = autopPAfterBlock.ReplaceAllString(text, "$1")

	text = autopPreserve.ReplaceAllStringFunc(text, func(match string) string {
		return strings.ReplaceAll(match, "\n", "<WPPreserveNewline />")
	})
	text = strings.NewReplacer("<br>", "<br />", "<br/>", "<br />").Replace(text)
	text = autopNewline.ReplaceAllStringFunc(text, func(match string) string {
		if strings.HasPrefix(match, "<br />") {
			return match
		}
		return "<br />\n"
	})
	text = strings.ReplaceAll(text, "<WPPreserveNewline />", "\n")

	text = autopBrAfterBlock.ReplaceAllString(text, "$1")
	text = autopBrBeforeBlock.ReplaceAllString(text, "$1")
	text = autopTrailingNewline.ReplaceAllString(text, "</p>")

	for index, block := range preBlocks {
		text = strings.Replace(text, fmt.Sprintf("<pre wp-pre-tag-%d></pre>", index), block, 1)
	}
	text = strings.ReplaceAll(text, " <!-- wpnl --> ", "\n")
	text = strings.ReplaceAll(text, "<!-- wpnl -->", "\n")
	return text
}
