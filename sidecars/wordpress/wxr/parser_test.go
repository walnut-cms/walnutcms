package wxr

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/sidecars/migration"
)

type collector struct {
	terms map[string]migration.Term
	items map[string]migration.Item
}

func newCollector() *collector {
	return &collector{
		terms: map[string]migration.Term{},
		items: map[string]migration.Item{},
	}
}

func (c *collector) OnTerm(term migration.Term) error {
	c.terms[term.ExternalID] = term
	return nil
}

func (c *collector) OnItem(item migration.Item) error {
	c.items[item.ID] = item
	return nil
}

func scan(t *testing.T, includePages bool) *collector {
	t.Helper()
	col := newCollector()
	src := New([]string{"testdata/sample.xml"}, includePages)
	if err := src.Scan(context.Background(), col); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return col
}

func TestParseTerms(t *testing.T) {
	col := scan(t, false)

	tech, ok := col.terms["category:tech"]
	if !ok {
		t.Fatal("missing category:tech")
	}
	if tech.Taxonomy != "categories" || tech.Name != "Tech" || tech.Slug != "tech" {
		t.Errorf("tech term = %+v", tech)
	}
	if tech.Description != "Technology posts" {
		t.Errorf("tech description = %q", tech.Description)
	}
	if tech.ParentExternalID != "" {
		t.Errorf("tech should have no parent, got %q", tech.ParentExternalID)
	}

	gadgets, ok := col.terms["category:gadgets"]
	if !ok {
		t.Fatal("missing category:gadgets")
	}
	if gadgets.ParentExternalID != "category:tech" {
		t.Errorf("gadgets parent = %q, want category:tech", gadgets.ParentExternalID)
	}

	review, ok := col.terms["post_tag:review"]
	if !ok {
		t.Fatal("missing post_tag:review")
	}
	if review.Taxonomy != "tags" || review.Name != "Review" {
		t.Errorf("review term = %+v", review)
	}
}

func TestParsePublishedPost(t *testing.T) {
	col := scan(t, false)

	post, ok := col.items["10"]
	if !ok {
		t.Fatal("missing post 10")
	}
	if post.Kind != "post" || post.Status != "published" {
		t.Errorf("post 10 kind=%s status=%s", post.Kind, post.Status)
	}
	if post.Title != "Hello Published" || post.Slug != "hello-published" {
		t.Errorf("post 10 title=%q slug=%q", post.Title, post.Slug)
	}
	if post.AuthorLogin != "alice" {
		t.Errorf("post 10 author=%q", post.AuthorLogin)
	}
	want := time.Date(2020, 3, 1, 8, 0, 0, 0, time.UTC)
	if !post.Date.Equal(want) {
		t.Errorf("post 10 date=%v, want %v", post.Date, want)
	}
	if post.ThumbnailID != "99" {
		t.Errorf("post 10 thumbnail=%q", post.ThumbnailID)
	}
	if post.SEODesc != "SEO description here" {
		t.Errorf("post 10 seo=%q", post.SEODesc)
	}
	if got := post.TermRefs["categories"]; len(got) != 1 || got[0] != "category:tech" {
		t.Errorf("post 10 categories=%v", got)
	}
	if got := post.TermRefs["tags"]; len(got) != 1 || got[0] != "post_tag:review" {
		t.Errorf("post 10 tags=%v", got)
	}
	if post.ExcerptHTML != "A short summary" {
		t.Errorf("post 10 excerpt=%q", post.ExcerptHTML)
	}
}

func TestParseDraftWithZeroedDate(t *testing.T) {
	col := scan(t, false)

	draft, ok := col.items["11"]
	if !ok {
		t.Fatal("missing post 11")
	}
	if draft.Status != "draft" {
		t.Errorf("post 11 status=%s, want draft", draft.Status)
	}
	// 0000-00-00 dates must fall back to zero time, not error.
	if !draft.Date.IsZero() {
		t.Errorf("post 11 date should be zero, got %v", draft.Date)
	}
}

