// Package wxr stream-parses WordPress eXtended RSS export files with constant
// memory: one <item> is decoded at a time, so multi-gigabyte exports work.
package wxr

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/sidecars/migration"
)

// Source streams one or more WXR files (WordPress can split large exports).
type Source struct {
	Paths        []string
	IncludePages bool

	// The first Scan indexes the media library and the site's hosts in an
	// extra pass: galleries reference attachments that can appear anywhere
	// in the files.
	indexed bool
	media   *mediaIndex
	hosts   []string
}

func New(paths []string, includePages bool) *Source {
	return &Source{Paths: paths, IncludePages: includePages}
}

func (s *Source) Name() string { return "wordpress" }

// SiteHosts lists the hosts the export says the site ran on.
func (s *Source) SiteHosts() []string { return s.hosts }

func (s *Source) Scan(ctx context.Context, sink migration.ScanSink) error {
	if !s.indexed {
		s.media = newMediaIndex()
		for _, path := range s.Paths {
			if err := s.scanFile(ctx, path, nil); err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
		}
		s.indexed = true
	}
	for _, path := range s.Paths {
		if err := s.scanFile(ctx, path, sink); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

func (s *Source) addHost(rawURL string) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" {
		return
	}
	host := strings.ToLower(parsed.Host)
	for _, known := range s.hosts {
		if known == host {
			return
		}
	}
	s.hosts = append(s.hosts, host)
}

// scanFile streams one file into sink. A nil sink indexes media and site
// hosts instead.
func (s *Source) scanFile(ctx context.Context, path string, sink migration.ScanSink) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	decoder := xml.NewDecoder(file)
	decoder.Strict = false // real-world WXR contains stray entities and control chars

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}

		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}

		if sink == nil {
			switch {
			case isWPElement(start, "base_site_url"), isWPElement(start, "base_blog_url"):
				text, err := elementText(decoder, start)
				if err != nil {
					return err
				}
				s.addHost(text)
			case start.Name.Local == "item":
				item, meta, err := s.parseItem(decoder, start)
				if err != nil {
					return err
				}
				if item != nil && item.Kind == "attachment" {
					s.media.add(attachment{
						id: item.ID, url: item.AttachmentURL, alt: meta.alt, caption: htmlText(item.ExcerptHTML),
						parent: meta.parent, menuOrder: meta.menuOrder,
					})
				}
			}
			continue
		}

		switch {
		case isWPElement(start, "category"):
			term, err := parseChannelCategory(decoder, start)
			if err != nil {
				return err
			}
			if term != nil {
				if err := sink.OnTerm(*term); err != nil {
					return err
				}
			}
		case isWPElement(start, "tag"):
			term, err := parseChannelTag(decoder, start)
			if err != nil {
				return err
			}
			if term != nil {
				if err := sink.OnTerm(*term); err != nil {
					return err
				}
			}
		case start.Name.Local == "item":
			item, meta, err := s.parseItem(decoder, start)
			if err != nil {
				return err
			}
			if item != nil && item.Kind != "attachment" {
				s.prepareItem(item, meta)
			}
			if item != nil {
				if err := sink.OnItem(*item); err != nil {
					return err
				}
			}
		}
	}
}

// isWPElement matches elements in any wordpress.org/export namespace version
// (WXR 1.0/1.1/1.2 differ only in the version suffix).
func isWPElement(start xml.StartElement, local string) bool {
	return start.Name.Local == local && strings.Contains(start.Name.Space, "wordpress.org/export")
}

func isContentEncoded(start xml.StartElement) bool {
	return start.Name.Local == "encoded" && strings.Contains(start.Name.Space, "modules/content")
}

func isExcerptEncoded(start xml.StartElement) bool {
	return start.Name.Local == "encoded" && strings.Contains(start.Name.Space, "excerpt")
}

func isDCCreator(start xml.StartElement) bool {
	return start.Name.Local == "creator" && strings.Contains(start.Name.Space, "purl.org/dc")
}

func elementText(decoder *xml.Decoder, start xml.StartElement) (string, error) {
	var value string
	if err := decoder.DecodeElement(&value, &start); err != nil {
		return "", err
	}
	return value, nil
}

