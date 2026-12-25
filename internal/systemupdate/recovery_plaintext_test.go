package systemupdate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveRecoveryPlaintextFinishesInterruptedCleanup(t *testing.T) {
	root := t.TempDir()
	point := RecoveryPoint{
		Dump:  RecoveryFile{Path: "database.dump"},
		Files: []RecoveryFile{{Path: "walnutcms.env"}, {Path: filepath.Join("plugins", "a")}},
	}
	if err := os.MkdirAll(filepath.Join(root, "plugins"), 0700); err != nil {
		t.Fatal(err)
	}
	// A crash removed the dump before the rest.
	for _, path := range []string{"walnutcms.env", filepath.Join("plugins", "a"), "archive.wcrp"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := removeRecoveryPlaintext(root, point); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"database.dump", "walnutcms.env", filepath.Join("plugins", "a")} {
		if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
			t.Fatalf("%s survived cleanup: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "archive.wcrp")); err != nil {
		t.Fatalf("encrypted archive was removed: %v", err)
	}
}
