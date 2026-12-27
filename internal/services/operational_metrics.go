package services

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/observability"
	"github.com/walnut-cms/walnutcms/internal/plugins"
)

// OperationalProbes only read durable state. They never invoke plugin runtimes,
// decrypt credentials, or run queries while a metrics HTTP request is waiting.
func OperationalProbes(db *gorm.DB) []observability.Probe {
	databaseProbe := func(read func(*gorm.DB) (map[string]float64, error)) func(context.Context) (map[string]float64, error) {
		return func(ctx context.Context) (map[string]float64, error) {
			if IsMaintenanceMode() {
				return nil, errors.New("maintenance")
			}
			return read(db.WithContext(ctx))
		}
	}
	return []observability.Probe{
		{Name: "maintenance", Read: func(context.Context) (map[string]float64, error) {
			value := 0.0
			if IsMaintenanceMode() {
				value = 1
			}
			return map[string]float64{"maintenance_active": value}, nil
		}},
		{Name: "plugins", Read: databaseProbe(pluginMetrics)},
		{Name: "webhooks", Read: databaseProbe(webhookMetrics)},
		{Name: "backups", Read: databaseProbe(backupMetrics)},
		{Name: "audit", Read: func(context.Context) (map[string]float64, error) {
			queue, err := auditRetryQueue()
			if err != nil {
				return nil, err
			}
			stats, err := queue.Stats()
			if err != nil {
				return nil, err
			}
			return map[string]float64{"audit_queue_events": float64(stats.Events), "audit_queue_bytes": float64(stats.Bytes), "audit_queue_capacity_bytes": float64(stats.CapacityBytes)}, nil
		}},
	}
}

func pluginMetrics(db *gorm.DB) (map[string]float64, error) {
	var state struct{ Failed, Restarts int64 }
	err := db.Model(&models.Plugin{}).
		Where("kind <> ? OR id IN ?", models.PluginKindBuiltin, plugins.BuiltinIDs()).
		Select("COUNT(*) FILTER (WHERE enabled AND health_status = ?) AS failed, COALESCE(SUM(restart_count), 0) AS restarts", models.PluginHealthFailed).
		Scan(&state).Error
	return map[string]float64{"plugins_failed": float64(state.Failed), "plugin_restarts": float64(state.Restarts)}, err
}

func webhookMetrics(db *gorm.DB) (map[string]float64, error) {
	var outbox struct {
		Pending int64
		Oldest  *time.Time
	}
	if err := db.Model(&models.WebhookOutboxEvent{}).
		Select("COUNT(*) AS pending, MIN(occurred_at) AS oldest").
		Where("dispatched_at IS NULL AND is_test = FALSE").Scan(&outbox).Error; err != nil {
		return nil, err
	}
	var deliveries struct {
		Pending   int64
		OldestDue *time.Time
	}
	now := time.Now().UTC()
	err := db.Table("webhook_deliveries wd").
		Joins("JOIN webhook_outbox_events wo ON wo.id = wd.webhook_outbox_event_id").
		Joins("JOIN webhook_endpoints we ON we.id = wd.webhook_endpoint_id").
		Where("wo.is_test = FALSE AND we.status = ? AND wd.status IN ?", models.WebhookStatusActive, []string{models.WebhookDeliveryPending, models.WebhookDeliveryProcessing}).
		Select(`COUNT(*) AS pending, MIN(CASE
			WHEN wd.status = 'pending' AND wd.next_attempt_at <= ? THEN wd.next_attempt_at
			WHEN wd.status = 'processing' AND wd.locked_until <= ? THEN wd.locked_until
		END) AS oldest_due`, now, now).Scan(&deliveries).Error
	return map[string]float64{
		"webhook_outbox_pending": float64(outbox.Pending), "webhook_outbox_oldest_timestamp_seconds": metricTimestamp(outbox.Oldest),
		"webhook_deliveries_pending": float64(deliveries.Pending), "webhook_delivery_oldest_due_timestamp_seconds": metricTimestamp(deliveries.OldestDue),
	}, err
}

func backupMetrics(db *gorm.DB) (map[string]float64, error) {
	var plugin models.Plugin
	err := db.Select("id", "enabled", "enabled_at", "created_at").Where("id = ?", plugins.BackupPluginID).Take(&plugin).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	var config models.PluginConfig
	if plugin.Enabled {
		if err := db.Select("config_json").Where("plugin_id = ? AND scope_type = ? AND scope_id = ?", plugin.ID, "global", "").Take(&config).Error; err != nil {
			return nil, err
		}
	}
	// This parser operates on the non-secret configuration and has no runtime calls.
	cfg := parseBackupConfig(plugin.Enabled, plugins.ConfigStatus{}, config.ConfigJSON, nil)
	var state struct{ LastSuccess, OldestRun *time.Time }
	if err := db.Model(&models.BackupRun{}).
		Select("MAX(completed_at) FILTER (WHERE status = 'succeeded') AS last_success, MIN(created_at) FILTER (WHERE status IN ('pending', 'running')) AS oldest_run").
		Where("status IN ?", []string{models.BackupStatusSucceeded, models.BackupStatusPending, models.BackupStatusRunning}).Scan(&state).Error; err != nil {
		return nil, err
	}
	var restore struct{ OldestRun *time.Time }
	if err := db.Model(&models.RestoreRun{}).Select("MIN(created_at) AS oldest_run").
		Where("status IN ?", []string{models.RestoreStatusPending, models.RestoreStatusRunning}).Scan(&restore).Error; err != nil {
		return nil, err
	}
	enabled := 0.0
	if plugin.Enabled {
		enabled = 1
	}
	return map[string]float64{
		"backup_enabled":                              enabled,
		"backup_last_success_timestamp_seconds":       metricTimestamp(state.LastSuccess),
		"backup_freshness_deadline_timestamp_seconds": backupFreshnessDeadline(cfg, plugin, state.LastSuccess),
		"backup_next_scheduled_timestamp_seconds":     metricTimestamp(cfg.NextScheduledAt),
		"backup_oldest_run_timestamp_seconds":         metricTimestamp(state.OldestRun),
		"restore_oldest_run_timestamp_seconds":        metricTimestamp(restore.OldestRun),
	}, nil
}

func backupFreshnessDeadline(cfg *BackupConfig, plugin models.Plugin, lastSuccess *time.Time) float64 {
	if !cfg.Enabled {
		return 0
	}
	base := plugin.CreatedAt
	if plugin.EnabledAt != nil {
		base = *plugin.EnabledAt
	}
	if lastSuccess != nil && lastSuccess.After(base) {
		base = *lastSuccess
	}
	deadline := addInterval(base, cfg.ScheduleValue, cfg.ScheduleUnit)
	// The next scheduled time also detects a stalled scheduler. Taking the
	// earlier deadline prevents config changes from hiding an overdue backup.
	if cfg.NextScheduledAt != nil && cfg.NextScheduledAt.Before(deadline) {
		deadline = *cfg.NextScheduledAt
	}
	return float64(deadline.Unix())
}

func metricTimestamp(value *time.Time) float64 {
	if value == nil || value.IsZero() {
		return 0
	}
	return float64(value.Unix())
}
