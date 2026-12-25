package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

func manifestToMap(manifest pluginmanifest.Manifest) (models.JSONMap, error) {
	return encodeJSONMap(manifest)
}

func encodeJSONMap(value interface{}) (models.JSONMap, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	result := models.JSONMap{}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func decodeJSONMap(raw models.JSONMap, target interface{}) error {
	data, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

// sidecarManifest reads the stored manifest of a sidecar. It is normalized
// again so a row edited outside the installer can never widen what runs.
func sidecarManifest(record models.Plugin) (pluginmanifest.Manifest, error) {
	if record.Kind != string(models.PluginKindSidecar) {
		return pluginmanifest.Manifest{}, ErrNotSidecar
	}
	var manifest pluginmanifest.Manifest
	if err := decodeJSONMap(record.Manifest, &manifest); err != nil {
		return pluginmanifest.Manifest{}, err
	}
	normalized, err := pluginmanifest.Normalize(manifest)
	if err != nil {
		return pluginmanifest.Manifest{}, err
	}
	if normalized.ID != record.ID {
		return pluginmanifest.Manifest{}, fmt.Errorf("%w: stored manifest id %q does not match plugin %q", pluginmanifest.ErrInvalid, normalized.ID, record.ID)
	}
	return normalized, nil
}

func loadSidecar(db *gorm.DB, id string) (*models.Plugin, error) {
	var record models.Plugin
	if err := db.First(&record, "id = ?", strings.TrimSpace(id)).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if record.Kind != string(models.PluginKindSidecar) || !record.Managed {
		return nil, ErrNotSidecar
	}
	return &record, nil
}

// ApproveSidecarInput is a super admin's decision on a sidecar's permission
// request. Permissions must equal the plugin's current request so an update
// that lands while the admin reads the dialog cannot be approved unseen.
type ApproveSidecarInput struct {
	PluginID    string
	Permissions []string
	ApprovedBy  string
	// Enable also turns the plugin on once approved.
	Enable bool
}

// ApproveSidecar grants a sidecar every permission it requests. Approval is
// all or nothing: a plugin either gets its full request or does not run.
func (m *Manager) ApproveSidecar(ctx context.Context, input ApproveSidecarInput) (*Detail, error) {
	approvedBy := strings.TrimSpace(input.ApprovedBy)
	if approvedBy == "" {
		return nil, fmt.Errorf("%w: approver is required", ErrApprovalMismatch)
	}
	decided, err := pluginmanifest.NormalizePermissions(input.Permissions)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrApprovalMismatch, err)
	}

	err = database.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var record models.Plugin
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&record, "id = ?", strings.TrimSpace(input.PluginID)).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if record.Kind != string(models.PluginKindSidecar) || !record.Managed {
			return ErrNotSidecar
		}
		requested := []string(record.RequestedPermissions)
		if !slices.Equal(requested, decided) {
			return fmt.Errorf("%w: the plugin now requests %s", ErrApprovalMismatch, describePermissionList(requested))
		}
		now := time.Now()
		updates := map[string]interface{}{
			"approval_state":      models.PluginApprovalApproved,
			"granted_permissions": models.JSONStringSlice(requested),
			"approved_at":         now,
			"approved_by":         approvedBy,
			"updated_at":          now,
		}
		if input.Enable {
			updates["enabled"] = true
			updates["enabled_at"] = now
			updates["disabled_at"] = nil
			updates["consecutive_failures"] = 0
			updates["next_retry_at"] = nil
			updates["last_error"] = nil
		}
		return tx.Model(&models.Plugin{}).Where("id = ?", record.ID).Updates(updates).Error
	})
	if err != nil {
		return nil, err
	}
	slog.Info("Sidecar plugin approved", "plugin_id", input.PluginID, "permissions", decided, "approved_by", approvedBy)
	return m.Detail(input.PluginID)
}

// RevokeSidecarApproval withdraws every permission. The plugin is disabled,
// its runs are stopped, and their tokens stop working at once.
func (m *Manager) RevokeSidecarApproval(ctx context.Context, id string) (*Detail, error) {
	err := database.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		record, err := loadSidecar(tx, id)
		if err != nil {
			return err
		}
		now := time.Now()
		if err := tx.Model(&models.Plugin{}).Where("id = ?", record.ID).Updates(map[string]interface{}{
			"approval_state":      models.PluginApprovalPending,
			"granted_permissions": models.JSONStringSlice{},
			"approved_at":         nil,
			"approved_by":         nil,
			"enabled":             false,
			"disabled_at":         now,
			"runtime_state":       string(models.PluginRuntimeStateDisabled),
			"health_status":       string(models.PluginHealthInactive),
			"updated_at":          now,
		}).Error; err != nil {
			return err
		}
		return requestStopActiveRuns(tx, record.ID, "plugin permissions were revoked")
	})
	if err != nil {
		return nil, err
	}
	return m.Detail(id)
}

