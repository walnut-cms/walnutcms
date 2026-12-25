package services

import (
	"context"
	"log/slog"
	"time"

	"github.com/walnut-cms/walnutcms/internal/database"

	"gorm.io/gorm"
)

const (
	retentionCleanupBatchSize = 1000
	formSpamRetention         = 7 * 24 * time.Hour
)

// RunRetentionCleanup runs elected retention jobs until ctx is canceled.
// It executes once immediately (after worker leadership is acquired) and then
// hourly. Failures are logged and never crash the process. Only the worker
// leader should call this so API replicas do not compete on cleanup.
func RunRetentionCleanup(ctx context.Context) {
	RunRetentionCleanupWithDB(ctx, database.GetDB())
}

func RunRetentionCleanupWithDB(ctx context.Context, db *gorm.DB) {
	if db == nil {
		return
	}
	runRetentionPass(ctx, db)
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runRetentionPass(ctx, db)
		}
	}
}

func runRetentionPass(ctx context.Context, db *gorm.DB) {
	now := time.Now().UTC()
	settings := GetSettings()
	if err := cleanupAuditLogsAt(ctx, db, settings.GetAuditLogRetentionDays(), now); err != nil {
		slog.Error("Audit log retention cleanup error", "error", err)
	}
	if err := cleanupFormSpamAt(ctx, db, now); err != nil {
		slog.Error("Form spam retention cleanup error", "error", err)
	}
	if err := cleanupEmailOutboxAt(ctx, db, settings.GetEmailOutboxRetention(), now); err != nil {
		slog.Error("Email outbox retention cleanup error", "error", err)
	}
	if err := cleanupAPIUsageAt(ctx, db, settings.GetAPIUsageRetention(), now); err != nil {
		slog.Error("Api usage retention cleanup error", "error", err)
	}
	if err := cleanupPreviewTokensAt(ctx, db, now); err != nil {
		slog.Error("Preview token cleanup error", "error", err)
	}
}

// expiredPreviewTokenRetention keeps expired preview tokens for a day, so a
// frontend that presents one shortly after expiry gets "expired" rather than
// "unknown" in the logs of anyone debugging it.
const expiredPreviewTokenRetention = 24 * time.Hour

func cleanupPreviewTokensAt(ctx context.Context, db *gorm.DB, now time.Time) error {
	cutoff := now.UTC().Add(-expiredPreviewTokenRetention)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		result := db.WithContext(ctx).Exec(`
			DELETE FROM content_preview_tokens
			WHERE id IN (
				SELECT id FROM content_preview_tokens
				WHERE expires_at < ?
				ORDER BY expires_at
				LIMIT ?
			)`, cutoff, retentionCleanupBatchSize)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected < int64(retentionCleanupBatchSize) {
			return nil
		}
	}
}

// DeleteExpiredPreviewTokensForTests runs the preview token cleanup pass at now.
func DeleteExpiredPreviewTokensForTests(ctx context.Context, db *gorm.DB, now time.Time) error {
	return cleanupPreviewTokensAt(ctx, db, now)
}

func cleanupAuditLogsAt(ctx context.Context, db *gorm.DB, days int, now time.Time) error {
	if days == 0 {
		return nil // forever
	}
	cutoff := now.UTC().AddDate(0, 0, -days)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		result := db.WithContext(ctx).Exec(`
			DELETE FROM audit_logs
			WHERE id IN (
				SELECT id FROM audit_logs
				WHERE created_at < ?
				ORDER BY created_at
				LIMIT ?
			)`, cutoff, retentionCleanupBatchSize)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		if result.RowsAffected < int64(retentionCleanupBatchSize) {
			return nil
		}
	}
}

func cleanupFormSpamAt(ctx context.Context, db *gorm.DB, now time.Time) error {
	cutoff := now.UTC().Add(-formSpamRetention)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Only delete honeypot-flagged spam. Legitimate responses (is_spam=false)
		// are never touched by this job.
		result := db.WithContext(ctx).Exec(`
			DELETE FROM form_responses
			WHERE id IN (
				SELECT id FROM form_responses
				WHERE is_spam = TRUE AND submitted_at < ?
				ORDER BY submitted_at
				LIMIT ?
			)`, cutoff, retentionCleanupBatchSize)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		if result.RowsAffected < int64(retentionCleanupBatchSize) {
			return nil
		}
	}
}

// DeleteExpiredAuditLogsForTests runs the deterministic cleanup pass used by
// PostgreSQL integration tests. Production callers use the elected worker.
func DeleteExpiredAuditLogsForTests(ctx context.Context, db *gorm.DB, days int, now time.Time) error {
	return cleanupAuditLogsAt(ctx, db, days, now)
}

// DeleteExpiredFormSpamForTests runs the deterministic cleanup pass used by
// PostgreSQL integration tests. Production callers use the elected worker.
func DeleteExpiredFormSpamForTests(ctx context.Context, db *gorm.DB, now time.Time) error {
	return cleanupFormSpamAt(ctx, db, now)
}
