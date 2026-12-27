package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	appcrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/diskspace"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pagination"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/security/passwords"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

var (
	backupCoordinator      *BackupCoordinator
	backupCoordinatorOnce  sync.Once
	ErrBackupJobRunning    = errors.New("another backup or restore is already running")
	ErrBackupDisabled      = errors.New("backup plugin is disabled")
	ErrBackupUnconfigured  = errors.New("backup plugin is not configured")
	ErrBackupPaused        = errors.New("this server is a restored copy that has not been activated; activate it before making backups")
	ErrRestorePaused       = errors.New("this server is a restored copy that has not been activated; activate it before restoring another backup, or restore that backup onto an empty server")
	ErrInvalidBackupData   = errors.New("the backup is damaged or incomplete")
	ErrBackupNotRestorable = errors.New("only a succeeded backup can be restored")
	ErrBackupSchemaNewer   = errors.New("this backup was made by a newer version of WalnutCMS; update the server before restoring it")
	availableDiskBytes     = diskspace.Available
	backupCommandFactory   = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, name, args...)
	}
	backupOutputFactory = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return backupCommandFactory(ctx, name, args...).CombinedOutput()
	}
)

const (
	backupQueueAdvisoryLock    int64 = 0x57414c4e4241434b // "WALNBACK"
	backupJobLeaseDuration           = 3 * time.Minute
	backupJobLeaseRefresh            = time.Minute
	restoreMinimumReserveBytes int64 = 512 << 20
	// How long a dump or restore may wait for a lock held by a database
	// session outside WalnutCMS before it gives up. The API is down meanwhile.
	databaseLockWaitTimeout  = 30 * time.Second
	databaseLockPollInterval = time.Second
	// A scheduled backup that keeps failing is retried after 5, 10, 20, and 40
	// minutes, then hourly.
	scheduledRetryMinBackoff  = 5 * time.Minute
	scheduledRetryMaxBackoff  = time.Hour
	restoreInterruptedMessage = "restore interrupted by shutdown"
)

// RestoreStorageError reports that a directory has too little free space.
type RestoreStorageError struct {
	Path      string
	Required  int64
	Available int64
}

func (e *RestoreStorageError) Error() string {
	return fmt.Sprintf("not enough free disk space in %s: %d bytes required, %d bytes available", e.Path, e.Required, e.Available)
}

// BackupStorageError reports that the storage provider refused an operation.
type BackupStorageError struct {
	Err error
}

func (e *BackupStorageError) Error() string {
	return "backup storage: " + e.Err.Error()
}

func (e *BackupStorageError) Unwrap() error {
	return e.Err
}

type BackupCoordinator struct {
	// cleanupRetryAt delays cleanup after a failure. Only the worker uses it.
	cleanupRetryAt time.Time

	initializerMu     sync.RWMutex
	sharedInitializer *SharedInitializer
}

type BackupConfigValidationError struct {
	Missing []string
}

// BackupPasswordError reports an unusable choice of encryption password.
type BackupPasswordError struct{ Message string }

func (e *BackupPasswordError) Error() string { return e.Message }

func (e *BackupConfigValidationError) Error() string {
	if len(e.Missing) == 0 {
		return "complete the backup configuration before enabling backups"
	}

	return fmt.Sprintf(
		"complete the backup configuration before enabling backups: %s",
		strings.Join(e.Missing, ", "),
	)
}

type BackupConfig struct {
	Enabled             bool       `json:"enabled"`
	Provider            string     `json:"provider"`
	Bucket              string     `json:"bucket"`
	Endpoint            string     `json:"endpoint"`
	Region              string     `json:"region"`
	Prefix              string     `json:"prefix"`
	ScheduleValue       int        `json:"schedule_value"`
	ScheduleUnit        string     `json:"schedule_unit"`
	RetentionValue      int        `json:"retention_value"`
	RetentionUnit       string     `json:"retention_unit"`
	NextScheduledAt     *time.Time `json:"next_scheduled_at,omitempty"`
	AccessKeyConfigured bool       `json:"access_key_configured"`
	SecretKeyConfigured bool       `json:"secret_key_configured"`
	// EncryptionEnabled reports whether backups at this location need a
	// password to restore.
	EncryptionEnabled bool `json:"encryption_enabled"`
	// InstancePaused reports a copy restored onto a new server that waits to
	// be activated.
	InstancePaused       bool                 `json:"instance_paused"`
	ConfigStatus         plugins.ConfigStatus `json:"config_status"`
	LastSuccessfulBackup *models.BackupRun    `json:"last_successful_backup,omitempty"`
}

