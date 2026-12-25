package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/coordination"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/observability"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/restic"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

func (c *BackupCoordinator) executeRestore(
	ctx context.Context,
	restoreRunID string,
	backupRun *models.BackupRun,
	userID string,
	releaseWork func(),
) {
	if err := c.runRestore(ctx, restoreRunID, backupRun, userID, releaseWork); err != nil {
		c.failRestore(restoreRunID, err)
		return
	}
	// Initialization already completed the run if the restore replaced its row.
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		return completeRestoreRun(tx, restoreRunID, time.Now().UTC())
	}); err != nil {
		slog.Error("Failed to record completed restore", "restore_id", restoreRunID, "error", err)
	}
	observability.Default.BackupRuns.WithLabelValues("restore_succeeded").Inc()
}

func (c *BackupCoordinator) runRestore(
	ctx context.Context,
	restoreRunID string,
	backupRun *models.BackupRun,
	userID string,
	releaseWork func(),
) error {
	// The safety backup goes to the current destination, which may differ from
	// the one that holds backupRun.
	current, err := c.currentRepository()
	if err != nil {
		return err
	}
	if err := checkBackupTools(ctx, "pg_dump", "pg_restore"); err != nil {
		return err
	}
	repository, err := openBackupRepository(ctx, backupRun.Repository)
	if err != nil {
		return fmt.Errorf("open the backup repository: %w", err)
	}
	// Download while the API still serves requests, so an unusable backup
	// causes no downtime.
	prepared, err := downloadBackup(ctx, repository, backupRun.SnapshotID,
		jobProgress(&models.RestoreRun{}, restoreRunID, models.RestorePhaseDownload))
	if err != nil {
		return err
	}
	defer prepared.Cleanup()
	if err := database.GetDB().Model(&models.RestoreRun{}).Where("id = ?", restoreRunID).
		Updates(map[string]interface{}{"phase": models.RestorePhaseApply, "progress_percent": 0}).Error; err != nil {
		return err
	}

	return c.replaceDatabase(ctx, databaseReplacement{
		owner:       restoreRunID,
		dumpPath:    prepared.dumpPath,
		releaseWork: releaseWork,
		// Take the safety backup only now that every write has stopped. Anything
		// saved after it would be in neither the restored database nor the backup.
		whenStopped: func(ctx context.Context) error {
			if err := c.createSafetyBackup(ctx, restoreRunID, userID, current); err != nil {
				return fmt.Errorf("safety backup: %w", err)
			}
			return nil
		},
		beforeReplace: func(db *gorm.DB) error {
			if err := captureRestoreCarryover(db); err != nil {
				return fmt.Errorf("keep current state across the restore: %w", err)
			}
			return nil
		},
	})
}

// databaseReplacement describes one replacement of the whole database. The
// hooks are optional.
type databaseReplacement struct {
	// owner identifies the restore in maintenance and recovery state.
	owner    string
	dumpPath string
	// releaseWork gives up this process's share of running work.
	releaseWork func()
	// whenStopped runs after every other process has stopped its work.
	whenStopped   func(context.Context) error
	beforeReplace func(*gorm.DB) error
}

