package services

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
)

// A restore replaces every application table, including some that describe the
// present rather than the content being rolled back: which archives exist in
// object storage, which credentials were revoked, and how backups are set up.
// Those facts are copied to carryover tables before pg_restore and merged back
// by shared initialization before the instance reopens.
//
// The tables are transient working copies whose columns follow the schema the
// restore started from, so they have no model or migration. The schema workflow
// guide documents this exception. pg_restore --clean only drops objects named in the dump, so
// they survive it, and a process that dies in between finishes the merge at
// its next startup. They exist only while a restore holds maintenance.
const (
	carriedBackupRuns     = "restore_carryover_backup_runs"
	carriedRestoreRuns    = "restore_carryover_restore_runs"
	carriedLiveSessions   = "restore_carryover_live_sessions"
	carriedLiveGrants     = "restore_carryover_live_agent_grants"
	carriedUnusedTokens   = "restore_carryover_unused_agent_tokens"
	carriedRevokedAPIKeys = "restore_carryover_revoked_api_keys"
	carriedRepositories   = "restore_carryover_backup_repositories"
	carriedBackupPlugin   = "restore_carryover_backup_plugin"
	carriedBackupConfig   = "restore_carryover_backup_config"
)

var restoreCarryoverTables = []struct{ name, query string }{
	{carriedBackupRuns, "SELECT * FROM public.backup_runs"},
	{carriedRestoreRuns, "SELECT * FROM public.restore_runs"},
	{carriedLiveSessions, "SELECT id FROM public.user_sessions WHERE revoked_at IS NULL"},
	{carriedLiveGrants, "SELECT id FROM public.agent_grants WHERE revoked_at IS NULL"},
	{carriedUnusedTokens, "SELECT id FROM public.agent_tokens WHERE used_at IS NULL"},
	{carriedRevokedAPIKeys, "SELECT id, revoked_at FROM public.site_api_keys WHERE revoked_at IS NOT NULL"},
	{carriedRepositories, "SELECT * FROM public.backup_repositories"},
	{carriedBackupPlugin, "SELECT id, enabled, enabled_at, disabled_at FROM public.plugins WHERE id = '" + plugins.BackupPluginID + "'"},
	{carriedBackupConfig, "SELECT * FROM public.plugin_configs WHERE plugin_id = '" + plugins.BackupPluginID + "'"},
}

// captureRestoreCarryover copies the state a restore must not roll back. The
// caller holds maintenance and StartupInitializationLock, so nothing changes
// the source tables or discards the copies before pg_restore runs.
func captureRestoreCarryover(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := dropRestoreCarryover(tx); err != nil {
			return err
		}
		for _, table := range restoreCarryoverTables {
			if err := tx.Exec("CREATE TABLE public." + table.name + " AS " + table.query).Error; err != nil {
				return fmt.Errorf("copy %s: %w", table.name, err)
			}
		}
		return nil
	})
}

func dropRestoreCarryover(tx *gorm.DB) error {
	for _, table := range restoreCarryoverTables {
		if err := tx.Exec("DROP TABLE IF EXISTS public." + table.name).Error; err != nil {
			return fmt.Errorf("drop %s: %w", table.name, err)
		}
	}
	return nil
}

// applyRestoreCarryover merges the copied state into the restored database and
// discards the copies. It does nothing when no restore is being finished, and
// only discards them when pg_restore rolled back.
func applyRestoreCarryover(db *gorm.DB) error {
	if err := applyNewServerRestore(db); err != nil {
		return err
	}
	var present bool
	if err := db.Raw("SELECT to_regclass(?) IS NOT NULL", "public."+carriedRestoreRuns).Scan(&present).Error; err != nil {
		return err
	}
	if !present {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// Every backup predates the restore that applies it, so the run behind
		// this restore is missing from the database only if pg_restore committed.
		var restoreRunIDs []string
		if err := tx.Raw(`SELECT carried.id FROM public.`+carriedRestoreRuns+` carried
			WHERE carried.status = ? AND NOT EXISTS (SELECT 1 FROM public.restore_runs run WHERE run.id = carried.id)`,
			models.RestoreStatusRunning).Scan(&restoreRunIDs).Error; err != nil {
			return err
		}
		if len(restoreRunIDs) > 0 {
			if err := mergeRestoreCarryover(tx, restoreRunIDs); err != nil {
				return err
			}
		}
		return dropRestoreCarryover(tx)
	})
}