// setSidecarEnabled records the desired state. Runners converge on their
// next sync: an enabled service plugin is started, a disabled one stopped.
// The row is locked and approval checked inside the transaction, so a
// revocation that commits first can never be overwritten by an enable.
func (m *Manager) setSidecarEnabled(ctx context.Context, id string, enabled bool) error {
	now := time.Now()
	return database.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var record models.Plugin
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&record, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if record.Kind != string(models.PluginKindSidecar) || !record.Managed {
			return ErrNotSidecar
		}
		if enabled && record.ApprovalState != models.PluginApprovalApproved {
			return ErrApprovalRequired
		}
		updates := map[string]interface{}{"enabled": enabled, "updated_at": now}
		if enabled {
			updates["enabled_at"] = now
			updates["disabled_at"] = nil
			updates["consecutive_failures"] = 0
			updates["next_retry_at"] = nil
			updates["last_error"] = nil
			if record.RuntimeState == string(models.PluginRuntimeStateDisabled) || record.RuntimeState == string(models.PluginRuntimeStateFailed) {
				updates["runtime_state"] = string(models.PluginRuntimeStateStopped)
				updates["health_status"] = string(models.PluginHealthInactive)
			}
		} else {
			updates["disabled_at"] = now
			updates["runtime_state"] = string(models.PluginRuntimeStateDisabled)
			updates["health_status"] = string(models.PluginHealthInactive)
			updates["last_error"] = nil
		}
		if err := tx.Model(&models.Plugin{}).Where("id = ?", record.ID).Updates(updates).Error; err != nil {
			return err
		}
		if enabled {
			return nil
		}
		return requestStopActiveRuns(tx, record.ID, "plugin was disabled")
	})
}

// DeleteSidecar removes a sidecar and everything it owns. Deleting the row
// cascades to its runs, tokens, jobs, and config, so a still-running process
// loses API access immediately and its runner stops it on the next sync.
// import_refs are kept so a reinstalled importer can resume idempotently.
func (m *Manager) DeleteSidecar(ctx context.Context, id string) error {
	record, err := loadSidecar(database.DB, id)
	if err != nil {
		return err
	}
	var jobFiles []string
	if err := database.DB.Model(&models.PluginJob{}).
		Where("plugin_id = ? AND file_path <> ''", record.ID).
		Pluck("file_path", &jobFiles).Error; err != nil {
		return err
	}
	return m.withPackageInstallLock(ctx, func() error {
		if err := database.DB.Delete(&models.Plugin{}, "id = ?", record.ID).Error; err != nil {
			return err
		}
		for _, path := range jobFiles {
			RemoveJobFile(path)
		}
		if err := m.removePluginPackages(ctx, record.ID); err != nil {
			slog.Warn("Failed to remove sidecar packages", "plugin_id", record.ID, "error", err)
		}
		return nil
	})
}

// requestStopActiveRuns marks every active run of a plugin for stopping. The
// run's token is revoked in the same transaction, so the plugin loses API
// access before the runner even sees the stop order.
func requestStopActiveRuns(tx *gorm.DB, pluginID, reason string) error {
	var runIDs []string
	if err := tx.Model(&models.PluginRun{}).
		Where("plugin_id = ? AND status IN ?", pluginID, models.PluginRunActiveStatuses).
		Pluck("id", &runIDs).Error; err != nil {
		return err
	}
	return requestStopRuns(tx, runIDs, reason)
}

func requestStopRuns(tx *gorm.DB, runIDs []string, reason string) error {
	if len(runIDs) == 0 {
		return nil
	}
	now := time.Now()
	if err := tx.Model(&models.PluginRun{}).
		Where("id IN ? AND status IN ? AND stop_requested_at IS NULL", runIDs, models.PluginRunActiveStatuses).
		Updates(map[string]interface{}{
			"stop_requested_at": now,
			"stop_reason":       truncateText(reason, maxRunErrorBytes),
			"updated_at":        now,
		}).Error; err != nil {
		return err
	}
	return revokeRunTokens(tx, runIDs)
}

func revokeRunTokens(tx *gorm.DB, runIDs []string) error {
	if len(runIDs) == 0 {
		return nil
	}
	return tx.Model(&models.PluginToken{}).
		Where("run_id IN ? AND revoked_at IS NULL", runIDs).
		Update("revoked_at", time.Now()).Error
}

