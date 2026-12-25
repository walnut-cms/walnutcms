package database

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/walnut-cms/walnutcms/migrations"
)

// migrationSource holds the migration files this binary runs. Tests replace
// it with the embedded files plus fixture migrations appended after them.
var migrationSource fs.FS = migrations.FS

type MigrationDefinition struct {
	ID     int64
	Name   string
	SHA256 string
}

// EmbeddedMigrationCatalog is the immutable ancestry known to this binary.
// File names, pairs, and ordering are checked before a migration can run.
func EmbeddedMigrationCatalog() ([]MigrationDefinition, error) {
	entries, err := fs.ReadDir(migrationSource, ".")
	if err != nil {
		return nil, err
	}
	catalog := make([]MigrationDefinition, 0, len(entries)/2)
	seen := make(map[int64]struct{})
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".up.sql") {
			continue
		}
		prefix, _, ok := strings.Cut(name, "_")
		if !ok || len(prefix) != 14 {
			return nil, fmt.Errorf("invalid migration filename %q", name)
		}
		id, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid migration ID in %q", name)
		}
		if _, exists := seen[id]; exists {
			return nil, fmt.Errorf("duplicate migration ID %d", id)
		}
		seen[id] = struct{}{}
		body, err := fs.ReadFile(migrationSource, name)
		if err != nil {
			return nil, err
		}
		if len(body) == 0 {
			return nil, fmt.Errorf("empty migration %q", name)
		}
		downName := strings.TrimSuffix(name, ".up.sql") + ".down.sql"
		if _, err := fs.Stat(migrationSource, downName); err != nil {
			return nil, fmt.Errorf("missing development down migration for %s: %w", name, err)
		}
		digest := sha256.Sum256(body)
		catalog = append(catalog, MigrationDefinition{ID: id, Name: name, SHA256: hex.EncodeToString(digest[:])})
	}
	if len(catalog) == 0 {
		return nil, fmt.Errorf("no embedded migrations found")
	}
	sort.Slice(catalog, func(i, j int) bool { return catalog[i].ID < catalog[j].ID })
	return catalog, nil
}
