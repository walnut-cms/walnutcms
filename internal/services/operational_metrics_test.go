package services

import (
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
)

func TestBackupFreshnessFollowsScheduleAndEnablement(t *testing.T) {
	now := time.Date(2026, 9, 26, 12, 0, 0, 0, time.UTC)
	last := now.Add(-48 * time.Hour)
	plugin := models.Plugin{CreatedAt: last, EnabledAt: &now}
	cfg := &BackupConfig{Enabled: true, ScheduleValue: 24, ScheduleUnit: "hours"}
	if got := backupFreshnessDeadline(cfg, plugin, &last); got != float64(now.Add(24*time.Hour).Unix()) {
		t.Fatalf("new enablement has no grace: %v", got)
	}
	plugin.EnabledAt = &last
	if got := backupFreshnessDeadline(cfg, plugin, &last); got != float64(last.Add(24*time.Hour).Unix()) {
		t.Fatalf("old backup not stale: %v", got)
	}
	next := now.Add(-time.Hour)
	cfg.NextScheduledAt = &next
	if got := backupFreshnessDeadline(cfg, plugin, &now); got != float64(next.Unix()) {
		t.Fatalf("stalled schedule hidden: %v", got)
	}
	cfg.Enabled = false
	if got := backupFreshnessDeadline(cfg, plugin, &last); got != 0 {
		t.Fatal("disabled backup has a deadline")
	}
}
