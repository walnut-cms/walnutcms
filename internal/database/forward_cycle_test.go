package database

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/testdatabase"
	"github.com/walnut-cms/walnutcms/migrations"
	"gorm.io/gorm"
)

// withFixtureMigrations appends test-only migrations after the embedded ones
// for the duration of a test. Their IDs follow the embedded head in order.
func withFixtureMigrations(t *testing.T, upSQL ...string) []int64 {
	t.Helper()
	catalog, err := EmbeddedMigrationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	source := fstest.MapFS{}
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		body, err := fs.ReadFile(migrations.FS, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		source[entry.Name()] = &fstest.MapFile{Data: body}
	}
	var ids []int64
	for index, body := range upSQL {
		id := catalog[len(catalog)-1].ID + int64(index) + 1
		name := fmt.Sprintf("%d_fixture_%d", id, index)
		source[name+".up.sql"] = &fstest.MapFile{Data: []byte(body)}
		source[name+".down.sql"] = &fstest.MapFile{Data: []byte("SELECT 1;")}
		ids = append(ids, id)
	}
	previous := migrationSource
	migrationSource = source
	t.Cleanup(func() { migrationSource = previous })
	return ids
}

func TestForwardOnlyCycleAndInterruptedIndexInPostgres(t *testing.T) {
	connection := testdatabase.IsolatedURL(t)
	if err := RunMigrations(connection); err != nil {
		t.Fatal(err)
	}
	catalog, err := EmbeddedMigrationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	head := catalog[len(catalog)-1].ID
	driver, err := newReceiptDriver(connection, "v2.0.0", catalog)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	run := func(id int64, body string, clean bool) {
		t.Helper()
		sum := sha256.Sum256([]byte(body))
		definition := MigrationDefinition{ID: id, SHA256: hex.EncodeToString(sum[:])}
		driver.catalog[id] = definition
		if err := driver.SetVersion(int(id), true); err != nil {
			t.Fatal(err)
		}
		if err := driver.Run(bytes.NewBufferString(body)); err != nil {
			t.Fatal(err)
		}
		if clean {
			if err := driver.SetVersion(int(id), false); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Fixture DDL is test-only; published production SQL still comes from Atlas.
	if _, err := driver.conn.ExecContext(context.Background(), `CREATE TABLE rollback_entries(id text PRIMARY KEY,title text NOT NULL); INSERT INTO rollback_entries VALUES ('A','Original')`); err != nil {
		t.Fatal(err)
	}
	m21 := head + 1
	m22 := head + 2
	run(m21, `ALTER TABLE rollback_entries ADD COLUMN seo_title text; CREATE TABLE rollback_translations(id text PRIMARY KEY,entry_id text NOT NULL,body text NOT NULL)`, true)
	if _, err := driver.conn.ExecContext(context.Background(), `UPDATE rollback_entries SET seo_title='Custom SEO' WHERE id='A'; INSERT INTO rollback_entries VALUES ('B','New entry','B SEO'); INSERT INTO rollback_translations VALUES ('B-fr','B','Preserved translation')`); err != nil {
		t.Fatal(err)
	}
	// Rolling the application back does not call SetVersion or execute schema SQL.
	driver.version = "v2.0.0"
	if _, err := driver.conn.ExecContext(context.Background(), `UPDATE rollback_entries SET title='Edited by 2.0' WHERE id='A'; INSERT INTO rollback_entries(id,title) VALUES ('C','Created by 2.0')`); err != nil {
		t.Fatal(err)
	}
	position, dirty, err := driver.Version()
	if err != nil || dirty || position != int(m21) {
		t.Fatalf("rollback altered migration cursor: %d %v %v", position, dirty, err)
	}
	driver.version = "v2.2.0"
	run(m22, `ALTER TABLE rollback_entries ADD COLUMN seo_description text; UPDATE rollback_entries SET seo_title=title WHERE seo_title IS NULL`, false)
	// Simulate death after SQL + receipt commit and before golang-migrate cleans.
	position, dirty, err = driver.Version()
	if err != nil || !dirty || position != int(m22) {
		t.Fatal("commit-before-clean-marker not reproduced")
	}
	var receipts int
	if err := driver.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM migration_receipts WHERE migration_id IN ($1,$2)", m21, m22).Scan(&receipts); err != nil || receipts != 2 {
		t.Fatalf("receipts missing: %d %v", receipts, err)
	}
	if err := driver.postgres.SetVersion(int(m22), false); err != nil {
		t.Fatal(err)
	} // audited repair's bookkeeping step, no SQL replay
	for range 3 {
		driver.version = "v2.0.0"
		driver.version = "v2.2.0"
		if err := verifyMigrationReceipts(driver, append(catalog, driver.catalog[m21], driver.catalog[m22]), int(m22)); err != nil {
			t.Fatal(err)
		}
	}
	var title, seo, translated, cSEO string
	if err := driver.conn.QueryRowContext(context.Background(), "SELECT title,seo_title FROM rollback_entries WHERE id='A'").Scan(&title, &seo); err != nil {
		t.Fatal(err)
	}
	if err := driver.conn.QueryRowContext(context.Background(), "SELECT body FROM rollback_translations WHERE id='B-fr'").Scan(&translated); err != nil {
		t.Fatal(err)
	}
	if err := driver.conn.QueryRowContext(context.Background(), "SELECT seo_title FROM rollback_entries WHERE id='C'").Scan(&cSEO); err != nil {
		t.Fatal(err)
	}
	if title != "Edited by 2.0" || seo != "Custom SEO" || translated != "Preserved translation" || cSEO != "Created by 2.0" {
		t.Fatalf("acknowledged data changed: %q %q %q %q", title, seo, translated, cSEO)
	}
	t.Run("partial-concurrent-index", func(t *testing.T) {
		if _, err := driver.conn.ExecContext(context.Background(), `CREATE TABLE rollback_index_fixture(id int); INSERT INTO rollback_index_fixture VALUES(1),(1)`); err != nil {
			t.Fatal(err)
		}
		id := m22 + 1
		body := []byte(`CREATE UNIQUE INDEX CONCURRENTLY rollback_unique_fixture ON rollback_index_fixture(id)`)
		sum := sha256.Sum256(body)
		definition := MigrationDefinition{ID: id, SHA256: hex.EncodeToString(sum[:])}
		driver.catalog[id] = definition
		inspect := func(ctx context.Context, c *sql.Conn) (bool, error) {
			var valid bool
			err := c.QueryRowContext(ctx, `SELECT COALESCE((SELECT indisvalid FROM pg_index WHERE indexrelid=to_regclass('rollback_unique_fixture')),false)`).Scan(&valid)
			return valid, err
		}
		procedure := NonTransactionalProcedure{MigrationID: id, SHA256: definition.SHA256, Inspect: inspect, Resume: func(ctx context.Context, c *sql.Conn, body []byte) error {
			if _, err := c.ExecContext(ctx, "DROP INDEX CONCURRENTLY IF EXISTS rollback_unique_fixture"); err != nil {
				return err
			}
			_, err := c.ExecContext(ctx, string(body))
			return err
		}}
		RegisterNonTransactionalProcedure(procedure)
		t.Cleanup(func() { delete(nonTransactionalProcedures, id) })
		if err := driver.SetVersion(int(id), true); err != nil {
			t.Fatal(err)
		}
		if err := driver.Run(bytes.NewReader(body)); err == nil {
			t.Fatal("duplicate index unexpectedly succeeded")
		}
		valid, err := inspect(context.Background(), driver.conn)
		if err != nil || valid {
			t.Fatal("expected invalid partial index")
		}
		var status string
		if err := driver.conn.QueryRowContext(context.Background(), "SELECT status FROM migration_attempts WHERE id=$1", driver.attempt).Scan(&status); err != nil || status != "needs_repair" {
			t.Fatalf("ambiguous partial migration reopened: %s %v", status, err)
		}
		// Explicit data conflict resolution preserves both records.
		if _, err := driver.conn.ExecContext(context.Background(), `UPDATE rollback_index_fixture SET id=2 WHERE ctid=(SELECT ctid FROM rollback_index_fixture LIMIT 1)`); err != nil {
			t.Fatal(err)
		}
		if err := driver.Run(bytes.NewReader(body)); err != nil {
			t.Fatal(err)
		}
		if err := driver.SetVersion(int(id), false); err != nil {
			t.Fatal(err)
		}
		valid, err = inspect(context.Background(), driver.conn)
		if err != nil || !valid {
			t.Fatal("repair did not prove valid index")
		}
	})
	t.Logf("M21=%d applied once; M22=%d preserved all old/new writes", m21, m22)
}

func TestTransactionalFailureCanOnlyRetryFromProvenPredecessor(t *testing.T) {
	connection := testdatabase.IsolatedURL(t)
	// A migration after the ledger migration; its SQL is test-only.
	withFixtureMigrations(t, `ALTER TABLE schema_compatibility_states ADD COLUMN fixture_probe text;`)
	catalog, err := EmbeddedMigrationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	driver, err := newReceiptDriver(connection, "repair-test", catalog)
	if err != nil {
		t.Fatal(err)
	}
	defer driver.Close()
	ctx := context.Background()
	for _, definition := range catalog[:len(catalog)-1] {
		body, err := fs.ReadFile(migrationSource, definition.Name)
		if err != nil {
			t.Fatal(err)
		}
		if err := driver.SetVersion(int(definition.ID), true); err != nil {
			t.Fatal(err)
		}
		if err := driver.Run(bytes.NewReader(body)); err != nil {
			t.Fatal(err)
		}
		if err := driver.SetVersion(int(definition.ID), false); err != nil {
			t.Fatal(err)
		}
	}
	latest := catalog[len(catalog)-1]
	blocker, err := driver.pool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback()
	// Fail a real immutable ALTER through lock timeout, without altering its SQL.
	if _, err := blocker.ExecContext(ctx, "LOCK TABLE schema_compatibility_states IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	if _, err := driver.conn.ExecContext(ctx, "SET lock_timeout = '50ms'"); err != nil {
		t.Fatal(err)
	}
	if err := driver.SetVersion(int(latest.ID), true); err != nil {
		t.Fatal(err)
	}
	body, err := fs.ReadFile(migrationSource, latest.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := driver.Run(bytes.NewReader(body)); err == nil {
		t.Fatal("blocked migration unexpectedly committed")
	}
	if err := blocker.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := RunMigrations(connection); err == nil {
		t.Fatal("dirty transaction was automatically retried")
	}
	if err := RepairCommittedMigrationCursor(connection); err == nil {
		t.Fatal("uncommitted migration accepted as committed")
	}
	if _, err := driver.conn.ExecContext(ctx, "UPDATE migration_attempts SET sha256=$1 WHERE id=$2", strings.Repeat("0", 64), driver.attempt); err != nil {
		t.Fatal(err)
	}
	if err := RepairRolledBackMigration(connection); err == nil {
		t.Fatal("mismatched attempt accepted as proof of transactional rollback")
	}
	if _, err := driver.conn.ExecContext(ctx, "UPDATE migration_attempts SET sha256=$1,status='running' WHERE id=$2", latest.SHA256, driver.attempt); err != nil {
		t.Fatal(err)
	}
	if err := RepairRolledBackMigration(connection); err != nil {
		t.Fatalf("audited transactional repair: %v", err)
	}
	head, dirty, err := driver.Version()
	if err != nil || dirty || head != int(catalog[len(catalog)-2].ID) {
		t.Fatalf("did not restore proven predecessor cursor: %d %v %v", head, dirty, err)
	}
	if err := RunMigrations(connection); err != nil {
		t.Fatalf("retry immutable forward migration: %v", err)
	}
	if err := verifyMigrationReceipts(driver, catalog, int(latest.ID)); err != nil {
		t.Fatal(err)
	}
	// A previous unresolved nontransactional attempt must also be reconciled
	// when resuming after the successful repair receipt already committed.
	procedure := NonTransactionalProcedure{MigrationID: latest.ID, SHA256: latest.SHA256,
		Inspect: func(context.Context, *sql.Conn) (bool, error) { return true, nil },
		Resume:  func(context.Context, *sql.Conn, []byte) error { t.Fatal("committed SQL replayed"); return nil },
	}
	RegisterNonTransactionalProcedure(procedure)
	t.Cleanup(func() { delete(nonTransactionalProcedures, latest.ID) })
	if _, err := driver.conn.ExecContext(ctx, "UPDATE migration_attempts SET status='needs_repair' WHERE id=$1", driver.attempt); err != nil {
		t.Fatal(err)
	}
	if err := driver.postgres.SetVersion(int(latest.ID), true); err != nil {
		t.Fatal(err)
	}
	if err := RepairNonTransactionalMigration(connection); err != nil {
		t.Fatalf("commit-before-clean repair: %v", err)
	}
	if err := verifyMigrationReceipts(driver, catalog, int(latest.ID)); err != nil {
		t.Fatal(err)
	}
}

// A skipped-version upgrade must run each release's data transformation right
// after its schema migration, before later migrations that may depend on it.
func TestDataMigrationsRunBetweenSchemaMigrations(t *testing.T) {
	connection := testdatabase.IsolatedURL(t)
	withFixtureMigrations(t, `ALTER TABLE schema_compatibility_states ADD COLUMN fixture_probe text;`)
	catalog, err := EmbeddedMigrationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	required := catalog[len(catalog)-2].ID
	previous := releaseDataMigrations
	t.Cleanup(func() { releaseDataMigrations = previous })
	var observed int64
	RegisterDataMigration(DataMigrationDefinition{ID: "ordering_probe", RequiredSchema: required,
		Batch: func(ctx context.Context, tx *gorm.DB, _ models.JSONMap) (models.JSONMap, int64, bool, error) {
			err := tx.Raw("SELECT version FROM schema_migrations").Scan(&observed).Error
			return models.JSONMap{"done": true}, 1, true, err
		}})
	if err := RunMigrations(connection); err != nil {
		t.Fatal(err)
	}
	if observed != required {
		t.Fatalf("data migration ran at schema %d, want %d", observed, required)
	}
}