type BackupConfigInput struct {
	Enabled        *bool
	Provider       string
	Bucket         string
	Endpoint       string
	Region         string
	Prefix         string
	ScheduleValue  int
	ScheduleUnit   string
	RetentionValue int
	RetentionUnit  string
	AccessKey      string
	SecretKey      string
	// EncryptionEnabled is nil to keep the current choice. Enabling it needs
	// EncryptionPassword unless the location is already protected.
	EncryptionEnabled  *bool
	EncryptionPassword string
}

func GetBackupCoordinator() *BackupCoordinator {
	backupCoordinatorOnce.Do(func() {
		backupCoordinator = &BackupCoordinator{}
	})
	return backupCoordinator
}

func (c *BackupCoordinator) SetSharedInitializer(initializer SharedInitializer) func() {
	c.initializerMu.Lock()
	previous := c.sharedInitializer
	configured := initializer
	c.sharedInitializer = &configured
	c.initializerMu.Unlock()
	return func() {
		c.initializerMu.Lock()
		c.sharedInitializer = previous
		c.initializerMu.Unlock()
	}
}

func (c *BackupCoordinator) runSharedInitializationWithLockHeld() error {
	c.initializerMu.RLock()
	initializer := c.sharedInitializer
	c.initializerMu.RUnlock()
	if initializer == nil {
		return fmt.Errorf("post-restore shared initializer is unavailable")
	}
	return initializer.runWithLockHeldBeforeRecoveryClear(database.GetDB(), GetSettings().Reload)
}

func SetBackupCommandRunnerForTests(
	commandFactory func(context.Context, string, ...string) *exec.Cmd,
	outputFactory func(context.Context, string, ...string) ([]byte, error),
) func() {
	previousCommandFactory := backupCommandFactory
	previousOutputFactory := backupOutputFactory
	if commandFactory != nil {
		backupCommandFactory = commandFactory
	}
	if outputFactory != nil {
		backupOutputFactory = outputFactory
	}
	return func() {
		backupCommandFactory = previousCommandFactory
		backupOutputFactory = previousOutputFactory
	}
}

func (c *BackupCoordinator) RecoverInterruptedRuns() error {
	now := time.Now().UTC()
	// A safety backup is useless without the restore it was taken for.
	if err := database.GetDB().Model(&models.BackupRun{}).
		Where("trigger_source = ? AND status IN ? AND (locked_until IS NULL OR locked_until < ?)",
			models.BackupTriggerPreRestore, []string{models.BackupStatusPending, models.BackupStatusRunning}, now).
		Updates(map[string]interface{}{
			"status": models.BackupStatusFailed, "error_message": restoreInterruptedMessage,
			"completed_at": now, "protected": false, "phase": "",
		}).Error; err != nil {
		return err
	}
	if err := database.GetDB().Model(&models.BackupRun{}).
		Where("status = ? AND (locked_until IS NULL OR locked_until < ?)", models.BackupStatusRunning, now).
		Updates(map[string]interface{}{
			"status": models.BackupStatusPending, "started_at": nil,
			"locked_by": "", "locked_until": nil,
			"error_message": nil, "phase": "", "progress_percent": 0,
		}).Error; err != nil {
		return err
	}

	return database.GetDB().Model(&models.RestoreRun{}).
		Where("status = ? AND (locked_until IS NULL OR locked_until < ?)", models.RestoreStatusRunning, now).
		Updates(map[string]interface{}{
			"status":        models.RestoreStatusFailed,
			"error_message": restoreInterruptedMessage,
			"completed_at":  now,
			"phase":         "",
			"locked_by":     "",
			"locked_until":  nil,
		}).Error
}

func (c *BackupCoordinator) GetConfig() (*BackupConfig, error) {
	manager := plugins.Get()
	if manager == nil {
		return nil, fmt.Errorf("plugin manager unavailable")
	}

	detail, err := manager.Detail(plugins.BackupPluginID)
	if err != nil {
		return nil, err
	}

	publicConfig, secrets, err := manager.GetGlobalConfig(plugins.BackupPluginID)
	if err != nil {
		return nil, err
	}

	parsed := parseBackupConfig(detail.Enabled, detail.ConfigStatus, publicConfig, secrets)
	repository, err := findBackupRepository(database.GetDB(), parsed)
	if err != nil {
		return nil, err
	}
	parsed.EncryptionEnabled = repository != nil && repository.Encrypted
	parsed.InstancePaused = IsInstancePaused()
	var lastRun models.BackupRun
	if err := database.GetDB().Preload("Repository").
		Where("status = ?", models.BackupStatusSucceeded).
		Order("completed_at DESC").
		First(&lastRun).Error; err == nil {
		parsed.LastSuccessfulBackup = &lastRun
	}

	return parsed, nil
}

