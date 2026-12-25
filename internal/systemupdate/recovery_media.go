package systemupdate

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/restic"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

// RecoveryMedia is the snapshot of local media files that a recovery point
// restores. Files of sites on S3 or R2 are not copied: they stay in their
// buckets, which updates and rollbacks never change.
type RecoveryMedia struct {
	// Directory is where LOCAL_STORAGE_DIR is kept inside the snapshot.
	Directory  string `json:"directory"`
	SnapshotID string `json:"snapshot_id"`
	Files      int    `json:"files"`
	// Missing counts files the database referenced that were not on disk.
	Missing int `json:"missing"`
}

const (
	// One repository holds the media of every recovery point, so each point
	// uploads only files that changed since the previous one.
	recoveryMediaPrefix = "recovery/media"
	recoveryMediaHost   = "walnutcms-controller"
	recoveryMediaTag    = "walnutcms-recovery"
)

// recoveryMediaRepository is kept beside the recovery archives and encrypted
// with the same recovery key.
func (a *Agent) recoveryMediaRepository() (restic.Repository, error) {
	key, err := recoveryEncryptionKey(a.config.NativeEnvFile)
	if err != nil {
		return restic.Repository{}, err
	}
	password := hex.EncodeToString(key)
	if a.localRecoveryStorage() {
		return restic.Repository{Location: filepath.Join(a.config.StateDir, "recovery", "media"), Password: password}, nil
	}
	settings, err := a.recoveryStorage()
	if err != nil {
		return restic.Repository{}, err
	}
	endpoint, region := settings.endpoint, settings.region
	switch {
	case endpoint == "" && region != "":
		endpoint = "https://s3." + region + ".amazonaws.com"
	case endpoint == "":
		endpoint = "https://s3.amazonaws.com"
	}
	if region == "" && settings.provider == string(storage.ProviderR2) {
		region = "auto"
	}
	return restic.Repository{
		Location:  restic.S3Location(endpoint, settings.bucket, recoveryMediaPrefix),
		AccessKey: settings.accessKey, SecretKey: settings.secretKey, Region: region, Password: password,
	}, nil
}

// openRecoveryMediaRepository opens the repository, creating it on first use.
// Locks of an interrupted controller run are removed; the operation lock makes
// this controller the only writer.
func openRecoveryMediaRepository(ctx context.Context, repository restic.Repository) error {
	err := repository.Open(ctx)
	if errors.Is(err, restic.ErrNoRepository) {
		err = repository.Init(ctx)
	}
	if err != nil {
		return err
	}
	return repository.Unlock(ctx, false)
}

// localMediaDirectory returns the local storage directory, or "" when the
// controller cannot reach it, as on Kubernetes. Those files stay on their
// volume, which an update or rollback does not touch, so they are left out with
// a warning instead of blocking the operation.
func (a *Agent) localMediaDirectory() string {
	if err := a.configureLocalStorage(); err != nil {
		slog.Warn("Local media files are not reachable from the release controller; they stay on their volume and are left out of this operation", "error", err)
		return ""
	}
	// Restic stores a symbolic link as a link, not what it points to.
	directory, err := filepath.EvalSymlinks(storage.LocalDirectory())
	if err != nil {
		slog.Warn("Local media files are not reachable from the release controller; they stay on their volume and are left out of this operation", "error", err)
		return ""
	}
	return directory
}

