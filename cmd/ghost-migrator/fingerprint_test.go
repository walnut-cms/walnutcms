package main

import (
	"os"
	"testing"

	"github.com/walnut-cms/walnutcms/sidecars/migration/cli"
)

func TestFingerprintSerializationIsStable(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("export.data", []byte("export one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	opts := &options{cmsURL: "https://cms.example.test", site: "site-1", typeKey: "article", mediaBaseURL: "https://media.example.test", defaultAuthor: "fallback@example.test", authorMap: "Editor=editor@example.test", exports: migrationcli.StringList{"export.data"}}
	got, err := fingerprint(opts)
	if err != nil {
		t.Fatal(err)
	}
	if got != "9807d492be332ca1c42140d8" {
		t.Fatalf("fingerprint changed: %s", got)
	}
	if err := os.WriteFile("export.data", []byte("export two\n"), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := fingerprint(opts)
	if err != nil {
		t.Fatal(err)
	}
	if changed == got {
		t.Fatal("changed export content retained fingerprint")
	}
	if err := os.Remove("export.data"); err != nil {
		t.Fatal(err)
	}
	if _, err := fingerprint(opts); err == nil {
		t.Fatal("missing export was accepted")
	}
}
