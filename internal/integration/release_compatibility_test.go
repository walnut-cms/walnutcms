package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/releasecompat"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestTargetReleaseIsEvaluatedFromTheMigrationLedger(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)
	t.Cleanup(func() {
		_ = env.DB.Exec(`UPDATE schema_compatibility_states SET active_data_capabilities = '[]'::jsonb,
			rollback_floor_migration = 0 WHERE id = 'global'`).Error
	})
	current, err := database.ReleaseMetadata("v9.9.9", "test-source")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.CheckTargetRelease(env.DB, current); err != nil {
		t.Fatalf("the release that migrated the database was rejected: %v", err)
	}
	older := current
	older.SourceVersion, older.SourceBuildCommit = "v9.8.0", "test-target"
	older.Migrations = append([]releasecompat.Migration{}, current.Migrations[:len(current.Migrations)-1]...)
	older.MigrationHead = older.Migrations[len(older.Migrations)-1].ID
	if err := database.CheckTargetRelease(env.DB, older); err != nil {
		t.Fatalf("rollback across additive migrations was rejected: %v", err)
	}

	if err := env.DB.Exec("UPDATE schema_compatibility_states SET rollback_floor_migration = ? WHERE id = 'global'", current.MigrationHead).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.CheckTargetRelease(env.DB, older); err == nil || !strings.Contains(err.Error(), "cannot use") {
		t.Fatalf("rollback below the rollback floor was accepted: %v", err)
	}
	if err := database.CheckTargetRelease(env.DB, current); err != nil {
		t.Fatalf("the release at the rollback floor was rejected: %v", err)
	}
	if err := env.DB.Exec("UPDATE schema_compatibility_states SET rollback_floor_migration = 0 WHERE id = 'global'").Error; err != nil {
		t.Fatal(err)
	}

	if err := env.DB.Exec(`UPDATE schema_compatibility_states SET active_data_capabilities = '["rich_text_v2"]'::jsonb
		WHERE id = 'global'`).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.CheckTargetRelease(env.DB, older); err == nil {
		t.Fatal("rollback ignored an active data format the target cannot read")
	}
	older.ReadableDataCapabilities = []string{"rich_text_v2"}
	older.WritableDataCapabilities = []string{"rich_text_v2"}
	if err := database.CheckTargetRelease(env.DB, older); err != nil {
		t.Fatalf("a target that reads the active data format was rejected: %v", err)
	}
	if err := env.DB.Exec(`UPDATE schema_compatibility_states SET active_data_capabilities = '[]'::jsonb WHERE id = 'global'`).Error; err != nil {
		t.Fatal(err)
	}

	database.SetRuntimeReleaseIdentity("v9.9.9", "test-source")
	t.Cleanup(func() { database.SetRuntimeReleaseIdentity("dev", "unknown") })
	if err := database.CheckSchemaVersion(); err != nil {
		t.Fatalf("startup validation: %v", err)
	}
	if err := database.CheckRuntimeCompatibility(); err != nil {
		t.Fatalf("validated generation not ready: %v", err)
	}
	// Physical additions such as an operator's index or extension view do not
	// block startup; only the recorded migration ledger decides compatibility.
	if err := env.DB.Exec("CREATE INDEX IF NOT EXISTS operator_added_probe ON sites (created_at)").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = env.DB.Exec("DROP INDEX IF EXISTS operator_added_probe").Error })
	if err := database.CheckSchemaVersion(); err != nil {
		t.Fatalf("an operator-added index blocked startup: %v", err)
	}
	if err := env.DB.Exec("UPDATE schema_compatibility_states SET generation=generation+1 WHERE id='global'").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = env.DB.Exec("UPDATE schema_compatibility_states SET generation=generation-1 WHERE id='global'").Error
	})
	if err := database.CheckRuntimeCompatibility(); err == nil {
		t.Fatal("changed generation reused an older readiness approval")
	}
}