func mergeRestoreCarryover(tx *gorm.DB, restoreRunIDs []string) error {
	now := time.Now().UTC()
	if err := mergeCarriedRepositories(tx); err != nil {
		return err
	}
	if err := mergeCarriedRuns(tx, "backup_runs", carriedBackupRuns); err != nil {
		return err
	}
	if err := mergeCarriedRuns(tx, "restore_runs", carriedRestoreRuns); err != nil {
		return err
	}
	for _, id := range restoreRunIDs {
		if err := completeRestoreRun(tx, id, now); err != nil {
			return err
		}
	}
	if err := failInterruptedRuns(tx, now); err != nil {
		return err
	}
	if err := reapplyRevocations(tx, now); err != nil {
		return err
	}
	return carryBackupSettings(tx)
}

// failInterruptedRuns ends runs copied from a backup. No job can be active
// then, and anything still marked so was in progress when the backup was taken
// and would otherwise block new jobs or run again.
func failInterruptedRuns(tx *gorm.DB, now time.Time) error {
	for _, model := range []interface{}{&models.BackupRun{}, &models.RestoreRun{}} {
		if err := tx.Model(model).Where("status IN ?", []string{models.BackupStatusPending, models.BackupStatusRunning}).
			Updates(map[string]interface{}{
				"status": models.BackupStatusFailed, "error_message": "interrupted: this run was in progress when the restored backup was taken",
				"completed_at": now, "phase": "", "locked_by": "", "locked_until": nil,
			}).Error; err != nil {
			return err
		}
	}
	return nil
}

// mergeCarriedRuns makes the carried row win for every run known before the
// restore. Runs known only to the restored backup are kept, because they may
// be the only reference to an archive in storage.
func mergeCarriedRuns(tx *gorm.DB, table, carried string) error {
	if err := tx.Exec("DELETE FROM public." + table + " WHERE id IN (SELECT id FROM public." + carried + ")").Error; err != nil {
		return fmt.Errorf("replace %s: %w", table, err)
	}
	return insertCarried(tx, table, carried, "")
}

// mergeCarriedRepositories updates rows in place, because restored runs refer
// to them.
func mergeCarriedRepositories(tx *gorm.DB) error {
	columns, err := carriedColumns(tx, "backup_repositories", carriedRepositories)
	if err != nil {
		return err
	}
	assignments := make([]string, len(columns))
	for i, column := range columns {
		assignments[i] = column + " = EXCLUDED." + column
	}
	return insertCarried(tx, "backup_repositories", carriedRepositories, " ON CONFLICT (id) DO UPDATE SET "+strings.Join(assignments, ", "))
}

func insertCarried(tx *gorm.DB, table, carried, onConflict string) error {
	columns, err := carriedColumns(tx, table, carried)
	if err != nil {
		return err
	}
	list := strings.Join(columns, ", ")
	if err := tx.Exec("INSERT INTO public." + table + " (" + list + ") SELECT " + list + " FROM public." + carried + onConflict).Error; err != nil {
		return fmt.Errorf("merge %s: %w", table, err)
	}
	return nil
}

// carriedColumns returns the quoted columns a table shares with its copy,
// which may come from an older schema than the one now running.
func carriedColumns(tx *gorm.DB, table, carried string) ([]string, error) {
	var columns []string
	if err := tx.Raw(`SELECT quote_ident(target.column_name)
		FROM information_schema.columns target
		JOIN information_schema.columns source USING (column_name)
		WHERE target.table_schema = 'public' AND target.table_name = ?
		  AND source.table_schema = 'public' AND source.table_name = ?`, table, carried).Scan(&columns).Error; err != nil {
		return nil, err
	}
	if len(columns) == 0 {
		return nil, fmt.Errorf("%s has no columns to merge", carried)
	}
	return columns, nil
}