func (c *BackupCoordinator) UpdateConfig(ctx context.Context, input BackupConfigInput) (*BackupConfig, error) {
	manager := plugins.Get()
	if manager == nil {
		return nil, fmt.Errorf("plugin manager unavailable")
	}

	current, err := c.GetConfig()
	if err != nil {
		return nil, err
	}

	normalized := normalizeBackupConfigInput(input, current)
	nextEnabled := current.Enabled
	if normalized.Enabled != nil {
		nextEnabled = *normalized.Enabled
	}
	nextConfigStatus := buildBackupConfigStatus(normalized, current)
	if nextEnabled && !nextConfigStatus.IsConfigured {
		return nil, &BackupConfigValidationError{
			Missing: nextConfigStatus.Missing,
		}
	}

	if err := c.saveBackupRepository(ctx, normalized, current, nextConfigStatus); err != nil {
		return nil, err
	}

	nextScheduledAt := current.NextScheduledAt
	if current.ScheduleValue != normalized.ScheduleValue || current.ScheduleUnit != normalized.ScheduleUnit || nextScheduledAt == nil {
		next := addInterval(time.Now().UTC(), normalized.ScheduleValue, normalized.ScheduleUnit)
		nextScheduledAt = &next
	}

	// Turning off comes first: an enabled plugin rejects incomplete settings.
	if normalized.Enabled != nil && !*normalized.Enabled {
		if _, err := manager.SetEnabled(ctx, plugins.BackupPluginID, false); err != nil {
			return nil, err
		}
	}

	if _, err := manager.UpdateGlobalConfig(ctx, plugins.BackupPluginID, map[string]interface{}{
		"provider":          normalized.Provider,
		"bucket":            normalized.Bucket,
		"endpoint":          normalized.Endpoint,
		"region":            normalized.Region,
		"prefix":            normalized.Prefix,
		"schedule_value":    normalized.ScheduleValue,
		"schedule_unit":     normalized.ScheduleUnit,
		"retention_value":   normalized.RetentionValue,
		"retention_unit":    normalized.RetentionUnit,
		"next_scheduled_at": nextScheduledAt.Format(time.RFC3339),
	}, map[string]string{
		"access_key": normalized.AccessKey,
		"secret_key": normalized.SecretKey,
	}); err != nil {
		return nil, err
	}

	if normalized.Enabled != nil && *normalized.Enabled {
		if _, err := manager.SetEnabled(ctx, plugins.BackupPluginID, true); err != nil {
			return nil, err
		}
	}

	return c.GetConfig()
}

func (c *BackupCoordinator) ListBackups(limit, offset int) ([]models.BackupRun, int64, error) {
	limit, offset = pagination.Normalize(limit, offset, 20, pagination.MaxLimit)
	var runs []models.BackupRun
	var total int64

	query := database.GetDB().Model(&models.BackupRun{}).Order("created_at DESC")
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Preload("Repository").Limit(limit).Offset(offset).Find(&runs).Error; err != nil {
		return nil, 0, err
	}

	return runs, total, nil
}

func (c *BackupCoordinator) GetBackup(id string) (*models.BackupRun, error) {
	if uuid.Validate(id) != nil {
		return nil, gorm.ErrRecordNotFound
	}
	var run models.BackupRun
	if err := database.GetDB().Preload("Repository").First(&run, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &run, nil
}

func (c *BackupCoordinator) ListRestores(limit, offset int) ([]models.RestoreRun, int64, error) {
	limit, offset = pagination.Normalize(limit, offset, 20, pagination.MaxLimit)
	var runs []models.RestoreRun
	var total int64

	query := database.GetDB().Model(&models.RestoreRun{}).Order("created_at DESC")
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Limit(limit).Offset(offset).Find(&runs).Error; err != nil {
		return nil, 0, err
	}

	return runs, total, nil
}

func (c *BackupCoordinator) StartManualBackup(userID string) (*models.BackupRun, error) {
	enabled, err := c.backupsEnabled()
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrBackupDisabled
	}
	if IsInstancePaused() {
		return nil, ErrBackupPaused
	}
	repository, err := c.currentRepository()
	if err != nil {
		return nil, err
	}
	var run *models.BackupRun
	err = c.withQueueLock(func(tx *gorm.DB) error {
		active, activeErr := c.hasActiveJobWithDB(tx)
		if activeErr != nil {
			return activeErr
		}
		if active {
			return ErrBackupJobRunning
		}
		var createErr error
		run, createErr = c.createBackupRunWithDB(tx, models.BackupTriggerManual, userID, repository, false)
		return createErr
	})
	return run, err
}