func TestDatabaseAheadAllowsOlderReleasesUntilTheControllerSelectsOne(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)
	database.SetRuntimeReleaseIdentity("v9.8.0", "test-target")
	t.Cleanup(func() { database.SetRuntimeReleaseIdentity("dev", "unknown") })
	catalog, err := database.EmbeddedMigrationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	actualHead := catalog[len(catalog)-1].ID
	newerHead := actualHead + 1
	if err := env.DB.Exec(`INSERT INTO migration_receipts
		(migration_id, sha256, runner_release, schema_contract) VALUES (?, ?, ?, ?)`,
		newerHead, strings.Repeat("a", 64), "v9.9.0", 1).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Exec("UPDATE schema_migrations SET version = ?", newerHead).Error; err != nil {
		t.Fatal(err)
	}
	var state struct {
		TimelineID string
		Generation int64
	}
	if err := env.DB.Raw("SELECT timeline_id, generation FROM schema_compatibility_states WHERE id = 'global'").Scan(&state).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = env.DB.Exec("UPDATE schema_migrations SET version = ?", actualHead).Error
		_ = env.DB.Exec("DELETE FROM migration_receipts WHERE migration_id = ?", newerHead).Error
		_ = env.DB.Exec(`UPDATE schema_compatibility_states SET controller_release_version = '',
			controller_build_commit = '', controller_operation_id = '', rollback_floor_migration = 0,
			generation = ? WHERE id = 'global'`, state.Generation).Error
	})
	if err := database.CheckSchemaVersion(); err != nil {
		t.Fatalf("an older release was blocked by an additive newer migration: %v", err)
	}
	if err := env.DB.Exec("UPDATE schema_compatibility_states SET rollback_floor_migration = ? WHERE id = 'global'", newerHead).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.CheckSchemaVersion(); err == nil {
		t.Fatal("an older release started below the rollback floor")
	}
	if err := env.DB.Exec("UPDATE schema_compatibility_states SET rollback_floor_migration = 0 WHERE id = 'global'").Error; err != nil {
		t.Fatal(err)
	}
	if err := database.ActivateControllerRelease(env.DB, state.TimelineID, state.Generation, "v9.9.0", "test-source", "test-operation"); err != nil {
		t.Fatal(err)
	}
	if err := database.CheckSchemaVersion(); err == nil {
		t.Fatal("a build other than the controller-selected one started")
	}
	// An upgrade run by hand takes over from the controller.
	if err := database.ReleaseControllerSelection(env.DB); err != nil {
		t.Fatal(err)
	}
	if err := database.CheckSchemaVersion(); err != nil {
		t.Fatalf("a release installed by hand was rejected: %v", err)
	}
	if err := database.ActivateControllerRelease(env.DB, state.TimelineID, state.Generation+2, "v9.8.0", "test-target", "test-rollback"); err != nil {
		t.Fatal(err)
	}
	// Reinstalling the selected release keeps it selected.
	if err := database.ReleaseControllerSelection(env.DB); err != nil {
		t.Fatal(err)
	}
	var selected string
	if err := env.DB.Raw("SELECT controller_operation_id FROM schema_compatibility_states WHERE id = 'global'").Scan(&selected).Error; err != nil || selected != "test-rollback" {
		t.Fatalf("selected operation = %q, %v", selected, err)
	}
	if err := database.ActivateControllerRelease(env.DB, state.TimelineID, state.Generation+2, "v9.8.0", "test-target", "duplicate"); err == nil {
		t.Fatal("stale controller generation changed activation")
	}
	if err := database.CheckSchemaVersion(); err != nil {
		t.Fatalf("the controller-selected older release was rejected: %v", err)
	}
}

func TestMigratingByHandTakesOverFromTheController(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)
	var state struct {
		TimelineID string
		Generation int64
	}
	if err := env.DB.Raw("SELECT timeline_id, generation FROM schema_compatibility_states WHERE id = 'global'").Scan(&state).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = env.DB.Exec(`UPDATE schema_compatibility_states SET controller_release_version = '',
			controller_build_commit = '', controller_operation_id = '', generation = ? WHERE id = 'global'`, state.Generation).Error
	})
	if err := database.ActivateControllerRelease(env.DB, state.TimelineID, state.Generation, "v9.9.0", "test-source", "test-operation"); err != nil {
		t.Fatal(err)
	}
	// Compose runs the ordinary migration on every start, so it changes nothing.
	if err := database.RunMigrationsLocked(); err != nil {
		t.Fatal(err)
	}
	if err := database.CheckSchemaVersion(); err == nil {
		t.Fatal("a build other than the controller-selected one started")
	}
	if err := services.RunMigrationsWithMaintenance(context.Background(), services.GetConfig()); err != nil {
		t.Fatal(err)
	}
	if err := database.CheckSchemaVersion(); err != nil {
		t.Fatalf("a release installed by hand was rejected: %v", err)
	}
}
