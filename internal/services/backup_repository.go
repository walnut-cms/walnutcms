package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/coordination"
	appcrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/restic"
)

const (
	// backupSnapshotHost replaces the server's name in every snapshot, so a
	// new container or server still builds on the previous backup.
	backupSnapshotHost = "walnutcms"
	backupSnapshotTag  = "walnutcms"
	backupGoneMessage  = "this backup is no longer in storage"
	// The folder inside the bucket when none is set.
	defaultBackupPrefix = "backups"
	// Deleting several backups in a row should reclaim their space once.
	backupPruneDelay = 10 * time.Minute
	// How long failed cleanup of a repository waits before it is tried again.
	backupCleanupRetry = time.Hour
	// How long the worker waits for a deletion in progress.
	backupRepositoryWait = 2 * time.Minute
)

var backupRepositoryLocation = func(repository *models.BackupRepository) string {
	return restic.S3Location(repository.Endpoint, repository.Bucket, repository.Prefix)
}

// SetBackupRepositoryLocationForTests replaces where repositories are stored.
func SetBackupRepositoryLocationForTests(location func(*models.BackupRepository) string) func() {
	previous := backupRepositoryLocation
	backupRepositoryLocation = location
	return func() { backupRepositoryLocation = previous }
}

// findBackupRepository returns the repository at a configured location, or nil
// when nothing has been saved for it.
func findBackupRepository(db *gorm.DB, cfg *BackupConfig) (*models.BackupRepository, error) {
	var repository models.BackupRepository
	err := db.Where("provider = ? AND endpoint = ? AND bucket = ? AND prefix = ?", cfg.Provider, cfg.Endpoint, cfg.Bucket, cfg.Prefix).
		Take(&repository).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &repository, nil
}

func resticRepository(record *models.BackupRepository) (restic.Repository, error) {
	location := BackupLocation{Provider: record.Provider, Endpoint: record.Endpoint, Bucket: record.Bucket, Prefix: record.Prefix, Region: record.Region}
	for _, secret := range []struct {
		encrypted string
		target    *string
	}{
		{record.AccessKeyEncrypted, &location.AccessKey},
		{record.SecretKeyEncrypted, &location.SecretKey},
		{record.PasswordEncrypted, &location.Password},
	} {
		value, err := appcrypto.DecryptString(secret.encrypted)
		if err != nil {
			return restic.Repository{}, fmt.Errorf("the saved backup credentials cannot be read with this APP_ENCRYPTION_KEY; save the backup settings again: %w", err)
		}
		*secret.target = value
	}
	return location.Repository(), nil
}

// BackupLocation is where a repository is and how to open it, for commands
// that run before the database holds any settings.
type BackupLocation struct {
	Provider, Endpoint, Bucket, Prefix, Region string
	AccessKey, SecretKey, Password             string
}

// Repository opens the location the way saved settings are opened.
func (location BackupLocation) Repository() restic.Repository {
	record := &models.BackupRepository{
		Provider: location.Provider, Bucket: location.Bucket,
		Endpoint: strings.TrimRight(strings.TrimSpace(location.Endpoint), "/"),
		Prefix:   strings.Trim(strings.TrimSpace(location.Prefix), "/"),
	}
	if record.Prefix == "" {
		record.Prefix = defaultBackupPrefix
	}
	region := location.Region
	if region == "" && record.Provider == string(models.StorageProviderR2) {
		region = "auto"
	}
	return restic.Repository{
		Location: backupRepositoryLocation(record), Region: region,
		AccessKey: location.AccessKey, SecretKey: location.SecretKey, Password: location.Password,
	}
}

// holdBackupRepositories makes this process the only one working with backup
// repositories, and keeps stored files in place meanwhile. ErrLockHeld from
// another process lasting longer than wait becomes ErrBackupJobRunning.
func holdBackupRepositories(ctx context.Context, db *gorm.DB, wait time.Duration) (context.Context, func(), error) {
	heldCtx, release, err := coordination.TryHoldAdvisoryLock(ctx, db, coordination.BackupRepositoryLock, wait)
	if errors.Is(err, coordination.ErrLockHeld) {
		return nil, nil, ErrBackupJobRunning
	}
	return heldCtx, release, err
}