func (c *BackupCoordinator) RunDueScheduledBackup() error {
	if IsBackgroundWorkPaused() {
		return nil
	}

	cfg, err := c.GetConfig()
	if err != nil {
		return err
	}
	if !cfg.Enabled || !cfg.ConfigStatus.IsConfigured || cfg.NextScheduledAt == nil {
		return nil
	}
	if cfg.NextScheduledAt.After(time.Now().UTC()) {
		return nil
	}
	retryAt, err := c.scheduledRetryAt(*cfg.NextScheduledAt)
	if err != nil {
		return err
	}
	if retryAt.After(time.Now().UTC()) {
		return nil
	}
	repository, err := c.currentRepository()
	if err != nil {
		return err
	}
	return c.withQueueLock(func(tx *gorm.DB) error {
		active, activeErr := c.hasActiveJobWithDB(tx)
		if activeErr != nil {
			return activeErr
		}
		if active {
			return nil
		}
		_, createErr := c.createBackupRunWithDB(tx, models.BackupTriggerScheduled, "", repository, false)
		return createErr
	})
}

// scheduledRetryAt returns when the backup due at due may be tried again, or
// the zero time when it has not failed. Saving the backup settings or any
// successful backup suggests the cause is fixed, so failures before either no
// longer count.
func (c *BackupCoordinator) scheduledRetryAt(due time.Time) (time.Time, error) {
	var failures struct {
		Count  int
		LastAt *time.Time
	}
	if err := database.GetDB().Raw(`SELECT count(*) AS count, max(completed_at) AS last_at
		FROM backup_runs
		WHERE trigger_source = ? AND status = ? AND completed_at > GREATEST(
			?::timestamptz,
			(SELECT updated_at FROM plugin_configs WHERE plugin_id = ? AND scope_type = ?),
			(SELECT max(completed_at) FROM backup_runs WHERE status = ?)
		)`,
		models.BackupTriggerScheduled, models.BackupStatusFailed, due,
		plugins.BackupPluginID, string(models.PluginScopeGlobal), models.BackupStatusSucceeded,
	).Scan(&failures).Error; err != nil {
		return time.Time{}, err
	}
	if failures.Count == 0 || failures.LastAt == nil {
		return time.Time{}, nil
	}
	delay := scheduledRetryMinBackoff
	for attempt := 1; attempt < failures.Count && delay < scheduledRetryMaxBackoff; attempt++ {
		delay *= 2
	}
	return failures.LastAt.Add(min(delay, scheduledRetryMaxBackoff)), nil
}

func (c *BackupCoordinator) StartRestore(backupID, userID string) (*models.RestoreRun, error) {
	if uuid.Validate(backupID) != nil {
		return nil, gorm.ErrRecordNotFound
	}
	// The restored database would replace the row that keeps this copy paused.
	if IsInstancePaused() {
		return nil, ErrRestorePaused
	}
	var restoreRun *models.RestoreRun
	err := c.withQueueLock(func(tx *gorm.DB) error {
		active, activeErr := c.hasActiveJobWithDB(tx)
		if activeErr != nil {
			return activeErr
		}
		if active {
			return ErrBackupJobRunning
		}
		var backupRun models.BackupRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&backupRun, "id = ?", backupID).Error; err != nil {
			return err
		}
		if backupRun.Status != models.BackupStatusSucceeded {
			return ErrBackupNotRestorable
		}
		if backupRun.SnapshotID == "" {
			return ErrInvalidBackupData
		}
		// Fail now if the database alone does not fit. Media is checked by the
		// worker, which knows what is already on disk.
		if err := ensureWorkSpace(os.TempDir(), backupRun.DatabaseSizeBytes); err != nil {
			return err
		}
		currentSchemaVersion, err := currentSchemaVersionWithDB(tx)
		if err != nil {
			return err
		}
		if backupRun.SchemaVersion > currentSchemaVersion {
			return ErrBackupSchemaNewer
		}
		restoreRun = &models.RestoreRun{BackupRunID: backupRun.ID, Status: models.RestoreStatusPending}
		if strings.TrimSpace(userID) != "" {
			restoreRun.TriggeredBy = &userID
		}
		if err := tx.Create(restoreRun).Error; err != nil {
			return err
		}
		return notifyBackupQueued(tx)
	})
	return restoreRun, err
}

