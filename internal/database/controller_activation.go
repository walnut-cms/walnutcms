package database

import (
	"errors"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"gorm.io/gorm"
)

// ActivateControllerRelease is a compare-and-swap on the database timeline and
// compatibility generation. A database-ahead process may start only for the
// exact build selected by the controller; ordinary image or Helm rollback
// cannot create this authorization.
func ActivateControllerRelease(db *gorm.DB, timelineID string, generation int64, version, commit, operationID string) error {
	if db == nil || timelineID == "" || generation < 1 || version == "" || commit == "" || operationID == "" {
		return errors.New("controller activation requires an exact release, timeline, generation, and operation")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL synchronous_commit = on").Error; err != nil {
			return err
		}
		result := tx.Model(&models.SchemaCompatibilityState{}).
			Where("id = ? AND timeline_id = ? AND generation = ?", "global", timelineID, generation).
			Updates(map[string]interface{}{
				"controller_release_version": version,
				"controller_build_commit":    commit,
				"controller_operation_id":    operationID,
				"generation":                 generation + 1,
				"updated_at":                 time.Now().UTC(),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("database compatibility generation changed before controller activation")
		}
		return nil
	})
}

// ReleaseControllerSelection lets this build start although the controller
// selected another one. Only an upgrade that an operator runs by hand calls it,
// while it holds the maintenance lease, which a controller operation excludes.
// The recorded schema still decides whether this build can use the database.
func ReleaseControllerSelection(db *gorm.DB) error {
	if db == nil {
		return errors.New("database is not connected")
	}
	// The first migration of a new database creates the table.
	if !db.Migrator().HasTable(&models.SchemaCompatibilityState{}) {
		return nil
	}
	runtimeRelease.RLock()
	version, commit := runtimeRelease.version, runtimeRelease.commit
	runtimeRelease.RUnlock()
	return db.Model(&models.SchemaCompatibilityState{}).
		Where("id = 'global' AND controller_operation_id <> ''").
		Where("controller_release_version <> ? OR controller_build_commit <> ?", version, commit).
		Updates(map[string]interface{}{
			"controller_release_version": "",
			"controller_build_commit":    "",
			"controller_operation_id":    "",
			"generation":                 gorm.Expr("generation + 1"),
			"updated_at":                 time.Now().UTC(),
		}).Error
}

// RequireFeatureActivation is called inside an admitted transaction immediately
// before a feature writes a one-way representation. A UI flag is not a grant.
func RequireFeatureActivation(tx *gorm.DB, feature string) error {
	var state models.SchemaCompatibilityState
	if err := tx.First(&state, "id = 'global'").Error; err != nil {
		return err
	}
	for _, active := range state.ActiveFeatures {
		if active == feature {
			return nil
		}
	}
	return errors.New("feature requires a separately confirmed release-controller activation")
}