func attr(start xml.StartElement, name string) string {
	for _, a := range start.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func parseChannelCategory(decoder *xml.Decoder, start xml.StartElement) (*migration.Term, error) {
	term := migration.Term{Taxonomy: "categories"}
	var parentNicename string

	if err := walkChildren(decoder, start, func(child xml.StartElement) error {
		text, err := elementText(decoder, child)
		if err != nil {
			return err
		}
		switch child.Name.Local {
		case "category_nicename":
			term.Slug = strings.TrimSpace(text)
		case "cat_name":
			term.Name = strings.TrimSpace(text)
		case "category_description":
			term.Description = strings.TrimSpace(text)
		case "category_parent":
			parentNicename = strings.TrimSpace(text)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	if term.Slug == "" {
		return nil, nil
	}
	if term.Name == "" {
		term.Name = term.Slug
	}
	term.ExternalID = "category:" + term.Slug
	if parentNicename != "" {
		term.ParentExternalID = "category:" + parentNicename
	}
	return &term, nil
}

func parseChannelTag(decoder *xml.Decoder, start xml.StartElement) (*migration.Term, error) {
	term := migration.Term{Taxonomy: "tags"}

	if err := walkChildren(decoder, start, func(child xml.StartElement) error {
		text, err := elementText(decoder, child)
		if err != nil {
			return err
		}
		switch child.Name.Local {
		case "tag_slug":
			term.Slug = strings.TrimSpace(text)
		case "tag_name":
			term.Name = strings.TrimSpace(text)
		case "tag_description":
			term.Description = strings.TrimSpace(text)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	if term.Slug == "" {
		return nil, nil
	}
	if term.Name == "" {
		term.Name = term.Slug
	}
	term.ExternalID = "post_tag:" + term.Slug
	return &term, nil
}

// itemMeta holds WordPress fields that do not map onto migration.Item.
type itemMeta struct {
	password  string
	parent    string
	menuOrder int
	alt       string
}

// prepareItem renders the post body the way WordPress displays it and keeps
// password-protected posts out of public view.
func (s *Source) prepareItem(item *migration.Item, meta itemMeta) {
	content, warnings := renderContent(item.ContentHTML, item.ID, s.media)
	item.ContentHTML = content
	item.Warnings = append(item.Warnings, warnings...)
	if meta.password != "" && item.Status != "draft" {
		// The CMS has no password protection; publishing the post would show
		// its protected content to everyone.
		item.Status = "draft"
		item.Warnings = append(item.Warnings, "password-protected post imported as draft")
	}
}

func htmlText(fragment string) string {
	return strings.TrimSpace(htmlTagPattern.ReplaceAllString(fragment, ""))
}

func (s *Source) parseItem(decoder *xml.Decoder, start xml.StartElement) (*migration.Item, itemMeta, error) {
	item := migration.Item{TermRefs: map[string][]string{}}
	var meta itemMeta
	var dateGMT, dateLocal string

	if err := walkChildren(decoder, start, func(child xml.StartElement) error {
		switch {
		case child.Name.Local == "title" && child.Name.Space == "":
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			item.Title = strings.TrimSpace(text)
		case isContentEncoded(child):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			item.ContentHTML = text
		case isExcerptEncoded(child):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			item.ExcerptHTML = text
		case isDCCreator(child):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			item.AuthorKey = strings.TrimSpace(text)
			item.AuthorLogin = item.AuthorKey
		case child.Name.Local == "category":
			domain := attr(child, "domain")
			nicename := attr(child, "nicename")
			if _, err := elementText(decoder, child); err != nil { // consume
				return err
			}
			switch domain {
			case "category":
				item.TermRefs["categories"] = append(item.TermRefs["categories"], "category:"+nicename)
			case "post_tag":
				item.TermRefs["tags"] = append(item.TermRefs["tags"], "post_tag:"+nicename)
			}
		case isWPElement(child, "post_id"):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			item.ID = strings.TrimSpace(text)
		case isWPElement(child, "post_name"):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			item.Slug = decodeSlug(text)
		case isWPElement(child, "post_password"):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			meta.password = strings.TrimSpace(text)
		case isWPElement(child, "post_parent"):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			meta.parent = strings.TrimSpace(text)
		case isWPElement(child, "menu_order"):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			meta.menuOrder, _ = strconv.Atoi(strings.TrimSpace(text))
		case isWPElement(child, "post_type"):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			item.Kind = mapPostType(strings.TrimSpace(text))
		case isWPElement(child, "status"):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			item.RawStatus = strings.TrimSpace(text)
		case isWPElement(child, "post_date_gmt"):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			dateGMT = strings.TrimSpace(text)
		case isWPElement(child, "post_date"):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			dateLocal = strings.TrimSpace(text)
		case isWPElement(child, "attachment_url"):
			text, err := elementText(decoder, child)
			if err != nil {
				return err
			}
			item.AttachmentURL = strings.TrimSpace(text)
		case isWPElement(child, "postmeta"):
			key, value, err := parsePostmeta(decoder, child)
			if err != nil {
				return err
			}
			switch key {
			case "_thumbnail_id":
				item.FeaturedMediaRef = value
				item.ThumbnailID = value
			case "rank_math_description", "_yoast_wpseo_metadesc":
				if item.SEODesc == "" {
					item.SEODesc = value
				}
			case "_wp_attachment_image_alt":
				meta.alt = value
			}
		default:
			if err := decoder.Skip(); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, meta, err
	}

	item.Status = mapStatus(item.RawStatus, item.Kind)
	item.Date = parseWPDate(dateGMT, dateLocal)

	if item.Kind == "page" && !s.IncludePages {
		return nil, meta, nil
	}
	if item.Kind == "other" {
		return nil, meta, nil
	}
	// Drop non-content (trash, auto-draft, revisions) but keep attachments —
	// they carry the media URLs the thumbnail index needs.
	if item.Status == "skip" && item.Kind != "attachment" {
		return nil, meta, nil
	}
	return &item, meta, nil
}

var htmlTagPattern = regexp.MustCompile(`<[^>]*>`)

// decodeSlug undoes the percent-encoding WordPress applies to non-ASCII
// post names, so the CMS can transliterate them instead of mangling the
// escape sequences.
func decodeSlug(raw string) string {
	raw = strings.TrimSpace(raw)
	if decoded, err := url.PathUnescape(raw); err == nil {
		return decoded
	}
	return raw
}

func parsePostmeta(decoder *xml.Decoder, start xml.StartElement) (key, value string, err error) {
	err = walkChildren(decoder, start, func(child xml.StartElement) error {
		text, err := elementText(decoder, child)
		if err != nil {
			return err
		}
		switch child.Name.Local {
		case "meta_key":
			key = strings.TrimSpace(text)
		case "meta_value":
			value = strings.TrimSpace(text)
		}
		return nil
	})
	return key, value, err
}

// walkChildren invokes fn for each direct child StartElement of start. fn must
// fully consume the child (DecodeElement or Skip).
func walkChildren(decoder *xml.Decoder, start xml.StartElement, fn func(xml.StartElement) error) error {
	for {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		switch typed := token.(type) {
		case xml.StartElement:
			if err := fn(typed); err != nil {
				return err
			}
		case xml.EndElement:
			if typed.Name == start.Name {
				return nil
			}
		}
	}
}

func mapPostType(postType string) string {
	switch postType {
	case "post":
		return "post"
	case "page":
		return "page"
	case "attachment":
		return "attachment"
	default:
		return "other" // nav_menu_item, revision, custom types
	}
}

// mapStatus translates wp:status into the CMS workflow stages.
//   - publish -> published
//   - draft, pending -> draft
//   - future -> scheduled
//   - private -> draft (no private stage in the CMS)
//   - anything else (trash, auto-draft, inherit for non-attachments) -> skip
func mapStatus(raw, kind string) string {
	if kind == "attachment" {
		return "skip" // attachments are media, not entries
	}
	switch raw {
	case "publish":
		return "published"
	case "draft", "pending":
		return "draft"
	case "future":
		return "scheduled"
	case "private":
		return "draft"
	default:
		return "skip"
	}
}

// parseWPDate prefers post_date_gmt; WordPress writes "0000-00-00 00:00:00"
// for drafts that were never scheduled, in which case the local date (or zero
// time) is used.
func parseWPDate(gmt, local string) time.Time {
	if t, ok := parseWPTimestamp(gmt, time.UTC); ok {
		return t
	}
	if t, ok := parseWPTimestamp(local, time.Local); ok {
		return t
	}
	return time.Time{}
}

func parseWPTimestamp(value string, loc *time.Location) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "0000") {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", value, loc)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
