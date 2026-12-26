package services

import (
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/coordination"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
)

// SharedInitializer reconciles database state that is derived from the running
// binary rather than migrations alone. It runs at process startup and again
// after a restore replaces the database with an older snapshot.
type SharedInitializer struct {
	EnsureSystemRoles func(*gorm.DB) error
	SyncPlugins       func() error
}

// Run serializes initialization against other starting processes and restores.
// lockDB must provide a dedicated connection because the initialization work
// uses the application pool independently.
func (i SharedInitializer) Run(lockDB, db *gorm.DB) error {
	if lockDB == nil {
		return fmt.Errorf("shared initialization database is unavailable")
	}
	return coordination.WithAdvisoryLock(lockDB, coordination.StartupInitializationLock, func() error {
		return i.runWithLockHeld(db)
	})
}

// runWithLockHeld performs initialization after the caller has acquired
// StartupInitializationLock. Restore and migration operations use this to hold
// one lock continuously across database replacement or DDL and reconciliation.
func (i SharedInitializer) runWithLockHeld(db *gorm.DB) error {
	return i.runWithLockHeldBeforeRecoveryClear(db, nil)
}

func (i SharedInitializer) runWithLockHeldBeforeRecoveryClear(db *gorm.DB, beforeRecoveryClear func() error) error {
	if db == nil {
		return fmt.Errorf("shared initialization database is unavailable")
	}
	if i.EnsureSystemRoles == nil || i.SyncPlugins == nil {
		return fmt.Errorf("shared initialization callbacks are incomplete")
	}
	ahead, err := database.DatabaseAheadOfRuntime(db)
	if err != nil {
		return err
	}
	// Defaults are already initialized by the newer release. An older binary
	// must not rewrite its roles, workflows, or content definitions on startup.
	if !ahead {
		if err := i.EnsureSystemRoles(db); err != nil {
			return fmt.Errorf("reconcile system roles: %w", err)
		}
		if err := BootstrapAllSites(db); err != nil {
			return fmt.Errorf("bootstrap site defaults: %w", err)
		}
		if err := BackfillSiteCredentialEncryptionWithDB(db); err != nil {
			return fmt.Errorf("encrypt legacy site credentials: %w", err)
		}
	}
	if err := i.SyncPlugins(); err != nil {
		return fmt.Errorf("synchronize plugin registry: %w", err)
	}
	if !ahead {
		if err := saveEmailVerificationDefault(db); err != nil {
			return fmt.Errorf("save email verification default: %w", err)
		}
	}
	// Finishes a restore, including one whose process died after the database
	// was replaced.
	if err := applyRestoreCarryover(db); err != nil {
		return fmt.Errorf("keep current state across the restore: %w", err)
	}
	if beforeRecoveryClear != nil {
		if err := beforeRecoveryClear(); err != nil {
			return fmt.Errorf("finalize shared initialization: %w", err)
		}
	}
	if err := ClearRestoreMaintenanceRecovery(db); err != nil {
		return fmt.Errorf("clear maintenance recovery: %w", err)
	}
	return nil
}

// saveEmailVerificationDefault stores require_email_verification when no value
// was ever saved. Earlier releases required verification by default, so an
// installation whose email plugin has worked keeps requiring it. Storing the
// value also keeps email being set up later from changing it.
func saveEmailVerificationDefault(db *gorm.DB) error {
	var stored int64
	if err := db.Model(&models.Setting{}).Where("key = ?", settingRequireEmailVerification).Count(&stored).Error; err != nil {
		return err
	}
	if stored > 0 {
		return nil
	}
	required := DefaultRequireEmailVerification
	if manager := plugins.Get(); manager != nil {
		hasRun, err := manager.EmailHasRun()
		if err != nil && !errors.Is(err, plugins.ErrNotFound) {
			return err
		}
		if hasRun {
			required = true
		}
	}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.Setting{
		Key:   settingRequireEmailVerification,
		Value: models.JSONValue{Data: required},
	}).Error
}