// RunPending executes database-backed backup and restore requests on the
// elected worker. API replicas only enqueue work, so process failure or
// horizontal scaling cannot start the same job twice.
func (c *BackupCoordinator) RunPending(ctx context.Context, instanceID string) {
	ticker := time.NewTicker(backupWorkerSafetyInterval)
	defer ticker.Stop()
	for {
		if err := c.processNextPending(ctx, instanceID); err != nil && ctx.Err() == nil {
			slog.Error("Backup worker error", "error", err)
		}
		if err := c.cleanBetweenJobs(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("Backup cleanup failed and will be retried", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-backupWake:
		case <-ticker.C:
		}
	}
}

// backupChannel wakes the elected worker when a backup or restore is queued.
// The safety interval covers lost notifications and recovers runs whose
// worker lease expired.
const (
	backupChannel              = "walnut_backup"
	backupWorkerSafetyInterval = 30 * time.Second
)

var backupWake = database.Subscribe(backupChannel)

// notifyBackupQueued wakes the elected worker on any replica. Inside a
// transaction the notification is delivered only when it commits.
func notifyBackupQueued(db *gorm.DB) error {
	return database.Notify(db, backupChannel)
}

func (c *BackupCoordinator) processNextPending(ctx context.Context, instanceID string) error {
	leaveWork := EnterMaintenanceWork()
	workHeld := true
	releaseWork := func() {
		if !workHeld {
			return
		}
		workHeld = false
		leaveWork()
	}
	defer releaseWork()
	if IsMaintenanceMode() {
		return nil
	}

	if err := c.RecoverInterruptedRuns(); err != nil {
		return err
	}
	var restore models.RestoreRun
	claimed, err := c.claimPendingRestore(ctx, instanceID, &restore)
	if err != nil {
		return err
	}
	if claimed {
		backup, err := c.GetBackup(restore.BackupRunID)
		if err != nil {
			c.failRestore(restore.ID, err)
			return err
		}
		triggeredBy := ""
		if restore.TriggeredBy != nil {
			triggeredBy = *restore.TriggeredBy
		}
		// A restore replaces restore_runs itself, so its database row cannot be
		// used as a heartbeat while pg_restore is running. The worker leadership
		// advisory lock owns the operation outside the restored schema and cancels
		// ctx immediately if leadership is lost.
		heldCtx, releaseRepositories, err := holdBackupRepositories(ctx, database.GetDB(), backupRepositoryWait)
		if err != nil {
			c.failRestore(restore.ID, err)
			return err
		}
		defer releaseRepositories()
		c.executeRestore(heldCtx, restore.ID, backup, triggeredBy, releaseWork)
		return nil
	}

	var run models.BackupRun
	claimed, err = c.claimPendingBackup(ctx, instanceID, &run)
	if err != nil {
		return err
	}
	if !claimed {
		return nil
	}
	var executeErr error
	c.withJobLease(ctx, "backup_runs", run.ID, instanceID, func(jobCtx context.Context) {
		heldCtx, releaseRepositories, err := holdBackupRepositories(jobCtx, database.GetDB(), backupRepositoryWait)
		if err != nil {
			c.failBackup(run.ID, err)
			executeErr = err
			return
		}
		defer releaseRepositories()
		executeErr = c.executeBackup(heldCtx, run.ID)
	})
	return executeErr
}

// cleanBetweenJobs lets a queued backup or restore go first.
func (c *BackupCoordinator) cleanBetweenJobs(ctx context.Context) error {
	leaveWork := EnterMaintenanceWork()
	defer leaveWork()
	if IsBackgroundWorkPaused() {
		return nil
	}
	if active, err := c.hasActiveJobWithDB(database.GetDB()); err != nil || active {
		return err
	}
	return c.cleanRepositories(ctx)
}

func (c *BackupCoordinator) claimPendingRestore(ctx context.Context, instanceID string, restore *models.RestoreRun) (bool, error) {
	claimed := false
	err := database.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("status = ?", models.RestoreStatusPending).Order("created_at ASC").First(restore).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		claimed = true
		return tx.Model(restore).Updates(map[string]interface{}{
			"status": models.RestoreStatusRunning, "started_at": now,
			"locked_by": instanceID, "locked_until": now.Add(backupJobLeaseDuration),
		}).Error
	})
	return claimed, err
}