// snapshotLocalMedia adds the local media files to the recovery point. Only
// files that changed since an earlier point are uploaded.
func (a *Agent) snapshotLocalMedia(ctx context.Context, db *gorm.DB, point *RecoveryPoint) error {
	total, _, err := services.CountLocalMedia(ctx, db, "")
	if err != nil || total == 0 {
		return err
	}
	directory := a.localMediaDirectory()
	if directory == "" {
		return nil
	}
	_, missing, err := services.CountLocalMedia(ctx, db, directory)
	if err != nil {
		return err
	}
	if err := restic.CheckVersion(ctx); err != nil {
		return fmt.Errorf("local media files need restic: %w", err)
	}
	repository, err := a.recoveryMediaRepository()
	if err != nil {
		return err
	}
	if err := openRecoveryMediaRepository(ctx, repository); err != nil {
		return fmt.Errorf("open the recovery media repository: %w", err)
	}
	summary, err := repository.BackupAll(ctx, restic.BackupRequest{
		Dir: directory, Paths: []string{directory}, Excludes: storage.LocalTemporaryPatterns,
		Tags: []string{recoveryMediaTag, "operation:" + point.OperationID}, Host: recoveryMediaHost,
	})
	if err != nil {
		return fmt.Errorf("snapshot local media files: %w", err)
	}
	if missing > 0 {
		slog.Warn("Recovery point leaves out local media files that are missing from disk", "operation_id", point.OperationID, "missing", missing)
	}
	point.Media = &RecoveryMedia{
		Directory: restic.SnapshotPath(directory), SnapshotID: summary.SnapshotID,
		Files: total - missing, Missing: missing,
	}
	return nil
}

// verifyRecoveryMedia checks that the snapshot holds every local file the
// restored database references, apart from those already missing.
func (a *Agent) verifyRecoveryMedia(ctx context.Context, db *gorm.DB, point RecoveryPoint) error {
	if point.Media == nil {
		return nil
	}
	repository, err := a.recoveryMediaRepository()
	if err != nil {
		return err
	}
	stored, err := repository.Files(ctx, point.Media.SnapshotID, point.Media.Directory)
	if err != nil {
		return fmt.Errorf("list the recovery media snapshot: %w", err)
	}
	absent := 0
	if err := services.LocalMediaFiles(ctx, db, func(relative string) error {
		if !stored[relative] {
			absent++
		}
		return nil
	}); err != nil {
		return err
	}
	if absent != point.Media.Missing {
		return fmt.Errorf("recovery media snapshot lacks %d files the database references", absent-point.Media.Missing)
	}
	return nil
}

// restoreLocalMedia puts the files of a recovery point back into local
// storage. Storage keys are never reused, so this only adds files that were
// deleted since; files added since are kept.
func (a *Agent) restoreLocalMedia(ctx context.Context, point RecoveryPoint) error {
	if point.Media == nil {
		return nil
	}
	directory := a.localMediaDirectory()
	if directory == "" {
		return errors.New("the local storage directory of this recovery point is not reachable")
	}
	repository, err := a.recoveryMediaRepository()
	if err != nil {
		return err
	}
	if err := repository.Open(ctx); err != nil {
		return fmt.Errorf("open the recovery media repository: %w", err)
	}
	if err := repository.Restore(ctx, point.Media.SnapshotID, point.Media.Directory, directory, nil); err != nil {
		return fmt.Errorf("restore local media files: %w", err)
	}
	return nil
}

// verifyRestoredMedia checks that the local files a restored database
// references are still on disk.
func (a *Agent) verifyRestoredMedia(ctx context.Context, db *gorm.DB, point RecoveryPoint) error {
	if point.Media == nil {
		return nil
	}
	directory := a.localMediaDirectory()
	if directory == "" {
		return errors.New("the local storage directory of this recovery point is not reachable")
	}
	_, missing, err := services.CountLocalMedia(ctx, db, directory)
	if err != nil {
		return err
	}
	if missing > point.Media.Missing {
		return fmt.Errorf("%d local media files of the reviewed candidate were removed before activation", missing-point.Media.Missing)
	}
	return nil
}

// recoveryLocalMediaBytes is the size of the local media files that a recovery
// point snapshots.
func recoveryLocalMediaBytes(ctx context.Context, db *gorm.DB) (int64, error) {
	var size int64
	err := db.WithContext(ctx).Raw(`SELECT
		(SELECT COALESCE(sum(size_bytes),0) FROM assets WHERE storage_provider = @provider AND deletion_pending = false) +
		(SELECT COALESCE(sum(size_bytes),0) FROM asset_variants WHERE storage_provider = @provider AND status = @ready AND deletion_pending = false)`,
		map[string]any{"provider": string(models.StorageProviderLocal), "ready": models.AssetVariantStatusReady}).Scan(&size).Error
	return size, err
}