// replaceDatabase stops the instance, loads a dump over its database, brings
// the schema up to date, and reopens the instance.
func (c *BackupCoordinator) replaceDatabase(ctx context.Context, replacement databaseReplacement) error {
	appConfig := GetConfig()
	if appConfig == nil || appConfig.DatabaseURL == "" {
		return fmt.Errorf("database configuration unavailable")
	}
	// Restore coordination needs one pinned maintenance lease, one exclusive
	// process-work barrier, one startup-initialization lock, and one connection
	// for lease renewal/state writes.
	maintenanceDB, err := database.OpenWithPool(
		ctx,
		appConfig.DatabaseURL,
		4,
		4,
		appConfig.DBConnMaxLifetime,
		appConfig.DBConnMaxIdleTime,
	)
	if err != nil {
		return fmt.Errorf("open maintenance database connection: %w", err)
	}
	maintenanceSQLDB, err := maintenanceDB.DB()
	if err != nil {
		return fmt.Errorf("open maintenance database pool: %w", err)
	}
	defer maintenanceSQLDB.Close()

	maintenanceCtx, releaseMaintenance, err := HoldMaintenanceLease(ctx, maintenanceDB, "restore:"+replacement.owner, "database restore in progress")
	if err != nil {
		return err
	}
	defer releaseMaintenance()
	// The restore owns the exclusive maintenance lease now, so no migration or
	// competing restore can begin. Release this worker's shared work admission
	// before waiting for every process (including this one) to drain.
	if replacement.releaseWork != nil {
		replacement.releaseWork()
	}

	releaseTraffic, err := HoldRestoreTrafficBarrier(maintenanceCtx, maintenanceDB)
	if err != nil {
		return fmt.Errorf("wait for process work drain: %w", err)
	}
	defer releaseTraffic()

	if replacement.whenStopped != nil {
		if err := replacement.whenStopped(maintenanceCtx); err != nil {
			return err
		}
	}

	return coordination.WithAdvisoryLock(
		maintenanceDB,
		coordination.StartupInitializationLock,
		func() error {
			recoveryOwner := "restore-recovery:" + replacement.owner
			recoveryReason := "database restore committed or was interrupted; post-restore initialization is required"
			if replacement.beforeReplace != nil {
				if err := replacement.beforeReplace(maintenanceDB); err != nil {
					return err
				}
			}
			if err := BlockMaintenanceForRecovery(maintenanceDB, recoveryOwner, recoveryReason); err != nil {
				return fmt.Errorf("persist pre-restore recovery state: %w", err)
			}

			// Hold the migration advisory lock across pg_restore and schema
			// upgrade so an undrained `walnutcms migrate` cannot race the
			// replaceable schema.
			restoreErr := database.WithMigrationLock(func() error {
				if err := c.restoreDatabase(maintenanceCtx, replacement.owner, replacement.dumpPath); err != nil {
					return err
				}
				// A custom dump may still contain restore_recovery_states and
				// overwrite the pre-restore marker. Re-assert it before any
				// post-restore work can clear maintenance.
				if err := BlockMaintenanceForRecovery(maintenanceDB, recoveryOwner, recoveryReason); err != nil {
					return fmt.Errorf("persist post-restore recovery state: %w", err)
				}
				return database.RunMigrations(appConfig.DatabaseURL)
			})
			if restoreErr != nil {
				// pg_restore is transactional, so most command failures leave the
				// current database intact. Re-run guarded initialization before
				// clearing the marker. An incompatible/dirty schema remains blocked.
				recoveryErr := database.CheckSchemaVersion()
				if recoveryErr == nil {
					recoveryErr = c.runSharedInitializationWithLockHeld()
				}
				if recoveryErr != nil {
					blockErr := BlockMaintenanceForRecovery(
						maintenanceDB,
						recoveryOwner,
						"database restore failed and recovery initialization did not complete",
					)
					return errors.Join(restoreErr, fmt.Errorf("recover failed restore: %w", recoveryErr), blockErr)
				}
				return restoreErr
			}

			if err := BlockMaintenanceForRecovery(maintenanceDB, recoveryOwner, recoveryReason); err != nil {
				return fmt.Errorf("persist post-migration recovery state: %w", err)
			}

			if err := c.runSharedInitializationWithLockHeld(); err != nil {
				initializationErr := fmt.Errorf("post-restore shared initialization: %w", err)
				blockErr := BlockMaintenanceForRecovery(
					maintenanceDB,
					recoveryOwner,
					"post-restore initialization failed; restart after correcting the initialization error",
				)
				return errors.Join(initializationErr, blockErr)
			}
			return nil
		},
	)
}

// createSafetyBackup backs up the database a restore is about to replace.
func (c *BackupCoordinator) createSafetyBackup(ctx context.Context, restoreRunID, userID string, repository *models.BackupRepository) error {
	run, err := c.createBackupRunWithDB(database.GetDB(), models.BackupTriggerPreRestore, userID, repository, true)
	if err != nil {
		return err
	}
	if err := database.GetDB().Model(&models.RestoreRun{}).
		Where("id = ?", restoreRunID).
		Update("pre_restore_backup_id", run.ID).Error; err != nil {
		c.failBackup(run.ID, err)
		return err
	}
	return c.executeBackup(ctx, run.ID)
}

// preparedRestore is a downloaded backup. Its files are already in place; the
// database dump waits in a private directory.
type preparedRestore struct {
	tempDir  string
	dumpPath string
	metadata backupMetadata
}

func (p *preparedRestore) Cleanup() {
	if p != nil && p.tempDir != "" {
		_ = os.RemoveAll(p.tempDir)
	}
}

