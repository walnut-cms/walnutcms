package ghostexport

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/walnut-cms/walnutcms/sidecars/migration"
)

type collector struct {
	terms []migration.Term
	items []migration.Item
}

func (c *collector) OnTerm(term migration.Term) error { c.terms = append(c.terms, term); return nil }
func (c *collector) OnItem(item migration.Item) error { c.items = append(c.items, item); return nil }

func TestJSONSourceMapsGhostPostsSafely(t *testing.T) {
	source, err := New([]string{"testdata/sample.json"})
	if err != nil {
		t.Fatal(err)
	}
	c := &collector{}
	if err := source.Scan(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if len(c.terms) != 1 {
		t.Fatalf("terms=%d want 1 public tag", len(c.terms))
	}
	if len(c.items) != 2 {
		t.Fatalf("items=%d want 2 posts and no page", len(c.items))
	}
	if c.items[0].Status != "published" || c.items[0].AuthorKey != "ghost@example.com" {
		t.Fatalf("unexpected public post: %+v", c.items[0])
	}
	if len(c.items[0].TermRefs["tags"]) != 1 {
		t.Fatalf("internal tag was not filtered: %+v", c.items[0].TermRefs)
	}
	if c.items[1].Status != "draft" || len(c.items[1].Warnings) == 0 {
		t.Fatalf("restricted post not protected: %+v", c.items[1])
	}
}

func TestBackupZIPFindsContentAndMedia(t *testing.T) {
	temp := t.TempDir()
	zipPath := filepath.Join(temp, "backup.zip")
	out, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(out)
	jsonBytes, _ := os.ReadFile("testdata/sample.json")
	addZip(t, writer, "site/content/data/site.json", jsonBytes)
	addZip(t, writer, "site/content/images/hello.jpg", []byte("image"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	out.Close()
	source, err := New([]string{zipPath})
	if err != nil {
		t.Fatal(err)
	}
	media, found, err := source.LoadBundledMedia(context.Background(), "https://old.test/content/images/hello.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if !found || media == nil {
		t.Fatalf("media found=%v media=%#v", found, media)
	}
	defer media.Content.Close()
	data, err := io.ReadAll(media.Content)
	if err != nil {
		t.Fatal(err)
	}
	if media.Filename != "hello.jpg" || media.Size != int64(len(data)) || string(data) != "image" {
		t.Fatalf("media=%#v data=%q", media, data)
	}
}

func addZip(t *testing.T, writer *zip.Writer, name string, data []byte) {
	t.Helper()
	part, err := writer.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
}

func TestPostsMetaSuppliesEmailOnlyAndDescription(t *testing.T) {
	path := filepath.Join(t.TempDir(), "export.json")
	payload := `{"db":[{"data":{
		"posts":[
			{"id":"p1","title":"Newsletter","slug":"newsletter","html":"<p>x</p>","status":"published","visibility":"public","published_at":"2024-01-01T00:00:00.000Z"},
			{"id":"p2","title":"Public","slug":"public","html":"<p>y</p>","status":"published","visibility":"public","published_at":"2024-01-01T00:00:00.000Z"}
		],
		"posts_meta":[
			{"post_id":"p1","email_only":1,"meta_description":null},
			{"post_id":"p2","email_only":0,"meta_description":"Search summary"}
		],
		"tags":[],"users":[],"posts_tags":[],"posts_authors":[]
	}}]}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := New([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	c := &collector{}
	if err := source.Scan(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if c.items[0].Status != "draft" {
		t.Errorf("email-only post status = %q, want draft", c.items[0].Status)
	}
	if c.items[1].Status != "published" || c.items[1].SEODesc != "Search summary" {
		t.Errorf("public post = %+v", c.items[1])
	}
}
