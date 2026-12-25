package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// HoldControllerMaintenance records an expiry-free fence before waiting for
// admitted work. Releasing the connection/barrier never reopens admission.
// The owner must explicitly verify the operation and clear its marker.
func HoldControllerMaintenance(ctx context.Context, databaseURL, owner string) (func(), error) {
	if databaseURL == "" || owner == "" {
		return nil, errors.New("controller maintenance requires a database and owner")
	}
	db, err := database.OpenWithPool(ctx, databaseURL, 4, 2, time.Hour, time.Minute)
	if err != nil {
		return nil, err
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	if err := ClaimControllerFence(db, owner); err != nil {
		_ = pool.Close()
		return nil, err
	}
	release, err := HoldRestoreTrafficBarrier(ctx, db)
	if err != nil {
		_ = pool.Close()
		return nil, err
	}
	var once sync.Once
	return func() { once.Do(func() { release(); _ = pool.Close() }) }, nil
}

// ClaimControllerFence cannot steal a recovery marker or interrupt an active
// backup/restore lease. The advisory lock is shared with maintenance leases.
func ClaimControllerFence(db *gorm.DB, owner string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", maintenanceAdvisoryLock).Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL synchronous_commit = on").Error; err != nil {
			return err
		}
		var marker models.RestoreRecoveryState
		err := tx.First(&marker, "id = ?", restoreRecoveryStateID).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if marker.RecoveryRequired && marker.Owner != owner {
			return fmt.Errorf("recovery is owned by %s", marker.Owner)
		}
		var lease models.InstanceState
		err = tx.First(&lease, "id = ?", instanceStateID).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if lease.MaintenanceMode && (lease.MaintenanceLeaseExpiresAt == nil || lease.MaintenanceLeaseExpiresAt.After(time.Now().UTC())) {
			return errors.New("another maintenance operation is active")
		}
		now := time.Now().UTC()
		marker = models.RestoreRecoveryState{ID: restoreRecoveryStateID, RecoveryRequired: true, Owner: owner,
			Reason: "Release controller operation requires verification", UpdatedAt: now}
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, UpdateAll: true}).Create(&marker).Error
	})
}

// Repairs inherit an existing controller fence and never clear it. Ordinary
// maintenance leases intentionally cannot enter while recovery is required.
func HoldSchemaRepairMaintenance(ctx context.Context, databaseURL string) (func(), error) {
	db, err := database.OpenWithPool(ctx, databaseURL, 1, 1, time.Minute, time.Minute)
	if err != nil {
		return nil, err
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	var marker models.RestoreRecoveryState
	err = db.First(&marker, "id = 'global'").Error
	_ = pool.Close()
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if marker.RecoveryRequired && strings.HasPrefix(marker.Owner, "release:") {
		return HoldControllerMaintenance(ctx, databaseURL, marker.Owner)
	}
	return HoldUpdateMaintenance(ctx, databaseURL)
}
