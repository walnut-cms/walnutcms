package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/observability"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/restic"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

const (
	// Every snapshot has this directory, with the files named below, next to
	// the media and plugin directories it was made from.
	backupStageDir      = "stage"
	backupMetadataFile  = "metadata.json"
	backupDatabaseFile  = "database.dump"
	backupFormatVersion = 1
	jobProgressInterval = 2 * time.Second
	jobFinishedProgress = 100
)

// backupMetadata describes a snapshot to the server that restores it.
type backupMetadata struct {
	FormatVersion int       `json:"format_version"`
	RunID         string    `json:"run_id"`
	CreatedAt     time.Time `json:"created_at"`
	TriggerSource string    `json:"trigger_source"`
	SchemaVersion int64     `json:"schema_version"`
	PGDumpVersion string    `json:"pg_dump_version"`
	SiteCount     int       `json:"site_count"`
	AssetCount    int       `json:"asset_count"`
	// MediaPath and PluginsPath are directories inside the snapshot, or empty
	// when it holds none. The restoring server may keep them elsewhere.
	MediaPath   string `json:"media_path,omitempty"`
	PluginsPath string `json:"plugins_path,omitempty"`
}

// executeBackup runs one claimed backup and records its outcome. The caller
// holds the repository lock.
func (c *BackupCoordinator) executeBackup(ctx context.Context, runID string) error {
	run, err := c.GetBackup(runID)
	if err != nil {
		return err
	}
	if err := c.performBackup(ctx, run); err != nil {
		c.failBackup(runID, err)
		return err
	}
	observability.Default.BackupRuns.WithLabelValues("backup_succeeded").Inc()
	if run.TriggerSource != models.BackupTriggerScheduled {
		return nil
	}
	// Read the schedule again: it may have been changed while the backup ran.
	current, err := c.GetConfig()
	if err != nil {
		return err
	}
	next := nextScheduledBackup(current.NextScheduledAt, time.Now().UTC(), current.ScheduleValue, current.ScheduleUnit)
	_, err = plugins.Get().UpdateGlobalConfig(ctx, plugins.BackupPluginID, map[string]interface{}{
		"next_scheduled_at": next.Format(time.RFC3339),
	}, map[string]string{})
	return err
}

func (c *BackupCoordinator) performBackup(ctx context.Context, run *models.BackupRun) error {
	if err := database.GetDB().Model(&models.BackupRun{}).Where("id = ?", run.ID).Updates(map[string]interface{}{
		"status": models.BackupStatusRunning, "started_at": time.Now().UTC(),
		"phase": models.BackupPhaseDatabase, "progress_percent": 0,
	}).Error; err != nil {
		return err
	}
	if err := checkBackupTools(ctx, "pg_dump"); err != nil {
		return err
	}
	return c.changeBackupRepository(ctx, run.Repository, true, func(repository restic.Repository) error {
		contents, err := c.stageBackup(ctx, run)
		if err != nil {
			return err
		}
		defer os.RemoveAll(contents.Dir)

		contents.Progress = jobProgress(&models.BackupRun{}, run.ID, models.BackupPhaseUpload)
		summary, err := repository.BackupAll(ctx, contents)
		if err != nil {
			return err
		}
		cfg, err := c.GetConfig()
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		return database.GetDB().Model(&models.BackupRun{}).Where("id = ?", run.ID).Updates(map[string]interface{}{
			"status": models.BackupStatusSucceeded, "completed_at": now, "error_message": nil,
			"phase": "", "progress_percent": jobFinishedProgress, "locked_by": "", "locked_until": nil,
			"snapshot_id": summary.SnapshotID, "total_size_bytes": summary.TotalBytes, "stored_size_bytes": summary.AddedBytes,
			"database_size_bytes": run.DatabaseSizeBytes, "site_count": run.SiteCount, "asset_count": run.AssetCount,
			"missing_file_count": run.MissingFileCount, "schema_version": run.SchemaVersion,
			// Retention skips a safety backup while it is protected, which is as
			// long as its restore is the latest one.
			"retention_expires_at": addInterval(now, cfg.RetentionValue, cfg.RetentionUnit),
		}).Error
	})
}

// jobProgress returns a function that records how far a backup or restore is,
// often enough to follow and rarely enough not to load the database.
func jobProgress(model interface{}, id, phase string) func(int) {
	var mu sync.Mutex
	var last time.Time
	recorded := -1
	return func(percent int) {
		mu.Lock()
		defer mu.Unlock()
		if percent == recorded || time.Since(last) < jobProgressInterval {
			return
		}
		last, recorded = time.Now(), percent
		_ = database.GetDB().Model(model).Where("id = ?", id).
			Updates(map[string]interface{}{"phase": phase, "progress_percent": percent}).Error
	}
}

