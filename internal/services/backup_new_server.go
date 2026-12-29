package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/restic"
)

// carriedNewServer marks a database that a new server is restoring into, and
// describes the backup it came from. Like the other carryover tables it
// outlives pg_restore, so even a restore interrupted right after the database
// was replaced ends with the copy paused.
const carriedNewServer = "restore_carryover_new_server"

var (
	// ErrNewServerInUse protects an instance that already has content.
	ErrNewServerInUse = errors.New("this server already has users; restoring a backup onto a new server needs an empty database. To go back to an earlier backup of this server, use Settings > Backups")
	// ErrNotPaused means there is nothing to activate.
	ErrNotPaused = errors.New("this server is already active")
)

// ListStoredBackups reads the backups in a repository without using the
// database, newest first.
func ListStoredBackups(ctx context.Context, repository restic.Repository) ([]models.BackupRun, error) {
	if err := repository.Open(ctx); err != nil {
		return nil, err
	}
	snapshots, err := repository.Snapshots(ctx, backupSnapshotTag)
	if err != nil {
		return nil, err
	}
	var runs []models.BackupRun
	for _, snapshot := range snapshots {
		if run, ok := backupRunFromSnapshot(snapshot); ok {
			runs = append(runs, run)
		}
	}
	slices.SortFunc(runs, func(a, b models.BackupRun) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return runs, nil
}

// RestoreOntoNewServer loads a stored backup into an empty instance and leaves
// it paused until ActivateInstance. progress receives a description of each
// step.
func (c *BackupCoordinator) RestoreOntoNewServer(ctx context.Context, repository restic.Repository, backup models.BackupRun, progress func(string)) error {
	if err := ensureNewServer(database.GetDB()); err != nil {
		return err
	}
	if err := checkBackupTools(ctx, "pg_restore"); err != nil {
		return err
	}
	schemaVersion, err := c.currentSchemaVersion()
	if err != nil {
		return err
	}
	if backup.SchemaVersion > schemaVersion {
		return ErrBackupSchemaNewer
	}
	heldCtx, release, err := holdBackupRepositories(ctx, database.GetDB(), 0)
	if err != nil {
		return err
	}
	defer release()

	progress("Downloading the backup")
	lastPercent := -1
	prepared, err := downloadBackup(heldCtx, repository, backup.SnapshotID, func(percent int) {
		if percent/10 != lastPercent/10 {
			lastPercent = percent
			progress(fmt.Sprintf("Downloading: %d%%", percent))
		}
	})
	if err != nil {
		return err
	}
	defer prepared.Cleanup()

	progress("Restoring the database")
	return c.replaceDatabase(heldCtx, databaseReplacement{
		owner:    backup.ID,
		dumpPath: prepared.dumpPath,
		beforeReplace: func(db *gorm.DB) error {
			// Checked again now that nothing else can write.
			if err := ensureNewServer(db); err != nil {
				return err
			}
			encoded, err := json.Marshal(backup)
			if err != nil {
				return err
			}
			return db.Transaction(func(tx *gorm.DB) error {
				if err := tx.Exec("DROP TABLE IF EXISTS public." + carriedNewServer).Error; err != nil {
					return err
				}
				if err := tx.Exec("CREATE TABLE public." + carriedNewServer + " (backup text NOT NULL)").Error; err != nil {
					return err
				}
				return tx.Exec("INSERT INTO public."+carriedNewServer+" (backup) VALUES (?)", string(encoded)).Error
			})
		},
	})
}

func ensureNewServer(db *gorm.DB) error {
	var users int64
	if err := db.Model(&models.User{}).Count(&users).Error; err != nil {
		return err
	}
	if users > 0 {
		return ErrNewServerInUse
	}
	return nil
}

// applyNewServerRestore finishes a restore onto a new server. Until someone
// activates it, the copy must not repeat or undo anything the original server
// did or still does.
func applyNewServerRestore(db *gorm.DB) error {
	var present bool
	if err := db.Raw("SELECT to_regclass(?) IS NOT NULL", "public."+carriedNewServer).Scan(&present).Error; err != nil || !present {
		return err
	}
	paused := false
	err := db.Transaction(func(tx *gorm.DB) error {
		// An empty instance means pg_restore rolled back.
		err := ensureNewServer(tx)
		if err == nil {
			return tx.Exec("DROP TABLE public." + carriedNewServer).Error
		}
		if !errors.Is(err, ErrNewServerInUse) {
			return err
		}
		var encoded string
		if err := tx.Raw("SELECT backup FROM public." + carriedNewServer + " LIMIT 1").Scan(&encoded).Error; err != nil {
			return err
		}
		var backup models.BackupRun
		if err := json.Unmarshal([]byte(encoded), &backup); err != nil {
			return fmt.Errorf("read the restored backup's details: %w", err)
		}

		now := time.Now().UTC()
		state := models.InstanceState{ID: instanceStateID, BackgroundPausedAt: &now, UpdatedAt: now}
		if err := tx.Where("id = ?", instanceStateID).
			Assign(map[string]interface{}{"background_paused_at": now}).FirstOrCreate(&state).Error; err != nil {
			return fmt.Errorf("pause the restored copy: %w", err)
		}
		if err := QuarantineRestoredEffects(tx, "restore:"+backup.ID); err != nil {
			return err
		}
		for _, lane := range emailLanes {
			if err := tx.Table(lane.table).
				Where("status IN ?", []string{models.EmailOutboxStatusPending, models.EmailOutboxStatusSending}).
				Updates(map[string]interface{}{
					"status": models.EmailOutboxStatusFailed, "body": "", "finished_at": now, "updated_at": now,
					"last_error": "not sent by a copy restored from a backup", "locked_by": "", "locked_until": nil,
				}).Error; err != nil {
				return fmt.Errorf("cancel queued email: %w", err)
			}
		}
		// Access revoked after the backup was made would be valid again here.
		if err := tx.Model(&models.UserSession{}).Where("revoked_at IS NULL").Updates(revokedSessionUpdates(now)).Error; err != nil {
			return fmt.Errorf("end sessions: %w", err)
		}
		if err := tx.Model(&models.AgentGrant{}).Where("revoked_at IS NULL").
			Updates(map[string]interface{}{"revoked_at": now, "revoked_reason": "ended when a backup was restored onto a new server"}).Error; err != nil {
			return fmt.Errorf("end app connections: %w", err)
		}
		if err := settleCopiedBackups(tx, backup, now); err != nil {
			return fmt.Errorf("settle backup history: %w", err)
		}
		paused = true
		return tx.Exec("DROP TABLE public." + carriedNewServer).Error
	})
	if err == nil && paused {
		// Other processes read the flag when maintenance ends.
		instancePaused.Store(true)
	}
	return err
}

// settleCopiedBackups turns backups off, because two servers must not share one
// repository, and completes the history. The copied database was saved while
// its own backup was still running.
func settleCopiedBackups(tx *gorm.DB, backup models.BackupRun, now time.Time) error {
	if err := tx.Model(&models.Plugin{}).Where("id = ?", plugins.BackupPluginID).Updates(map[string]interface{}{
		"enabled": false, "disabled_at": now,
		"runtime_state": string(models.PluginRuntimeStateDisabled), "health_status": string(models.PluginHealthInactive),
	}).Error; err != nil {
		return err
	}
	if err := tx.Model(&models.BackupRepository{}).Where("TRUE").
		Updates(map[string]interface{}{"lock_host": "", "prune_requested_at": nil}).Error; err != nil {
		return err
	}
	if err := tx.Model(&models.BackupRun{}).Where("id = ?", backup.ID).Updates(map[string]interface{}{
		"status": models.BackupStatusSucceeded, "snapshot_id": backup.SnapshotID, "completed_at": backup.CompletedAt,
		"phase": "", "progress_percent": 100, "locked_by": "", "locked_until": nil, "protected": false,
		"total_size_bytes": backup.TotalSizeBytes, "stored_size_bytes": backup.StoredSizeBytes,
		"database_size_bytes": backup.DatabaseSizeBytes, "site_count": backup.SiteCount, "asset_count": backup.AssetCount,
		"missing_file_count": backup.MissingFileCount, "schema_version": backup.SchemaVersion,
	}).Error; err != nil {
		return err
	}
	return failInterruptedRuns(tx, now)
}

// QuarantineRestoredEffects stops a restored copy from repeating work that the
// original instance had queued: webhook deliveries, plugin jobs, and file
// deletions. They stay visible for review but never run on their own.
func QuarantineRestoredEffects(tx *gorm.DB, owner string) error {
	retainedUntil := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := tx.Model(&models.PluginJob{}).Where("status IN ?", models.PluginJobActiveStatuses).
		Updates(map[string]any{"status": string(models.PluginJobStatusCanceled), "message": "Recovery timeline: payload retained for explicit reconciliation"}).Error; err != nil {
		return fmt.Errorf("cancel plugin jobs: %w", err)
	}
	if err := tx.Model(&models.WebhookOutboxEvent{}).Where("dispatched_at IS NULL").
		Updates(map[string]any{"locked_by": owner, "locked_until": retainedUntil}).Error; err != nil {
		return fmt.Errorf("hold webhook events: %w", err)
	}
	if err := tx.Model(&models.WebhookDelivery{}).Where("status IN ?", []string{"pending", "processing"}).
		Updates(map[string]any{
			"status": "canceled", "retention_until": retainedUntil, "last_error_code": "recovery_quarantine",
			"last_error_message": "Reconcile external effects before explicit replay",
		}).Error; err != nil {
		return fmt.Errorf("cancel webhook deliveries: %w", err)
	}
	for _, model := range []any{&models.Asset{}, &models.AssetVariant{}} {
		if err := tx.Model(model).Where("deletion_pending = TRUE").
			Update("deletion_last_error", RecoveryDeletionQuarantine).Error; err != nil {
			return fmt.Errorf("hold file deletions: %w", err)
		}
	}
	return nil
}

// ActivateInstance lets a restored copy start its background work. Whoever
// activates it has made sure the original server is no longer in use.
func ActivateInstance(db *gorm.DB) error {
	err := db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.InstanceState{}).
			Where("id = ? AND background_paused_at IS NOT NULL", instanceStateID).
			Updates(map[string]interface{}{"background_paused_at": nil, "updated_at": time.Now().UTC()})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrNotPaused
		}
		return NotifyMaintenanceChanged(tx)
	})
	if err == nil {
		instancePaused.Store(false)
	}
	return err
}