// openBackupRepository opens an existing repository for reading. It settles a
// password change that was interrupted, so record may be updated.
func openBackupRepository(ctx context.Context, record *models.BackupRepository) (restic.Repository, error) {
	repository, err := resticRepository(record)
	if err != nil {
		return repository, err
	}
	err = repository.Open(ctx)
	if !record.PasswordChangePending {
		return repository, err
	}
	switch {
	case err == nil:
		// The change never reached the repository.
		return repository, settleBackupPassword(record, record.PasswordEncrypted)
	case errors.Is(err, restic.ErrWrongPassword):
		pending, decryptErr := appcrypto.DecryptString(record.PendingPasswordEncrypted)
		if decryptErr != nil {
			return repository, decryptErr
		}
		repository.Password = pending
		if pendingErr := repository.Open(ctx); pendingErr != nil {
			return repository, err
		}
		return repository, settleBackupPassword(record, record.PendingPasswordEncrypted)
	default:
		return repository, err
	}
}

// settleBackupPassword records the password that opens a repository and ends
// any pending change.
func settleBackupPassword(record *models.BackupRepository, encrypted string) error {
	record.PasswordEncrypted = encrypted
	record.PendingPasswordEncrypted = ""
	record.PasswordChangePending = false
	record.Encrypted = encrypted != ""
	return database.GetDB().Model(&models.BackupRepository{}).Where("id = ?", record.ID).Updates(map[string]interface{}{
		"password_encrypted": encrypted, "pending_password_encrypted": "", "password_change_pending": false,
	}).Error
}

// backupStorageGone reports that a bucket or repository was removed outside
// WalnutCMS, together with every backup in it.
func backupStorageGone(err error) bool {
	return errors.Is(err, restic.ErrNoRepository) || errors.Is(err, restic.ErrNoBucket)
}

// changeBackupRepository opens a repository and runs work that writes to it.
// With create set, a repository that does not exist is made first. The caller
// holds the repository lock.
func (c *BackupCoordinator) changeBackupRepository(ctx context.Context, record *models.BackupRepository, create bool, work func(restic.Repository) error) error {
	host, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("read host name: %w", err)
	}
	repository, err := openBackupRepository(ctx, record)
	missing := errors.Is(err, restic.ErrNoRepository)
	if err != nil && !(missing && create) {
		return err
	}

	// LockHost stays set unless everything below succeeds, so the next change
	// repairs whatever a crash or a failure left behind.
	interruptedHost := record.LockHost
	if err := updateBackupRepository(record, map[string]interface{}{"lock_host": host}); err != nil {
		return err
	}
	if missing {
		if err := repository.Init(ctx); err != nil {
			return err
		}
	} else if interruptedHost != "" {
		if err := repairInterruptedRepository(ctx, repository, interruptedHost, host); err != nil {
			return fmt.Errorf("repair the backup repository after an interruption: %w", err)
		}
	}
	if missing || interruptedHost != "" || record.InitializedAt == nil {
		if err := c.syncBackupHistory(ctx, record, repository); err != nil {
			return fmt.Errorf("read the backup history in storage: %w", err)
		}
		now := time.Now().UTC()
		record.InitializedAt = &now
		if err := updateBackupRepository(record, map[string]interface{}{"initialized_at": now}); err != nil {
			return err
		}
	}
	if err := work(repository); err != nil {
		return err
	}
	return updateBackupRepository(record, map[string]interface{}{"lock_host": ""})
}

func updateBackupRepository(record *models.BackupRepository, updates map[string]interface{}) error {
	return database.GetDB().Model(&models.BackupRepository{}).Where("id = ?", record.ID).Updates(updates).Error
}