func (c *BackupCoordinator) failBackup(runID string, err error) {
	observability.Default.BackupRuns.WithLabelValues("backup_failed").Inc()
	_ = database.GetDB().Model(&models.BackupRun{}).
		Where("id = ?", runID).
		Updates(map[string]interface{}{
			"status": models.BackupStatusFailed, "error_message": err.Error(),
			"completed_at": time.Now().UTC(), "phase": "", "locked_by": "", "locked_until": nil,
		}).Error
}

// stageBackup dumps the database into a private work directory and works out
// which stored files belong to the backup. It records what it found on run.
// The caller removes the returned Dir.
func (c *BackupCoordinator) stageBackup(ctx context.Context, run *models.BackupRun) (restic.BackupRequest, error) {
	request := restic.BackupRequest{
		Host: backupSnapshotHost, Paths: []string{backupStageDir},
		// Uploads in progress and storage checks use these names.
		Excludes: storage.LocalTemporaryPatterns,
	}
	// MkdirTemp creates the directory with mode 0700, so the database dump is
	// never readable by other local users.
	dir, err := os.MkdirTemp("", "cms-backup-*")
	if err != nil {
		return request, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()
	stage := filepath.Join(dir, backupStageDir)
	if err := os.Mkdir(stage, 0o700); err != nil {
		return request, err
	}

	var databaseBytes int64
	if err := database.GetDB().WithContext(ctx).Raw(`SELECT COALESCE(SUM(pg_table_size(c.oid)), 0)::bigint
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind = 'r'`).Scan(&databaseBytes).Error; err != nil {
		return request, err
	}
	if err := ensureWorkSpace(dir, databaseBytes); err != nil {
		return request, err
	}
	dumpPath := filepath.Join(stage, backupDatabaseFile)
	versionOutput, _ := backupOutputFactory(ctx, "pg_dump", "--version")
	metadata := backupMetadata{
		FormatVersion: backupFormatVersion, RunID: run.ID, CreatedAt: run.CreatedAt, TriggerSource: run.TriggerSource,
		PGDumpVersion: strings.TrimSpace(string(versionOutput)),
	}
	// Files are looked up in the snapshot that is dumped, so every file the
	// dump refers to is included even if its row is deleted meanwhile. The
	// repository lock keeps the files themselves.
	if err := withDumpSnapshot(ctx, func(tx *gorm.DB, snapshot string) error {
		if err := c.runPGDump(ctx, dumpPath, snapshot); err != nil {
			return err
		}
		if run.SchemaVersion, err = currentSchemaVersionWithDB(tx); err != nil {
			return err
		}
		var siteCount, assetCount int64
		if err := tx.Model(&models.Site{}).Count(&siteCount).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.Asset{}).Where("deletion_pending = FALSE").Count(&assetCount).Error; err != nil {
			return err
		}
		run.SiteCount, run.AssetCount = int(siteCount), int(assetCount)

		media, missing, err := localMediaForBackup(ctx, tx)
		if err != nil {
			return err
		}
		run.MissingFileCount = missing
		if media != "" {
			metadata.MediaPath = restic.SnapshotPath(media)
			request.Paths = append(request.Paths, media)
		}
		packageRoot, packages, err := pluginPackagesForBackup(tx)
		if err != nil {
			return err
		}
		if len(packages) > 0 {
			metadata.PluginsPath = restic.SnapshotPath(packageRoot)
			request.Paths = append(request.Paths, packages...)
		}
		return nil
	}); err != nil {
		return request, err
	}
	metadata.SchemaVersion, metadata.SiteCount, metadata.AssetCount = run.SchemaVersion, run.SiteCount, run.AssetCount
	dump, err := os.Stat(dumpPath)
	if err != nil {
		return request, err
	}
	run.DatabaseSizeBytes = dump.Size()
	encoded, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return request, err
	}
	if err := os.WriteFile(filepath.Join(stage, backupMetadataFile), encoded, 0o600); err != nil {
		return request, err
	}
	request.Dir = dir
	request.Tags = backupSnapshotTags(run)
	keep = true
	return request, nil
}

// withDumpSnapshot runs work with a database snapshot that pg_dump can share,
// so what work reads through tx is exactly what the dump contains. tx holds one
// connection throughout, so work must not use the application pool.
func withDumpSnapshot(ctx context.Context, work func(tx *gorm.DB, snapshot string) error) error {
	return database.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The transaction is idle while pg_dump runs, which can take longer than
		// a server allows. transaction_timeout exists only since PostgreSQL 17.
		if err := tx.Exec(`SELECT set_config(name, '0', true) FROM pg_settings
			WHERE name IN ('idle_in_transaction_session_timeout', 'transaction_timeout')`).Error; err != nil {
			return fmt.Errorf("prepare the database snapshot: %w", err)
		}
		var snapshot string
		if err := tx.Raw("SELECT pg_export_snapshot()").Scan(&snapshot).Error; err != nil {
			return fmt.Errorf("export the database snapshot: %w", err)
		}
		return work(tx, snapshot)
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}