// downloadBackup fetches the database dump of a snapshot and puts its media and
// plugin files where this server keeps them. Stored files never change and
// have unique names, so adding the ones that are missing is safe while the
// current database is still in use.
func downloadBackup(ctx context.Context, repository restic.Repository, snapshotID string, progress func(int)) (*preparedRestore, error) {
	tempDir, err := os.MkdirTemp("", "cms-restore-*")
	if err != nil {
		return nil, err
	}
	prepared := &preparedRestore{tempDir: tempDir, dumpPath: filepath.Join(tempDir, backupDatabaseFile)}
	succeeded := false
	defer func() {
		if !succeeded {
			prepared.Cleanup()
		}
	}()

	if err := restoreDirectory(ctx, repository, snapshotID, "/"+backupStageDir, tempDir, progress); err != nil {
		return nil, fmt.Errorf("download the database: %w", err)
	}
	encoded, err := os.ReadFile(filepath.Join(tempDir, backupMetadataFile))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidBackupData, err)
	}
	if err := json.Unmarshal(encoded, &prepared.metadata); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidBackupData, err)
	}
	if prepared.metadata.FormatVersion > backupFormatVersion {
		return nil, ErrBackupSchemaNewer
	}
	if info, err := os.Stat(prepared.dumpPath); err != nil || info.Size() == 0 {
		return nil, fmt.Errorf("%w: it has no database", ErrInvalidBackupData)
	}

	if path := prepared.metadata.MediaPath; path != "" {
		directory := storage.LocalDirectory()
		if directory == "" {
			return nil, errors.New("this backup contains files from local storage; set LOCAL_STORAGE_DIR on this server before restoring it")
		}
		if err := restoreDirectory(ctx, repository, snapshotID, path, directory, progress); err != nil {
			return nil, fmt.Errorf("restore local media: %w", err)
		}
	}
	if path := prepared.metadata.PluginsPath; path != "" {
		directory, err := plugins.Get().PackageDirectory()
		if err != nil {
			return nil, err
		}
		if err := restoreDirectory(ctx, repository, snapshotID, path, directory, progress); err != nil {
			return nil, fmt.Errorf("restore plugin packages: %w", err)
		}
	}
	succeeded = true
	return prepared, nil
}

// restoreDirectory adds the files of one snapshot directory to target, after
// checking that they fit.
func restoreDirectory(ctx context.Context, repository restic.Repository, snapshotID, directory, target string, progress func(int)) error {
	if err := os.MkdirAll(target, 0o750); err != nil {
		return err
	}
	size, err := repository.RestoreSize(ctx, snapshotID, directory, target)
	if err != nil || size == 0 {
		return err
	}
	if err := ensureWorkSpace(target, size); err != nil {
		return err
	}
	return repository.Restore(ctx, snapshotID, directory, target, progress)
}

func (c *BackupCoordinator) failRestore(restoreRunID string, err error) {
	observability.Default.BackupRuns.WithLabelValues("restore_failed").Inc()
	slog.Error("Restore failed", "restore_id", restoreRunID, "error", err)
	// A run already recorded as succeeded did replace the database, so it keeps
	// that status and its protected safety backup.
	result := database.GetDB().Model(&models.RestoreRun{}).
		Where("id = ? AND status <> ?", restoreRunID, models.RestoreStatusSucceeded).
		Updates(map[string]interface{}{
			"status":        models.RestoreStatusFailed,
			"error_message": err.Error(),
			"completed_at":  time.Now().UTC(),
			"phase":         "",
			"locked_by":     "",
			"locked_until":  nil,
		})
	if result.Error != nil || result.RowsAffected == 0 {
		return
	}
	// Nothing was restored, so its safety backup is an ordinary backup.
	_ = database.GetDB().Model(&models.BackupRun{}).
		Where("id = (SELECT pre_restore_backup_id FROM restore_runs WHERE id = ?)", restoreRunID).
		Update("protected", false).Error
}