func (c *BackupCoordinator) claimPendingBackup(ctx context.Context, instanceID string, run *models.BackupRun) (bool, error) {
	claimed := false
	err := database.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("status = ?", models.BackupStatusPending).Order("created_at ASC").First(run).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		claimed = true
		return tx.Model(run).Updates(map[string]interface{}{
			"status": models.BackupStatusRunning, "started_at": now,
			"locked_by": instanceID, "locked_until": now.Add(backupJobLeaseDuration),
		}).Error
	})
	return claimed, err
}

func (c *BackupCoordinator) withJobLease(ctx context.Context, table, id, instanceID string, work func(context.Context)) {
	jobCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(backupJobLeaseRefresh)
		defer ticker.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-ticker.C:
				result := database.GetDB().WithContext(jobCtx).Table(table).
					Where("id = ? AND locked_by = ?", id, instanceID).
					Update("locked_until", time.Now().UTC().Add(backupJobLeaseDuration))
				if result.Error != nil || result.RowsAffected != 1 {
					cancel()
					return
				}
			}
		}
	}()
	work(jobCtx)
	cancel()
	<-done
}

func (c *BackupCoordinator) withQueueLock(work func(*gorm.DB) error) error {
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", backupQueueAdvisoryLock).Error; err != nil {
			return err
		}
		return work(tx)
	})
}

func (c *BackupCoordinator) hasActiveJobWithDB(db *gorm.DB) (bool, error) {
	var backups int64
	if err := db.Model(&models.BackupRun{}).
		Where("status IN ?", []string{models.BackupStatusPending, models.BackupStatusRunning}).Count(&backups).Error; err != nil {
		return false, err
	}
	var restores int64
	if err := db.Model(&models.RestoreRun{}).
		Where("status IN ?", []string{models.RestoreStatusPending, models.RestoreStatusRunning}).Count(&restores).Error; err != nil {
		return false, err
	}
	return backups+restores > 0, nil
}

// Defaults for a backup schedule that has never been saved.
const (
	defaultBackupScheduleUnit  = "hours"
	defaultBackupRetentionUnit = "days"
)

func parseBackupConfig(enabled bool, status plugins.ConfigStatus, publicConfig map[string]interface{}, secrets map[string]string) *BackupConfig {
	config := &BackupConfig{
		Enabled:             enabled,
		Provider:            strings.TrimSpace(valueconv.String(publicConfig["provider"])),
		Bucket:              strings.TrimSpace(valueconv.String(publicConfig["bucket"])),
		Endpoint:            strings.TrimSpace(valueconv.String(publicConfig["endpoint"])),
		Region:              strings.TrimSpace(valueconv.String(publicConfig["region"])),
		Prefix:              strings.Trim(strings.TrimSpace(valueconv.String(publicConfig["prefix"])), "/"),
		ScheduleValue:       asIntValue(publicConfig["schedule_value"], 24),
		ScheduleUnit:        firstNonEmpty(strings.TrimSpace(valueconv.String(publicConfig["schedule_unit"])), defaultBackupScheduleUnit),
		RetentionValue:      asIntValue(publicConfig["retention_value"], 30),
		RetentionUnit:       firstNonEmpty(strings.TrimSpace(valueconv.String(publicConfig["retention_unit"])), defaultBackupRetentionUnit),
		AccessKeyConfigured: strings.TrimSpace(secrets["access_key"]) != "",
		SecretKeyConfigured: strings.TrimSpace(secrets["secret_key"]) != "",
		ConfigStatus:        status,
	}
	if config.Prefix == "" {
		config.Prefix = defaultBackupPrefix
	}
	if nextScheduledAt := strings.TrimSpace(valueconv.String(publicConfig["next_scheduled_at"])); nextScheduledAt != "" {
		if parsed, err := time.Parse(time.RFC3339, nextScheduledAt); err == nil {
			config.NextScheduledAt = &parsed
		}
	}
	return config
}