// localMediaForBackup returns the local media directory, or "" when db keeps no
// asset on this server's disk, and how many files are missing from it.
func localMediaForBackup(ctx context.Context, db *gorm.DB) (string, int, error) {
	directory := storage.LocalDirectory()
	total, missing, err := CountLocalMedia(ctx, db, directory)
	if err != nil {
		return "", 0, err
	}
	switch {
	case total == 0:
		return "", 0, nil
	case directory == "":
		return "", 0, errors.New("assets are kept in local storage, but LOCAL_STORAGE_DIR is not set for the process that runs backups")
	case missing == total:
		return "", 0, fmt.Errorf("none of the %d files in local storage were found in %s; check that the process that runs backups uses the same directory or volume", total, directory)
	}
	// Restic stores a symbolic link as a link, not what it points to.
	resolved, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return "", 0, fmt.Errorf("open local storage directory: %w", err)
	}
	return resolved, missing, nil
}

// pluginPackagesForBackup returns the directory that holds plugin packages and
// the packages of every plugin installed in db inside it.
func pluginPackagesForBackup(db *gorm.DB) (string, []string, error) {
	root, err := plugins.Get().PackageDirectory()
	if err != nil {
		return "", nil, err
	}
	resolved, err := filepath.EvalSymlinks(root)
	if errors.Is(err, os.ErrNotExist) {
		return root, nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("open plugin directory: %w", err)
	}
	var ids []string
	if err := db.Model(&models.Plugin{}).
		Where("kind = ? AND managed = ?", string(models.PluginKindSidecar), true).Order("id").Pluck("id", &ids).Error; err != nil {
		return "", nil, err
	}
	var packages []string
	for _, id := range ids {
		directory := filepath.Join(resolved, id)
		if info, err := os.Stat(directory); err == nil && info.IsDir() {
			packages = append(packages, directory)
		} else {
			slog.Warn("A plugin has no package to back up", "plugin_id", id)
		}
	}
	return resolved, packages, nil
}

// checkPostgresClients runs where backups execute, so missing or outdated
// PostgreSQL clients fail that backup or restore run without affecting the
// rest of the CMS.
// checkBackupTools checks restic and the given PostgreSQL client tools.
func checkBackupTools(ctx context.Context, tools ...string) error {
	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := restic.CheckVersion(checkCtx); err != nil {
		return fmt.Errorf("restic check failed: %w", err)
	}
	err := database.ValidatePostgresClientTools(checkCtx, database.GetDB(), func(ctx context.Context, tool string) ([]byte, error) {
		return backupOutputFactory(ctx, tool, "--version")
	}, tools...)
	if err != nil {
		return fmt.Errorf("PostgreSQL client check failed: %w", err)
	}
	return nil
}

func (c *BackupCoordinator) runPGDump(ctx context.Context, outputPath, snapshot string) error {
	cfg := GetConfig()
	if cfg == nil || cfg.DatabaseURL == "" {
		return fmt.Errorf("database configuration unavailable")
	}

	conn, restore := pgConnWithoutPassword(cfg.DatabaseURL)
	defer restore()

	output, err := backupOutputFactory(ctx, "pg_dump",
		"--dbname", conn,
		"--format=custom",
		// Compressed dumps differ everywhere after a small edit. Restic
		// compresses the data itself, after finding what it already has.
		"--compress=0",
		"--file", outputPath,
		"--snapshot="+snapshot,
		"--exclude-table=public.restore_recovery_states",
		"--exclude-table=public.restore_carryover_*",
		"--lock-wait-timeout="+strconv.FormatInt(databaseLockWaitTimeout.Milliseconds(), 10),
		"--no-owner",
		"--no-privileges",
	)
	if err != nil {
		return fmt.Errorf("pg_dump failed: %s", strings.TrimSpace(string(output)))
	}
	return nil
}

// pgConnWithoutPassword returns a connection string with the password removed
// and moves the password into the PGPASSWORD environment variable, so the secret
// is not exposed in the process argument list (visible via `ps`). The returned
// cleanup function restores the previous PGPASSWORD value. Backups are
// single-flight (mutex-guarded), so mutating the process environment is safe.
func pgConnWithoutPassword(databaseURL string) (string, func()) {
	conn, environment := database.PostgresToolConnection(databaseURL)
	if len(environment) == 0 {
		return conn, func() {}
	}
	previous, had := os.LookupEnv("PGPASSWORD")
	_ = os.Setenv("PGPASSWORD", strings.TrimPrefix(environment[0], "PGPASSWORD="))
	return conn, func() {
		if had {
			_ = os.Setenv("PGPASSWORD", previous)
		} else {
			_ = os.Unsetenv("PGPASSWORD")
		}
	}
}

func (c *BackupCoordinator) currentSchemaVersion() (int64, error) {
	return currentSchemaVersionWithDB(database.GetDB())
}

func currentSchemaVersionWithDB(db *gorm.DB) (int64, error) {
	var version sql.NullInt64
	if err := db.Raw("SELECT version FROM schema_migrations LIMIT 1").Scan(&version).Error; err != nil {
		return 0, err
	}
	if !version.Valid {
		return 0, nil
	}
	return version.Int64, nil
}