func TestParseScheduledStatus(t *testing.T) {
	col := scan(t, false)

	scheduled, ok := col.items["12"]
	if !ok {
		t.Fatal("missing post 12")
	}
	if scheduled.Status != "scheduled" {
		t.Errorf("post 12 status=%s, want scheduled", scheduled.Status)
	}
	want := time.Date(2099, 1, 1, 12, 0, 0, 0, time.UTC)
	if !scheduled.Date.Equal(want) {
		t.Errorf("post 12 date=%v, want %v", scheduled.Date, want)
	}
}

func TestPagesSkippedByDefault(t *testing.T) {
	col := scan(t, false)
	if _, ok := col.items["13"]; ok {
		t.Error("page 13 should be skipped when includePages=false")
	}

	colWith := scan(t, true)
	page, ok := colWith.items["13"]
	if !ok {
		t.Fatal("page 13 should be present when includePages=true")
	}
	if page.Kind != "page" || page.Status != "published" {
		t.Errorf("page 13 kind=%s status=%s", page.Kind, page.Status)
	}
}

func TestAttachmentAndNonContentSkipped(t *testing.T) {
	col := scan(t, false)

	attachment, ok := col.items["99"]
	if !ok {
		t.Fatal("attachment 99 should still be emitted (for the thumbnail index)")
	}
	if attachment.Kind != "attachment" {
		t.Errorf("item 99 kind=%s, want attachment", attachment.Kind)
	}
	if attachment.AttachmentURL != "https://old.example.com/wp-content/uploads/featured.jpg" {
		t.Errorf("attachment 99 url=%q", attachment.AttachmentURL)
	}

	// trash post and nav_menu_item are dropped entirely.
	if _, ok := col.items["14"]; ok {
		t.Error("trashed post 14 should be dropped")
	}
	if _, ok := col.items["15"]; ok {
		t.Error("nav_menu_item 15 should be dropped")
	}
}

func TestStatusReportedRaw(t *testing.T) {
	col := scan(t, false)
	if col.items["11"].RawStatus != "draft" {
		t.Errorf("raw status not preserved: %q", col.items["11"].RawStatus)
	}
}

func TestParseProtectedPostAndEncodedSlug(t *testing.T) {
	path := t.TempDir() + "/export.xml"
	wxrFile := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:wp="http://wordpress.org/export/1.2/">
<channel>
	<wp:base_site_url>http://Old.Example.com:8081</wp:base_site_url>
	<item>
		<title>Secret</title>
		<content:encoded><![CDATA[Members only text]]></content:encoded>
		<wp:post_id>7</wp:post_id>
		<wp:post_name>%e6%97%a5%e6%9c%ac</wp:post_name>
		<wp:status>publish</wp:status>
		<wp:post_type>post</wp:post_type>
		<wp:post_password>hunter2</wp:post_password>
	</item>
</channel>
</rss>`
	if err := os.WriteFile(path, []byte(wxrFile), 0o600); err != nil {
		t.Fatal(err)
	}
	src := New([]string{path}, false)
	col := newCollector()
	if err := src.Scan(context.Background(), col); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	item := col.items["7"]
	if item.Status != "draft" || len(item.Warnings) == 0 {
		t.Errorf("protected post status = %q warnings %v, want draft with a warning", item.Status, item.Warnings)
	}
	if item.Slug != "日本" {
		t.Errorf("slug = %q, want decoded", item.Slug)
	}
	if strings.TrimSpace(item.ContentHTML) != "<p>Members only text</p>" {
		t.Errorf("classic content not paragraphed: %q", item.ContentHTML)
	}
	if hosts := src.SiteHosts(); len(hosts) != 1 || hosts[0] != "old.example.com:8081" {
		t.Errorf("site hosts = %v", hosts)
	}
}