func (c *BackupCoordinator) backupsEnabled() (bool, error) {
	var enabled []bool
	err := database.GetDB().Model(&models.Plugin{}).Where("id = ?", plugins.BackupPluginID).Pluck("enabled", &enabled).Error
	return len(enabled) == 1 && enabled[0], err
}

// currentRepository returns the repository that new backups go to.
func (c *BackupCoordinator) currentRepository() (*models.BackupRepository, error) {
	cfg, err := c.GetConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.ConfigStatus.IsConfigured {
		return nil, ErrBackupUnconfigured
	}
	repository, err := findBackupRepository(database.GetDB(), cfg)
	if err != nil {
		return nil, err
	}
	if repository == nil {
		return nil, ErrBackupUnconfigured
	}
	return repository, nil
}

// saveBackupRepository stores how to open the configured location. A location
// used before keeps its password, and a new one takes over the password of the
// location it replaces, unless the input says otherwise.
func (c *BackupCoordinator) saveBackupRepository(ctx context.Context, input BackupConfigInput, current *BackupConfig, status plugins.ConfigStatus) error {
	wantsPassword := input.EncryptionPassword != ""
	if wantsPassword {
		if input.EncryptionEnabled != nil && !*input.EncryptionEnabled {
			return &BackupPasswordError{Message: "an encryption password was given while encryption is off"}
		}
		if err := passwords.Validate(input.EncryptionPassword); err != nil {
			return &BackupPasswordError{Message: "encryption " + err.Error()}
		}
	}
	for _, field := range []string{"provider", "bucket", "endpoint", "region", "access_key", "secret_key"} {
		if !slices.Contains(status.Missing, field) {
			continue
		}
		if wantsPassword {
			return &BackupPasswordError{Message: "complete the storage settings before setting an encryption password"}
		}
		return nil // Nothing can be stored there yet.
	}

	db := database.GetDB()
	repository, err := findBackupRepository(db, &BackupConfig{
		Provider: input.Provider, Endpoint: input.Endpoint, Bucket: input.Bucket, Prefix: input.Prefix,
	})
	if err != nil {
		return err
	}
	if repository == nil {
		repository = &models.BackupRepository{Provider: input.Provider, Endpoint: input.Endpoint, Bucket: input.Bucket, Prefix: input.Prefix}
		previous, err := findBackupRepository(db, current)
		if err != nil {
			return err
		}
		if previous != nil {
			repository.PasswordEncrypted = previous.PasswordEncrypted
			repository.Encrypted = previous.Encrypted
		}
	}
	if input.EncryptionEnabled != nil && *input.EncryptionEnabled && !wantsPassword && !repository.Encrypted {
		return &BackupPasswordError{Message: "enter an encryption password"}
	}

	repository.Region = input.Region
	_, secrets, err := plugins.Get().GetGlobalConfig(plugins.BackupPluginID)
	if err != nil {
		return err
	}
	if repository.AccessKeyEncrypted, err = appcrypto.EncryptString(firstNonEmpty(input.AccessKey, secrets["access_key"])); err != nil {
		return fmt.Errorf("encrypt backup storage access key: %w", err)
	}
	if repository.SecretKeyEncrypted, err = appcrypto.EncryptString(firstNonEmpty(input.SecretKey, secrets["secret_key"])); err != nil {
		return fmt.Errorf("encrypt backup storage secret key: %w", err)
	}
	if repository.ID == "" {
		err = db.Create(repository).Error
	} else {
		err = updateBackupRepository(repository, map[string]interface{}{
			"region": repository.Region, "access_key_encrypted": repository.AccessKeyEncrypted,
			"secret_key_encrypted": repository.SecretKeyEncrypted,
		})
	}
	if err != nil {
		return err
	}

	removePassword := input.EncryptionEnabled != nil && !*input.EncryptionEnabled && repository.Encrypted
	if !wantsPassword && !removePassword {
		return nil
	}
	if err := c.changeBackupPassword(ctx, repository, input.EncryptionPassword); err != nil {
		if errors.Is(err, ErrBackupJobRunning) {
			return err
		}
		return &BackupStorageError{Err: fmt.Errorf("change the encryption password: %w", err)}
	}
	return nil
}

func (c *BackupCoordinator) createBackupRunWithDB(db *gorm.DB, triggerSource, userID string, repository *models.BackupRepository, protected bool) (*models.BackupRun, error) {
	run := &models.BackupRun{
		TriggerSource: triggerSource,
		Status:        models.BackupStatusPending,
		Protected:     protected,
		PluginID:      plugins.BackupPluginID,
		RepositoryID:  repository.ID,
	}
	if strings.TrimSpace(userID) != "" {
		run.CreatedBy = &userID
	}
	if err := db.Create(run).Error; err != nil {
		return nil, err
	}
	if err := notifyBackupQueued(db); err != nil {
		return nil, err
	}
	run.Repository = repository
	return run, nil
}