// repairInterruptedRepository removes locks left by a restic process of this
// installation that was killed. Containers get a new host name when they are
// recreated, so restic alone would treat such a lock as live for 30 minutes.
// A lock from any other host may belong to a running server and is respected.
func repairInterruptedRepository(ctx context.Context, repository restic.Repository, ownHosts ...string) error {
	hosts, err := repository.LockHosts(ctx)
	if err != nil {
		return err
	}
	ours := true
	for _, host := range hosts {
		if host != ownHosts[0] && host != ownHosts[1] {
			ours = false
		}
	}
	if len(hosts) > 0 {
		if err := repository.Unlock(ctx, ours); err != nil {
			return err
		}
	}
	return repository.RepairIndex(ctx)
}

// syncBackupHistory makes the recorded backups match what a repository holds.
// Backups this database does not know, such as those from before it was lost,
// are added to the history.
func (c *BackupCoordinator) syncBackupHistory(ctx context.Context, record *models.BackupRepository, repository restic.Repository) error {
	snapshots, err := repository.Snapshots(ctx, backupSnapshotTag)
	if err != nil {
		return err
	}
	cfg, err := c.GetConfig()
	if err != nil {
		return err
	}
	db := database.GetDB().WithContext(ctx)
	var known []models.BackupRun
	if err := db.Select("id", "status", "repository_id", "snapshot_id").Find(&known).Error; err != nil {
		return err
	}
	runs := make(map[string]models.BackupRun, len(known))
	for _, run := range known {
		runs[run.ID] = run
	}

	stored := make(map[string]bool, len(snapshots))
	var leftovers []string
	for _, snapshot := range snapshots {
		stored[snapshot.ID] = true
		imported, ok := backupRunFromSnapshot(snapshot)
		if !ok {
			continue
		}
		run, found := runs[imported.ID]
		if found {
			switch run.Status {
			case models.BackupStatusPending, models.BackupStatusRunning, models.BackupStatusFailed:
				// The run stopped before it could record this snapshot.
				leftovers = append(leftovers, snapshot.ID)
			}
			continue
		}
		imported.RepositoryID = record.ID
		// Counted from now, so connecting to older backups never expires them
		// right away.
		expires := addInterval(time.Now().UTC(), cfg.RetentionValue, cfg.RetentionUnit)
		imported.RetentionExpiresAt = &expires
		if err := db.Create(&imported).Error; err != nil {
			return err
		}
	}
	if err := repository.Forget(ctx, leftovers...); err != nil {
		return err
	}
	for _, run := range known {
		if run.RepositoryID != record.ID || run.Status != models.BackupStatusSucceeded || stored[run.SnapshotID] {
			continue
		}
		if err := db.Model(&models.BackupRun{}).Where("id = ?", run.ID).Updates(map[string]interface{}{
			"status": models.BackupStatusDeleted, "error_message": backupGoneMessage,
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

// Snapshot tags carry what the history needs, so it can be rebuilt from the
// repository alone.
func backupSnapshotTags(run *models.BackupRun) []string {
	return []string{
		backupSnapshotTag,
		"run:" + run.ID,
		"trigger:" + run.TriggerSource,
		"schema:" + strconv.FormatInt(run.SchemaVersion, 10),
		"sites:" + strconv.Itoa(run.SiteCount),
		"assets:" + strconv.Itoa(run.AssetCount),
		"missing:" + strconv.Itoa(run.MissingFileCount),
		"database:" + strconv.FormatInt(run.DatabaseSizeBytes, 10),
	}
}

// backupRunFromSnapshot rebuilds the history entry of a snapshot. It reports
// false for snapshots WalnutCMS did not make.
func backupRunFromSnapshot(snapshot restic.Snapshot) (models.BackupRun, bool) {
	values := make(map[string]string, len(snapshot.Tags))
	for _, tag := range snapshot.Tags {
		name, value, _ := strings.Cut(tag, ":")
		values[name] = value
	}
	if _, ours := values[backupSnapshotTag]; !ours || uuid.Validate(values["run"]) != nil {
		return models.BackupRun{}, false
	}
	number := func(name string) int64 {
		value, _ := strconv.ParseInt(values[name], 10, 64)
		return value
	}
	completed := snapshot.Time.UTC()
	run := models.BackupRun{
		ID: values["run"], TriggerSource: values["trigger"], Status: models.BackupStatusSucceeded,
		PluginID: plugins.BackupPluginID, SnapshotID: snapshot.ID, ProgressPercent: 100,
		TotalSizeBytes: snapshot.Summary.TotalBytes, StoredSizeBytes: snapshot.Summary.AddedBytes,
		DatabaseSizeBytes: number("database"), SiteCount: int(number("sites")), AssetCount: int(number("assets")),
		MissingFileCount: int(number("missing")), SchemaVersion: number("schema"),
		StartedAt: &completed, CompletedAt: &completed, CreatedAt: completed,
	}
	switch run.TriggerSource {
	case models.BackupTriggerScheduled, models.BackupTriggerManual, models.BackupTriggerPreRestore:
	default:
		run.TriggerSource = models.BackupTriggerManual
	}
	return run, true
}

// changeBackupPassword replaces the password of a repository, or only records
// it while the repository has not been used.
func (c *BackupCoordinator) changeBackupPassword(ctx context.Context, record *models.BackupRepository, password string) error {
	encrypted, err := appcrypto.EncryptString(password)
	if err != nil {
		return fmt.Errorf("encrypt backup password: %w", err)
	}
	if record.InitializedAt == nil {
		return settleBackupPassword(record, encrypted)
	}
	heldCtx, release, err := holdBackupRepositories(ctx, database.GetDB(), 0)
	if err != nil {
		return err
	}
	defer release()
	err = c.changeBackupRepository(heldCtx, record, false, func(repository restic.Repository) error {
		if repository.Password == password {
			return nil
		}
		if err := updateBackupRepository(record, map[string]interface{}{
			"pending_password_encrypted": encrypted, "password_change_pending": true,
		}); err != nil {
			return err
		}
		if err := repository.ChangePassword(heldCtx, password); err != nil {
			return err
		}
		return settleBackupPassword(record, encrypted)
	})
	if backupStorageGone(err) {
		return settleBackupPassword(record, encrypted)
	}
	return err
}

// cleanRepositories removes expired backups and reclaims the space of removed
// ones. Only the worker calls it, between jobs.
func (c *BackupCoordinator) cleanRepositories(ctx context.Context) error {
	if time.Now().Before(c.cleanupRetryAt) {
		return nil
	}
	expiring, err := c.backupsEnabled()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	query := database.GetDB().WithContext(ctx).Where("prune_requested_at <= ?", now.Add(-backupPruneDelay))
	if expiring {
		query = query.Or("id IN (?)", expiredBackups(database.GetDB().Model(&models.BackupRun{}), now).Select("repository_id"))
	}
	var repositories []models.BackupRepository
	if err := query.Find(&repositories).Error; err != nil || len(repositories) == 0 {
		return err
	}
	heldCtx, release, err := holdBackupRepositories(ctx, database.GetDB(), 0)
	if errors.Is(err, ErrBackupJobRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release()

	// One repository that cannot be reached must not stop the others.
	var failures []error
	for i := range repositories {
		record := &repositories[i]
		err := c.changeBackupRepository(heldCtx, record, false, func(repository restic.Repository) error {
			if expiring {
				if err := c.forgetExpiredBackups(heldCtx, record, repository); err != nil {
					return err
				}
			}
			if record.PruneRequestedAt == nil || record.PruneRequestedAt.After(now.Add(-backupPruneDelay)) {
				return nil
			}
			if err := repository.Prune(heldCtx); err != nil {
				return err
			}
			return updateBackupRepository(record, map[string]interface{}{"prune_requested_at": nil})
		})
		if backupStorageGone(err) {
			err = forgetBackupStorage(record)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("clean up backups in %s: %w", record.Bucket, err))
		}
	}
	if len(failures) > 0 && ctx.Err() == nil {
		c.cleanupRetryAt = time.Now().Add(backupCleanupRetry)
	}
	return errors.Join(failures...)
}

func forgetBackupStorage(record *models.BackupRepository) error {
	if err := database.GetDB().Model(&models.BackupRun{}).
		Where("repository_id = ? AND status = ?", record.ID, models.BackupStatusSucceeded).
		Updates(map[string]interface{}{"status": models.BackupStatusDeleted, "error_message": backupGoneMessage}).Error; err != nil {
		return err
	}
	return updateBackupRepository(record, map[string]interface{}{"prune_requested_at": nil})
}

// expiredBackups selects backups past their retention that no restore needs.
func expiredBackups(db *gorm.DB, now time.Time) *gorm.DB {
	return db.Where("status = ? AND protected = ? AND retention_expires_at <= ?", models.BackupStatusSucceeded, false, now).
		Where("id NOT IN (SELECT backup_run_id FROM restore_runs WHERE status IN ?)",
			[]string{models.RestoreStatusPending, models.RestoreStatusRunning})
}

// forgetExpiredBackups holds the queue lock while it works, so no restore of
// an expired backup can be accepted between the check and the removal.
func (c *BackupCoordinator) forgetExpiredBackups(ctx context.Context, record *models.BackupRepository, repository restic.Repository) error {
	return c.withQueueLock(func(tx *gorm.DB) error {
		var expired []models.BackupRun
		if err := expiredBackups(tx, time.Now().UTC()).Where("repository_id = ?", record.ID).Find(&expired).Error; err != nil || len(expired) == 0 {
			return err
		}
		return forgetBackups(ctx, tx, record, repository, expired)
	})
}

func forgetBackups(ctx context.Context, tx *gorm.DB, record *models.BackupRepository, repository restic.Repository, runs []models.BackupRun) error {
	var snapshotIDs, runIDs []string
	for _, run := range runs {
		runIDs = append(runIDs, run.ID)
		if run.SnapshotID != "" {
			snapshotIDs = append(snapshotIDs, run.SnapshotID)
		}
	}
	if err := repository.Forget(ctx, snapshotIDs...); err != nil {
		return err
	}
	if len(snapshotIDs) > 0 && record.PruneRequestedAt == nil {
		now := time.Now().UTC()
		record.PruneRequestedAt = &now
		// Not part of tx, which must not hold the repository's row.
		if err := updateBackupRepository(record, map[string]interface{}{"prune_requested_at": now}); err != nil {
			return err
		}
	}
	return tx.Model(&models.BackupRun{}).Where("id IN ?", runIDs).Update("status", models.BackupStatusDeleted).Error
}

func (c *BackupCoordinator) DeleteBackup(ctx context.Context, id string) error {
	run, err := c.GetBackup(id)
	if err != nil {
		return err
	}
	switch run.Status {
	case models.BackupStatusDeleted:
		return nil
	case models.BackupStatusPending, models.BackupStatusRunning:
		return ErrBackupJobRunning
	case models.BackupStatusFailed:
		return database.GetDB().Model(&models.BackupRun{}).
			Where("id = ? AND status = ?", run.ID, models.BackupStatusFailed).Update("status", models.BackupStatusDeleted).Error
	}
	heldCtx, release, err := holdBackupRepositories(ctx, database.GetDB(), 2*time.Second)
	if err != nil {
		return err
	}
	defer release()
	// The queue lock keeps a restore of this backup from being accepted while
	// it is removed.
	return c.withQueueLock(func(tx *gorm.DB) error {
		var restoring int64
		if err := tx.Model(&models.RestoreRun{}).
			Where("backup_run_id = ? AND status IN ?", run.ID, []string{models.RestoreStatusPending, models.RestoreStatusRunning}).
			Count(&restoring).Error; err != nil {
			return err
		}
		if restoring > 0 {
			return ErrBackupJobRunning
		}
		err := c.changeBackupRepository(heldCtx, run.Repository, false, func(repository restic.Repository) error {
			return forgetBackups(heldCtx, tx, run.Repository, repository, []models.BackupRun{*run})
		})
		if backupStorageGone(err) {
			return forgetBackupStorage(run.Repository)
		}
		if err != nil {
			slog.Warn("Failed to delete a backup", "backup_id", run.ID, "error", err)
			return &BackupStorageError{Err: err}
		}
		return nil
	})
}