// fillSidecarSnapshot adds the manifest, approval, and run state the admin UI
// needs to show and approve a sidecar.
func (m *Manager) fillSidecarSnapshot(snapshot *Snapshot, record models.Plugin) error {
	snapshot.SiteID = pluginSiteID(record)
	snapshot.Lifecycle = record.Lifecycle
	snapshot.RequestedPermissions = pluginmanifest.DescribePermissions(record.RequestedPermissions)
	snapshot.GrantedPermissions = append([]string{}, record.GrantedPermissions...)
	snapshot.ApprovedAt = record.ApprovedAt
	snapshot.PackageChecksum = record.PackageChecksum
	snapshot.PackageSize = record.PackageSize
	snapshot.StatusPayload = record.StatusPayload
	if manifest, err := sidecarManifest(record); err == nil {
		resources := manifest.Resources
		snapshot.Publisher = manifest.Publisher
		snapshot.Resources = &resources
		snapshot.Platforms = manifest.Platforms()
		slices.Sort(snapshot.Platforms)
		snapshot.ImportJob = manifest.ImportJob
	} else if snapshot.LastError == "" {
		snapshot.LastError = "stored manifest is invalid: " + err.Error()
	}

	var runs []models.PluginRun
	if err := database.DB.Where("plugin_id = ?", record.ID).
		Order("created_at DESC").Limit(2).Find(&runs).Error; err != nil {
		return err
	}
	for i := range runs {
		summary := runSummary(runs[i])
		if runs[i].IsActive() && snapshot.ActiveRun == nil {
			snapshot.ActiveRun = &summary
			continue
		}
		if !runs[i].IsActive() && snapshot.LastRun == nil {
			snapshot.LastRun = &summary
		}
	}
	activeJob := database.DB.Model(&models.PluginJob{}).Select("1").
		Where("plugin_id = ? AND status IN ?", record.ID, models.PluginJobActiveStatuses)
	return database.DB.Raw("SELECT EXISTS (?)", activeJob).Scan(&snapshot.HasActiveJob).Error
}

func runSummary(run models.PluginRun) RunSummary {
	summary := RunSummary{
		ID:         run.ID,
		Status:     run.Status,
		RunnerID:   run.RunnerID,
		StartedAt:  run.StartedAt,
		FinishedAt: run.FinishedAt,
		ExitCode:   run.ExitCode,
		Error:      run.Error,
		LogTail:    run.LogTail,
		CreatedAt:  run.CreatedAt,
	}
	if run.JobID != nil {
		summary.JobID = *run.JobID
	}
	return summary
}

func (m *Manager) ListRuns(pluginID string, limit int) ([]RunSummary, error) {
	if _, err := loadSidecar(database.DB, pluginID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var runs []models.PluginRun
	if err := database.DB.Where("plugin_id = ?", pluginID).
		Order("created_at DESC").Limit(limit).Find(&runs).Error; err != nil {
		return nil, err
	}
	summaries := make([]RunSummary, 0, len(runs))
	for _, run := range runs {
		summaries = append(summaries, runSummary(run))
	}
	return summaries, nil
}

func describePermissionList(ids []string) string {
	if len(ids) == 0 {
		return "no permissions"
	}
	return strings.Join(ids, ", ")
}

// auditPluginSecurity records a security-relevant plugin event in the audit
// log so super admins see it without reading server logs.
func auditPluginSecurity(db *gorm.DB, pluginID, message string) {
	slog.Warn("Security: plugin event", "plugin_id", pluginID, "reason", message)
	entry := &models.AuditLog{
		Action:     "security",
		EntityType: "plugin",
		EntityID:   pluginID,
		NewValues:  models.JSONValue{Data: map[string]interface{}{"reason": message}},
	}
	if err := db.Create(entry).Error; err != nil {
		slog.Error("Security: failed to persist plugin audit entry", "plugin_id", pluginID, "error", err)
	}
}

// truncateText keeps the last max bytes of plugin or runner text, made safe
// for PostgreSQL. Every run error, stop reason, and log tail passes here.
func truncateText(value string, max int) string {
	value = valueconv.StorableText(value)
	if len(value) <= max {
		return value
	}
	// Keep the tail: the end of an error or log is the useful part.
	cut := len(value) - max
	for cut < len(value) && !isRuneStart(value[cut]) {
		cut++
	}
	return value[cut:]
}

func isRuneStart(b byte) bool {
	return b&0xC0 != 0x80
}
