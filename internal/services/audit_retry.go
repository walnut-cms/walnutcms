package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/auditqueue"
	cmscrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/observability"
)

func auditRetryQueue() (*auditqueue.Queue, error) {
	cfg := GetConfig()
	if cfg == nil {
		return nil, errors.New("audit retry storage is not configured")
	}
	directory := cfg.AuditSpoolDir
	if directory == "" {
		if cfg.PluginDir == "" {
			return nil, errors.New("audit retry storage directory is required")
		}
		directory = filepath.Join(cfg.PluginDir, ".audit")
	}
	return auditqueue.New(directory), nil
}

func InitializeAuditSpool() error {
	queue, err := auditRetryQueue()
	if err != nil {
		return err
	}
	return queue.Initialize()
}

func queueAuditEvent(event *models.AuditLog) error {
	queue, err := auditRetryQueue()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	// Reuse the application's authenticated encryption; the retry store must
	// not introduce a plaintext copy of audit values on the filesystem.
	encrypted, err := cmscrypto.EncryptString(string(payload))
	if err != nil {
		return err
	}
	return queue.Put(event.ID, []byte(encrypted))
}

func persistAuditEvent(ctx context.Context, event *models.AuditLog) error {
	db := database.GetDB()
	if db == nil {
		return gorm.ErrInvalidDB
	}
	// Stable event IDs make replay safe after an ambiguous commit or after a
	// process exits between the INSERT and removing the queued copy.
	return insertAuditEvent(db.WithContext(ctx), event)
}

func insertAuditEvent(db *gorm.DB, event *models.AuditLog) error {
	return db.Omit(clause.Associations).
		Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoNothing: true}).
		Create(event).Error
}

func replayAuditEvent(ctx context.Context, event *models.AuditLog) error {
	db := database.GetDB()
	if db == nil {
		return gorm.ErrInvalidDB
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return insertAuditEventKeepingReferences(tx, event)
	})
}

// insertAuditEventKeepingReferences stores an event whose user or site may no
// longer exist. tx must be a transaction.
func insertAuditEventKeepingReferences(tx *gorm.DB, event *models.AuditLog) error {
	// References may have been deleted during an outage. Preserve their IDs
	// in audit metadata and use NULL, matching the schema's ON DELETE rule.
	// KEY SHARE prevents deletion racing with the insert of a live reference.
	missing := map[string]interface{}{}
	for _, ref := range []struct {
		model interface{}
		id    **string
		name  string
	}{
		{&models.User{}, &event.UserID, "original_user_id"},
		{&models.Site{}, &event.SiteID, "original_site_id"},
	} {
		if *ref.id == nil {
			continue
		}
		var row struct{ ID string }
		err := tx.Model(ref.model).Select("id").Clauses(clause.Locking{Strength: "KEY SHARE"}).
			Where("id = ?", **ref.id).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			missing[ref.name] = **ref.id
			*ref.id = nil
		} else if err != nil {
			return err
		}
	}
	if len(missing) != 0 {
		values := map[string]interface{}{}
		if original, ok := event.NewValues.Data.(map[string]interface{}); ok {
			for key, value := range original {
				values[key] = value
			}
		}
		values["_audit"] = missing
		event.NewValues = models.JSONValue{Data: values}
	}
	return insertAuditEvent(tx, event)
}

func auditFailureKind(err error) string {
	var sqlState interface{ SQLState() string }
	var pathError *os.PathError
	switch {
	case errors.Is(err, auditqueue.ErrFull):
		return "queue_full"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, gorm.ErrInvalidDB):
		return "database_unavailable"
	case errors.As(err, &sqlState):
		return "sqlstate_" + sqlState.SQLState()
	case errors.As(err, &pathError):
		return "filesystem_" + pathError.Err.Error()
	default:
		return "storage_or_encoding_error"
	}
}

// ReplayPendingAuditEvents retries one bounded batch. The cursor advances past
// failures; failed events stay on disk and are retried on the next sweep.
func ReplayPendingAuditEvents(ctx context.Context, after string) (string, error) {
	queue, err := auditRetryQueue()
	if err != nil {
		observability.Default.AuditReplayFailures.Inc()
		return after, err
	}
	entries, err := queue.Batch(after, 100)
	if err != nil {
		observability.Default.AuditReplayFailures.Inc()
		return after, err
	}
	if len(entries) == 0 {
		return "", nil
	}
	var failures []error
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return after, errors.Join(append(failures, err)...)
		}
		after = entry.ID
		var payload string
		var err error
		if !cmscrypto.IsEncrypted(string(entry.Payload)) {
			err = errors.New("queued audit event is not encrypted")
		} else {
			payload, err = cmscrypto.DecryptString(string(entry.Payload))
		}
		var event models.AuditLog
		if err == nil {
			err = json.Unmarshal([]byte(payload), &event)
		}
		if err == nil && event.ID != entry.ID {
			err = errors.New("queued audit event ID mismatch")
		}
		if err == nil {
			err = replayAuditEvent(ctx, &event)
		}
		if err == nil {
			err = queue.Delete(entry.ID)
		}
		if err != nil {
			observability.Default.AuditReplayFailures.Inc()
			// Never log event payloads or database error details containing PII.
			slog.Error("Audit replay failed", "event", "audit_replay_failed", "event_id", entry.ID, "reason", auditFailureKind(err))
			failures = append(failures, err)
		} else {
			observability.Default.AuditReplayed.Inc()
		}
	}
	return after, errors.Join(failures...)
}

// Every process retries its persistent store, including API-only deployments.
// Shared stores are safe: file operations lock briefly, and INSERT is idempotent.
func RunAuditReplay(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	cursor := ""
	for {
		if !IsMaintenanceMode() {
			release := EnterMaintenanceWork()
			if !IsMaintenanceMode() {
				retryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				next, err := ReplayPendingAuditEvents(retryCtx, cursor)
				cursor = next
				cancel()
				if err != nil && ctx.Err() == nil {
					slog.Error("Audit replay incomplete", "event", "audit_replay_incomplete", "error_type", fmt.Sprintf("%T", err))
				}
			}
			release()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
