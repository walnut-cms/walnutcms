package migrations

import (
	"io/fs"
	"strings"
	"testing"
)

func TestEmbeddedMigrationPairs(t *testing.T) {
	up, err := fs.Glob(FS, "*.up.sql")
	if err != nil {
		t.Fatalf("list up migrations: %v", err)
	}
	down, err := fs.Glob(FS, "*.down.sql")
	if err != nil {
		t.Fatalf("list down migrations: %v", err)
	}
	if len(up) == 0 || len(up) != len(down) {
		t.Fatalf("expected matching embedded up/down migrations, got up=%d down=%d", len(up), len(down))
	}
	for _, upName := range up {
		downName := strings.TrimSuffix(upName, ".up.sql") + ".down.sql"
		if _, err := fs.Stat(FS, downName); err != nil {
			t.Fatalf("missing embedded down migration for %s", upName)
		}
	}
}
