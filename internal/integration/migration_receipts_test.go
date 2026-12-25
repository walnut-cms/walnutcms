package integration

import (
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestMigrationReceiptsPermitOnlyProvenCursorRepair(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)
	catalog, err := database.EmbeddedMigrationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	latest := catalog[len(catalog)-1]
	var receipt struct {
		SHA256        string
		RunnerRelease string
	}
	if err := env.DB.Raw("SELECT sha256, runner_release FROM migration_receipts WHERE migration_id = ?", latest.ID).Scan(&receipt).Error; err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(receipt.SHA256) != latest.SHA256 {
		t.Fatalf("receipt digest = %q, want %q", receipt.SHA256, latest.SHA256)
	}
	databaseURL := services.GetConfig().DatabaseURL
	if err := database.RunMigrations(databaseURL); err != nil {
		t.Fatalf("re-running completed migration catalog: %v", err)
	}
	if err := env.DB.Exec("UPDATE schema_migrations SET dirty = true WHERE version = ?", latest.ID).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = env.DB.Exec("UPDATE schema_migrations SET dirty = false WHERE version = ?", latest.ID).Error
		_ = env.DB.Exec("UPDATE migration_receipts SET sha256 = ? WHERE migration_id = ?", latest.SHA256, latest.ID).Error
	})
	if err := database.RunMigrations(databaseURL); err == nil || !strings.Contains(err.Error(), "dirty") {
		t.Fatalf("dirty migration was accepted: %v", err)
	}
	if err := env.DB.Exec("UPDATE migration_receipts SET sha256 = ? WHERE migration_id = ?", strings.Repeat("0", 64), latest.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.CheckSchemaVersion(); err == nil {
		t.Fatal("application startup accepted a mismatched migration receipt")
	}
	if err := database.RepairCommittedMigrationCursor(databaseURL); err == nil {
		t.Fatal("cursor repair accepted a mismatched receipt")
	}
	if err := env.DB.Exec("UPDATE migration_receipts SET sha256 = ? WHERE migration_id = ?", latest.SHA256, latest.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.RepairCommittedMigrationCursor(databaseURL); err != nil {
		t.Fatalf("repair committed migration cursor: %v", err)
	}
	if err := database.RunMigrations(databaseURL); err != nil {
		t.Fatalf("migrate after receipt repair: %v", err)
	}
	if err := env.DB.Exec("UPDATE migration_receipts SET sha256 = ? WHERE migration_id = ?", strings.Repeat("0", 64), latest.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.CheckSchemaVersion(); err == nil {
		t.Fatal("application startup accepted a mismatched receipt with a clean cursor")
	}
	if err := env.DB.Exec("UPDATE migration_receipts SET sha256 = ? WHERE migration_id = ?", latest.SHA256, latest.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Exec(`INSERT INTO migration_attempts
		(id, migration_id, sha256, status, runner_release, operation_id)
		VALUES (gen_random_uuid(), ?, ?, 'needs_repair', 'test', '')`, latest.ID, latest.SHA256).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = env.DB.Exec("DELETE FROM migration_attempts WHERE runner_release = 'test' AND status = 'needs_repair'").Error
	})
	if err := database.CheckSchemaVersion(); err == nil {
		t.Fatal("application startup accepted an unresolved migration attempt")
	}
}