func normalizeBackupConfigInput(input BackupConfigInput, current *BackupConfig) BackupConfigInput {
	normalized := input
	normalized.Provider = firstNonEmpty(strings.TrimSpace(input.Provider), current.Provider)
	normalized.Bucket = firstNonEmpty(strings.TrimSpace(input.Bucket), current.Bucket)
	normalized.Endpoint = strings.TrimRight(firstNonEmpty(strings.TrimSpace(input.Endpoint), current.Endpoint), "/")
	normalized.Region = firstNonEmpty(strings.TrimSpace(input.Region), current.Region)
	normalized.Prefix = strings.Trim(strings.TrimSpace(firstNonEmpty(input.Prefix, current.Prefix, defaultBackupPrefix)), "/")
	if normalized.Prefix == "" {
		normalized.Prefix = defaultBackupPrefix
	}
	if normalized.ScheduleValue <= 0 {
		normalized.ScheduleValue = current.ScheduleValue
	}
	if normalized.ScheduleValue <= 0 {
		normalized.ScheduleValue = 24
	}
	normalized.ScheduleUnit = firstNonEmpty(strings.TrimSpace(input.ScheduleUnit), current.ScheduleUnit, defaultBackupScheduleUnit)
	if normalized.RetentionValue <= 0 {
		normalized.RetentionValue = current.RetentionValue
	}
	if normalized.RetentionValue <= 0 {
		normalized.RetentionValue = 30
	}
	normalized.RetentionUnit = firstNonEmpty(strings.TrimSpace(input.RetentionUnit), current.RetentionUnit, defaultBackupRetentionUnit)
	return normalized
}

func buildBackupConfigStatus(input BackupConfigInput, current *BackupConfig) plugins.ConfigStatus {
	accessKey := strings.TrimSpace(input.AccessKey)
	if accessKey == "" && current.AccessKeyConfigured {
		accessKey = "configured"
	}

	secretKey := strings.TrimSpace(input.SecretKey)
	if secretKey == "" && current.SecretKeyConfigured {
		secretKey = "configured"
	}

	return plugins.NewBackupObjectStoragePlugin().ConfigStatus(plugins.GlobalConfig{
		Public: map[string]interface{}{
			"provider":        input.Provider,
			"bucket":          input.Bucket,
			"endpoint":        input.Endpoint,
			"region":          input.Region,
			"prefix":          input.Prefix,
			"schedule_value":  input.ScheduleValue,
			"schedule_unit":   input.ScheduleUnit,
			"retention_value": input.RetentionValue,
			"retention_unit":  input.RetentionUnit,
		},
		Secrets: map[string]string{
			"access_key": accessKey,
			"secret_key": secretKey,
		},
	})
}

func addInterval(base time.Time, value int, unit string) time.Time {
	switch unit {
	case "hours":
		return base.Add(time.Duration(value) * time.Hour)
	case "days":
		return base.AddDate(0, 0, value)
	case "weeks":
		return base.AddDate(0, 0, value*7)
	case "months":
		return base.AddDate(0, value, 0)
	default:
		return base.Add(24 * time.Hour)
	}
}

// nextScheduledBackup returns the first slot after now, counted from the slot
// that was due rather than from when its backup finished, so the time of day
// does not drift. Slots missed while the server was down are skipped.
func nextScheduledBackup(due *time.Time, now time.Time, value int, unit string) time.Time {
	if due == nil {
		return addInterval(now, value, unit)
	}
	next := *due
	for !next.After(now) {
		next = addInterval(next, value, unit)
	}
	return next
}

func asIntValue(value interface{}, fallback int) int {
	switch typedValue := value.(type) {
	case int:
		if typedValue > 0 {
			return typedValue
		}
	case int64:
		if typedValue > 0 {
			return int(typedValue)
		}
	case float64:
		if int(typedValue) > 0 {
			return int(typedValue)
		}
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(typedValue))
		if err == nil && parsed > 0 {
			return parsed
		}
	}
	return fallback
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func WakeBackupWorkerForTests(db *gorm.DB) {
	_ = notifyBackupQueued(db)
}
