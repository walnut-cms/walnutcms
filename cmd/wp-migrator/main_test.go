package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/walnut-cms/walnutcms/sidecars/migration/cli"
)

func TestFingerprintIncludesFileContentAndOptions(t *testing.T) {
	dir := t.TempDir()
	exportPath := filepath.Join(dir, "export.xml")
	if err := os.WriteFile(exportPath, []byte("<rss><channel>one</channel></rss>"), 0o600); err != nil {
		t.Fatalf("write export: %v", err)
	}

	base := &options{
		cmsURL:        "https://cms.example.test",
		site:          "site-1",
		wxrPaths:      migrationcli.StringList{exportPath},
		mediaBaseURL:  "https://media.example.test",
		includePages:  false,
		authorMap:     "editor=editor@example.test",
		defaultAuthor: "fallback@example.test",
		typeKey:       "article",
	}

	first, err := fingerprint(base)
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}

	changedType := *base
	changedType.typeKey = "post"
	if sameFingerprint(t, first, &changedType) {
		t.Fatal("fingerprint did not change when type key changed")
	}

	changedPages := *base
	changedPages.includePages = true
	if sameFingerprint(t, first, &changedPages) {
		t.Fatal("fingerprint did not change when include-pages changed")
	}

	changedAuthors := *base
	changedAuthors.authorMap = "editor=other@example.test"
	if sameFingerprint(t, first, &changedAuthors) {
		t.Fatal("fingerprint did not change when author map changed")
	}

	if err := os.WriteFile(exportPath, []byte("<rss><channel>two</channel></rss>"), 0o600); err != nil {
		t.Fatalf("rewrite export: %v", err)
	}
	if sameFingerprint(t, first, base) {
		t.Fatal("fingerprint did not change when export content changed")
	}
}

func sameFingerprint(t *testing.T, want string, opts *options) bool {
	t.Helper()

	got, err := fingerprint(opts)
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	return got == want
}