// reapplyRevocations keeps a restore from reviving access that was withdrawn
// after the backup. A session or app connection that no longer exists ended
// too. An API key that no longer exists went with its deleted site, so it
// comes back with the site.
func reapplyRevocations(tx *gorm.DB, now time.Time) error {
	if err := tx.Model(&models.UserSession{}).
		Where("revoked_at IS NULL AND id NOT IN (SELECT id FROM public." + carriedLiveSessions + ")").
		Updates(revokedSessionUpdates(now)).Error; err != nil {
		return fmt.Errorf("end revoked sessions: %w", err)
	}
	if err := tx.Model(&models.AgentGrant{}).
		Where("revoked_at IS NULL AND id NOT IN (SELECT id FROM public." + carriedLiveGrants + ")").
		Updates(map[string]interface{}{"revoked_at": now, "revoked_reason": "revoked before a backup was restored"}).Error; err != nil {
		return fmt.Errorf("end revoked app connections: %w", err)
	}
	// Refresh tokens are single use, so one redeemed after the backup must not
	// become redeemable again.
	if err := tx.Exec("DELETE FROM public.agent_tokens WHERE used_at IS NULL AND id NOT IN (SELECT id FROM public." +
		carriedUnusedTokens + ")").Error; err != nil {
		return fmt.Errorf("discard used app tokens: %w", err)
	}
	if err := tx.Exec("UPDATE public.site_api_keys AS key SET revoked_at = carried.revoked_at FROM public." +
		carriedRevokedAPIKeys + " carried WHERE carried.id = key.id AND key.revoked_at IS NULL").Error; err != nil {
		return fmt.Errorf("revoke API keys: %w", err)
	}
	return nil
}

// carryBackupSettings keeps where backups go, how they are protected, and when
// the next one is due. An earlier password or bucket would put new backups
// where nobody expects them, and an earlier due date would start one at once.
func carryBackupSettings(tx *gorm.DB) error {
	if err := tx.Exec("UPDATE public.plugins AS plugin SET enabled = carried.enabled, enabled_at = carried.enabled_at, disabled_at = carried.disabled_at FROM public." +
		carriedBackupPlugin + " carried WHERE carried.id = plugin.id").Error; err != nil {
		return fmt.Errorf("keep the backup plugin state: %w", err)
	}
	if err := tx.Where("plugin_id = ?", plugins.BackupPluginID).Delete(&models.PluginConfig{}).Error; err != nil {
		return fmt.Errorf("replace backup settings: %w", err)
	}
	return insertCarried(tx, "plugin_configs", carriedBackupConfig, "")
}

// completeRestoreRun records a committed restore and its audit event once, in
// the database that is live afterwards. Safety backups of earlier restores
// lose their protection, so normal retention removes them.
func completeRestoreRun(tx *gorm.DB, id string, completedAt time.Time) error {
	result := tx.Model(&models.RestoreRun{}).
		Where("id = ? AND status = ?", id, models.RestoreStatusRunning).
		Updates(map[string]interface{}{
			"status": models.RestoreStatusSucceeded, "completed_at": completedAt,
			"phase": "", "progress_percent": jobFinishedProgress,
			"error_message": nil, "locked_by": "", "locked_until": nil,
		})
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}
	var run models.RestoreRun
	if err := tx.First(&run, "id = ?", id).Error; err != nil {
		return err
	}
	if err := tx.Model(&models.BackupRun{}).
		Where("trigger_source = ? AND protected AND id IS DISTINCT FROM ?", models.BackupTriggerPreRestore, run.PreRestoreBackupID).
		Update("protected", false).Error; err != nil {
		return err
	}
	return insertAuditEventKeepingReferences(tx, &models.AuditLog{
		ID: uuid.NewString(), CreatedAt: completedAt, UserID: run.TriggeredBy,
		Action: models.AuditActionRestore, EntityType: "backup", EntityID: run.BackupRunID,
		NewValues: models.JSONValue{Data: map[string]interface{}{
			"status": models.RestoreStatusSucceeded, "restore_run_id": run.ID, "pre_restore_backup_id": run.PreRestoreBackupID,
		}},
	})
}