func (c *BackupCoordinator) restoreDatabase(ctx context.Context, restoreRunID, dumpPath string) error {
	cfg := GetConfig()
	if cfg == nil || cfg.DatabaseURL == "" {
		return fmt.Errorf("database configuration unavailable")
	}

	conn, restorePassword := pgConnWithoutPassword(cfg.DatabaseURL)
	defer restorePassword()
	sessionName := "walnutcms-restore-" + restoreRunID
	conn, err := withApplicationName(conn, sessionName)
	if err != nil {
		return err
	}

	stopWatching := cancelBlockedSession(ctx, database.GetDB(), sessionName, databaseLockWaitTimeout)
	restoreOutput, err := backupOutputFactory(ctx, "pg_restore",
		"--dbname", conn,
		"--clean",
		"--if-exists",
		"--single-transaction",
		"--no-owner",
		"--no-privileges",
		dumpPath,
	)
	blocker := stopWatching()
	if err != nil {
		if blocker != "" {
			return fmt.Errorf("restore canceled after waiting %s for a lock held by %s; close that connection and try again", databaseLockWaitTimeout, blocker)
		}
		if output := strings.TrimSpace(string(restoreOutput)); output != "" {
			return fmt.Errorf("pg_restore failed: %s", output)
		}
		return fmt.Errorf("pg_restore failed: %w", err)
	}

	// Keep the application pool open across the schema replacement. PostgreSQL
	// sessions remain valid, and the pool contains the pinned worker-leadership
	// connection that owns this restore outside the restored schema. Schema
	// migrations run under WithMigrationLock in the caller so undrained migrate
	// commands cannot race this replacement.
	return nil
}

// withApplicationName labels a tool's database session so it can be found in
// pg_stat_activity.
func withApplicationName(databaseURL, name string) (string, error) {
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		return "", fmt.Errorf("parse database URL: %w", err)
	}
	query := parsed.Query()
	query.Set("application_name", name)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

// cancelBlockedSession cancels the named session's statement once it has waited
// timeout for a lock. pg_restore resets lock_timeout itself, and killing the
// client would leave its server session queued with the locks it already holds,
// so the wait has to end on the server. The returned function stops watching
// and describes what held the lock, or returns "" if nothing was canceled.
func cancelBlockedSession(ctx context.Context, db *gorm.DB, name string, timeout time.Duration) func() string {
	watchCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	blocker := ""
	go func() {
		defer close(done)
		ticker := time.NewTicker(databaseLockPollInterval)
		defer ticker.Stop()
		var waitingSince time.Time
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
			}
			var waiting struct {
				PID     int `gorm:"column:pid"`
				Blocker string
			}
			if err := db.WithContext(watchCtx).Raw(`SELECT session.pid, COALESCE((
					SELECT string_agg(format('database session %s (%s)', holder.pid, COALESCE(NULLIF(holder.application_name, ''), 'unnamed')), ', ')
					FROM pg_stat_activity holder WHERE holder.pid = ANY(pg_blocking_pids(session.pid))
				), 'another database session') AS blocker
				FROM pg_stat_activity session
				WHERE session.datname = current_database() AND session.application_name = ? AND session.wait_event_type = 'Lock'
				LIMIT 1`, name).Scan(&waiting).Error; err != nil {
				if watchCtx.Err() == nil {
					slog.Warn("Failed to check whether a restore is waiting for a lock", "error", err)
				}
				continue
			}
			if waiting.PID == 0 {
				waitingSince = time.Time{}
				continue
			}
			if waitingSince.IsZero() {
				waitingSince = time.Now()
			}
			if time.Since(waitingSince) < timeout {
				continue
			}
			var canceled bool
			if err := db.WithContext(watchCtx).Raw("SELECT pg_cancel_backend(?)", waiting.PID).Scan(&canceled).Error; err == nil && canceled {
				blocker = waiting.Blocker
				return
			}
		}
	}()
	return func() string {
		cancel()
		<-done
		return blocker
	}
}

// ensureWorkSpace checks that path can take stagedBytes and still leave the
// server room to work.
func ensureWorkSpace(path string, stagedBytes int64) error {
	if stagedBytes < 0 || stagedBytes > math.MaxInt64-restoreMinimumReserveBytes {
		return ErrInvalidBackupData
	}
	reserve := stagedBytes / 10
	if reserve < restoreMinimumReserveBytes {
		reserve = restoreMinimumReserveBytes
	}
	if stagedBytes > math.MaxInt64-reserve {
		return ErrInvalidBackupData
	}
	required := stagedBytes + reserve
	available, err := availableDiskBytes(path)
	if err != nil {
		return fmt.Errorf("check free disk space: %w", err)
	}
	if available < required {
		return &RestoreStorageError{Path: path, Required: required, Available: available}
	}
	return nil
}
