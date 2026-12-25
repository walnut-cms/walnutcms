package database

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DataMigrationBatch must perform only database writes through tx. Its writes
// and returned checkpoint commit together. A caller can retry after any crash
// without reprocessing a committed batch or skipping an uncommitted one.
type DataMigrationBatch func(ctx context.Context, tx *gorm.DB, checkpoint models.JSONMap) (next models.JSONMap, processed int64, complete bool, err error)

// DataMigrationDefinition is a release data transformation. It runs right
// after migration RequiredSchema is applied and before any later migration.
// Its ID is immutable: once applied it never runs again, so a changed
// transformation needs a new ID.
type DataMigrationDefinition struct {
	RequiredSchema int64
	ID             string
	Batch          DataMigrationBatch
}

// RunDataMigration serializes batches by locking one progress row. A failed
// batch rolls back both its data writes and its checkpoint. The same immutable
// definition can then resume from the last committed checkpoint.
func RunDataMigration(ctx context.Context, db *gorm.DB, definition DataMigrationDefinition) error {
	if db == nil || ctx == nil || definition.ID == "" || len(definition.ID) > 128 || definition.Batch == nil {
		return errors.New("data migration needs a database, context, ID, and batch handler")
	}
	seed := models.DataMigrationProgress{ID: definition.ID, Status: "running", Checkpoint: models.JSONMap{}}
	if err := db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&seed).Error; err != nil {
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		complete := false
		batchFailed := false
		err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("SET LOCAL synchronous_commit = on").Error; err != nil {
				return err
			}
			var progress models.DataMigrationProgress
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&progress, "id = ?", definition.ID).Error; err != nil {
				return err
			}
			if progress.Status == "applied" {
				complete = true
				return nil
			}
			if progress.Status != "running" && progress.Status != "failed" {
				return fmt.Errorf("data migration %s requires repair from state %s", definition.ID, progress.Status)
			}
			checkpoint := progress.Checkpoint
			if checkpoint == nil {
				checkpoint = models.JSONMap{}
			}
			before, err := json.Marshal(checkpoint)
			if err != nil {
				return fmt.Errorf("encode data migration checkpoint: %w", err)
			}
			next, processed, done, err := definition.Batch(ctx, tx, checkpoint)
			if err != nil {
				batchFailed = true
				return err
			}
			if next == nil {
				next = models.JSONMap{}
			}
			after, err := json.Marshal(next)
			if err != nil {
				return fmt.Errorf("encode next data migration checkpoint: %w", err)
			}
			if processed < 0 || (!done && processed == 0 && bytes.Equal(before, after)) {
				return fmt.Errorf("data migration %s batch made no valid progress", definition.ID)
			}
			status := "running"
			if done {
				status = "applied"
			}
			if err := tx.Model(&models.DataMigrationProgress{}).Where("id = ?", definition.ID).
				Updates(map[string]interface{}{
					"checkpoint": next, "processed_rows": progress.ProcessedRows + processed,
					"status": status, "updated_at": time.Now().UTC(),
				}).Error; err != nil {
				return err
			}
			if done {
				result := tx.Exec(`UPDATE schema_compatibility_states
					SET generation = generation + 1, updated_at = now() WHERE id = 'global'`)
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
					return errors.New("database compatibility state is missing")
				}
			}
			complete = done
			return nil
		})
		if err != nil {
			if batchFailed {
				failureCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				markErr := db.WithContext(failureCtx).Model(&models.DataMigrationProgress{}).
					Where("id = ? AND status = 'running'", definition.ID).
					Updates(map[string]interface{}{"status": "failed", "updated_at": time.Now().UTC()}).Error
				cancel()
				if markErr != nil {
					return errors.Join(err, fmt.Errorf("record failed data migration %s: %w", definition.ID, markErr))
				}
			}
			return err
		}
		if complete {
			return nil
		}
	}
}

// Release transformations are compiled into the migration runner. Their IDs
// also appear in the release's compatibility metadata.
var releaseDataMigrations []DataMigrationDefinition

func RegisterDataMigration(definition DataMigrationDefinition) {
	if definition.ID == "" || len(definition.ID) > 128 || definition.RequiredSchema <= 0 || definition.Batch == nil {
		panic("invalid release data migration")
	}
	for _, existing := range releaseDataMigrations {
		if existing.ID == definition.ID {
			panic("duplicate release data migration")
		}
	}
	releaseDataMigrations = append(releaseDataMigrations, definition)
}

// orderedReleaseDataMigrations returns registered transformations in the
// order they run: by required schema migration, then by ID.
func orderedReleaseDataMigrations(catalog []MigrationDefinition) ([]DataMigrationDefinition, error) {
	known := make(map[int64]bool, len(catalog))
	for _, definition := range catalog {
		known[definition.ID] = true
	}
	jobs := append([]DataMigrationDefinition{}, releaseDataMigrations...)
	for _, job := range jobs {
		if !known[job.RequiredSchema] {
			return nil, fmt.Errorf("data migration %s requires unknown schema migration %d", job.ID, job.RequiredSchema)
		}
	}
	sort.SliceStable(jobs, func(i, j int) bool {
		if jobs[i].RequiredSchema != jobs[j].RequiredSchema {
			return jobs[i].RequiredSchema < jobs[j].RequiredSchema
		}
		return jobs[i].ID < jobs[j].ID
	})
	return jobs, nil
}

// dataMigrationRunner runs registered transformations as the schema advances.
// It opens its database connection only when a transformation is due.
type dataMigrationRunner struct {
	databaseURL string
	jobs        []DataMigrationDefinition
	next        int
	db          *gorm.DB
}

func newDataMigrationRunner(databaseURL string, catalog []MigrationDefinition) (*dataMigrationRunner, error) {
	jobs, err := orderedReleaseDataMigrations(catalog)
	if err != nil {
		return nil, err
	}
	return &dataMigrationRunner{databaseURL: databaseURL, jobs: jobs}, nil
}

// RunThrough runs every transformation whose required migration is at or
// below schema, in order. Applied transformations return immediately.
func (r *dataMigrationRunner) RunThrough(ctx context.Context, schema int64) error {
	for r.next < len(r.jobs) && r.jobs[r.next].RequiredSchema <= schema {
		if r.db == nil {
			db, err := OpenWithPool(ctx, r.databaseURL, 2, 1, time.Minute, time.Minute)
			if err != nil {
				return err
			}
			r.db = db
		}
		if err := RunDataMigration(ctx, r.db, r.jobs[r.next]); err != nil {
			return err
		}
		r.next++
	}
	return nil
}

func (r *dataMigrationRunner) Close() error {
	if r.db == nil {
		return nil
	}
	pool, err := r.db.DB()
	if err != nil {
		return err
	}
	return pool.Close()
}
