package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
	"gorm.io/gorm"
)

func TestDataMigrationResumesAtCommittedBatch(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)
	const id = "test_checkpoint_atomicity"
	var originalGeneration int64
	if err := env.DB.Raw("SELECT generation FROM schema_compatibility_states WHERE id = 'global'").Scan(&originalGeneration).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = env.DB.Exec("DELETE FROM data_migration_progress WHERE id = ?", id).Error
		_ = env.DB.Exec("UPDATE schema_compatibility_states SET generation = ? WHERE id = 'global'", originalGeneration).Error
	})
	interruptSecondBatch := true
	definition := database.DataMigrationDefinition{
		ID: id,
		Batch: func(_ context.Context, tx *gorm.DB, checkpoint models.JSONMap) (models.JSONMap, int64, bool, error) {
			step, _ := checkpoint["step"].(float64)
			if err := tx.Exec("UPDATE schema_compatibility_states SET generation = generation + 1 WHERE id = 'global'").Error; err != nil {
				return nil, 0, false, err
			}
			if step == 1 && interruptSecondBatch {
				return nil, 0, false, errors.New("simulated crash after an uncommitted write")
			}
			return models.JSONMap{"step": step + 1}, 1, step == 1, nil
		},
	}
	if err := database.RunDataMigration(context.Background(), env.DB, definition); err == nil {
		t.Fatal("interrupted batch unexpectedly completed")
	}
	var progress models.DataMigrationProgress
	if err := env.DB.First(&progress, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if progress.ProcessedRows != 1 || progress.Status != "failed" || progress.Checkpoint["step"] != float64(1) {
		t.Fatalf("last committed checkpoint was not preserved: %+v", progress)
	}
	var generation int64
	if err := env.DB.Raw("SELECT generation FROM schema_compatibility_states WHERE id = 'global'").Scan(&generation).Error; err != nil {
		t.Fatal(err)
	}
	if generation != originalGeneration+1 {
		t.Fatalf("uncommitted batch write survived: generation = %d", generation)
	}
	interruptSecondBatch = false
	if err := database.RunDataMigration(context.Background(), env.DB, definition); err != nil {
		t.Fatalf("resume data migration: %v", err)
	}
	if err := env.DB.First(&progress, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if progress.ProcessedRows != 2 || progress.Status != "applied" || progress.Checkpoint["step"] != float64(2) {
		t.Fatalf("resumed migration did not complete once: %+v", progress)
	}
	if err := database.RunDataMigration(context.Background(), env.DB, definition); err != nil {
		t.Fatalf("completed migration should be idempotent: %v", err)
	}
	if err := env.DB.Raw("SELECT generation FROM schema_compatibility_states WHERE id = 'global'").Scan(&generation).Error; err != nil {
		t.Fatal(err)
	}
	if generation != originalGeneration+3 {
		t.Fatalf("completed migration replayed a batch: generation = %d", generation)
	}
}
