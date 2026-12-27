package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	cmscrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
)

const (
	// A batch in which every send times out ends well before its lease, so no
	// other replica sends the same messages again.
	emailOutboxBatchSize   = 10
	emailOutboxConcurrency = 5
	emailOutboxLease       = 2 * time.Minute
	emailOutboxMaxAttempts = 8
	emailOutboxRetryBase   = 30 * time.Second
	emailOutboxRetryMax    = 30 * time.Minute
	emailOutboxSendTimeout = 30 * time.Second
	emailOutboxErrorLimit  = 1000

	// emailOutboxChannel wakes the outbox when a message is queued. The safety
	// interval picks up due retries and covers lost notifications.
	emailOutboxChannel        = "walnut_email_outbox"
	emailOutboxSafetyInterval = 30 * time.Second
)

// emailLane is a share of the outbox with its own worker, so a flood or a slow
// provider on one lane never delays the other.
type emailLane struct {
	name  string
	where string
	wake  <-chan struct{}
}

var emailLanes = []emailLane{
	{name: "account", where: "user_id IS NOT NULL", wake: database.Subscribe(emailOutboxChannel)},
	{name: "site", where: "site_id IS NOT NULL", wake: database.Subscribe(emailOutboxChannel)},
}

var errEmailExpired = errors.New("message expired before it could be delivered")

// emailTransport delivers one rendered message. Tests replace it.
var emailTransport = func(ctx context.Context, message plugins.EmailMessage) error {
	manager := plugins.Get()
	if manager == nil {
		return plugins.ErrUnavailable
	}
	return manager.SendEmail(ctx, message)
}

func SetEmailTransportForTests(transport func(context.Context, plugins.EmailMessage) error) func() {
	previous := emailTransport
	emailTransport = transport
	return func() { emailTransport = previous }
}

// QueuedEmail is about an account when UserID is set, and sent on behalf of a
// site when SiteID is.
type QueuedEmail struct {
	Kind           string
	UserID         string
	SiteID         string
	FormID         *uuid.UUID
	Recipient      string
	MoreRecipients []string
	Cc             []string
	Bcc            []string
	ReplyTo        string
	Subject        string
	HTML           string
	// ExpiresAt stops delivery once the message is no longer useful, such as
	// when the link it carries has expired.
	ExpiresAt time.Time
}

// QueueEmail stores the message in tx. Queue it in the transaction that
// creates the state it announces so neither exists without the other.
func QueueEmail(tx *gorm.DB, email QueuedEmail) error {
	body, err := cmscrypto.EncryptString(email.HTML)
	if err != nil {
		return fmt.Errorf("encrypt email body: %w", err)
	}
	if err := tx.Create(&models.EmailOutboxMessage{
		UserID: optionalID(email.UserID), SiteID: optionalID(email.SiteID), FormID: email.FormID,
		Kind: email.Kind, Recipient: email.Recipient, MoreRecipients: email.MoreRecipients,
		Cc: email.Cc, Bcc: email.Bcc, ReplyTo: email.ReplyTo,
		Subject: email.Subject, Body: body, Status: models.EmailOutboxStatusPending,
		NextAttemptAt: time.Now(), ExpiresAt: email.ExpiresAt,
	}).Error; err != nil {
		return err
	}
	return database.Notify(tx, emailOutboxChannel)
}

func optionalID(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}

// emailQueuedSince reports whether a message of kind was queued for the user
// at or after since.
func emailQueuedSince(tx *gorm.DB, userID, kind string, since time.Time) (bool, error) {
	var queued bool
	err := tx.Raw(`SELECT EXISTS (
		SELECT 1 FROM email_outbox_messages
		WHERE user_id = ? AND kind = ? AND created_at >= ?)`, userID, kind, since).
		Scan(&queued).Error
	return queued, err
}

// withdrawQueuedEmails finishes undelivered messages of kind whose content is
// no longer valid. Messages already being sent are left to complete.
func withdrawQueuedEmails(tx *gorm.DB, userID, kind string, now time.Time) error {
	return tx.Model(&models.EmailOutboxMessage{}).
		Where("user_id = ? AND kind = ? AND status = ?", userID, kind, models.EmailOutboxStatusPending).
		Updates(map[string]interface{}{
			"status": models.EmailOutboxStatusFailed, "body": "", "finished_at": now,
			"last_error": "replaced by a newer message", "updated_at": now,
		}).Error
}

// RunEmailOutbox delivers queued email until ctx is canceled. It runs in API
// processes, where the email plugin runtime lives. Claims are leased with
// SKIP LOCKED, so replicas never send the same message at the same time.
func RunEmailOutbox(ctx context.Context) {
	workerID := "email_" + uuid.NewString()
	var lanes sync.WaitGroup
	for _, lane := range emailLanes {
		lanes.Go(func() { runEmailLane(ctx, lane, workerID) })
	}
	lanes.Wait()
}

func runEmailLane(ctx context.Context, lane emailLane, workerID string) {
	ticker := time.NewTicker(emailOutboxSafetyInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if deliverEmailBatch(ctx, lane, workerID) == emailOutboxBatchSize {
			continue
		}
		select {
		case <-ctx.Done():
		case <-lane.wake:
		case <-ticker.C:
		}
	}
}

// deliverEmailBatch attempts one batch unless background work is paused.
func deliverEmailBatch(ctx context.Context, lane emailLane, workerID string) int {
	leave := EnterMaintenanceWork()
	defer leave()
	if IsBackgroundWorkPaused() {
		return 0
	}
	delivered, err := deliverLane(ctx, database.GetDB(), lane, workerID)
	if err != nil {
		slog.Error("Email outbox error", "lane", lane.name, "error", err)
	}
	return delivered
}

// DeliverQueuedEmails attempts one batch of each lane and returns the number
// of messages it attempted.
func DeliverQueuedEmails(ctx context.Context, db *gorm.DB, workerID string) (int, error) {
	attempted := 0
	for _, lane := range emailLanes {
		count, err := deliverLane(ctx, db, lane, workerID)
		attempted += count
		if err != nil {
			return attempted, err
		}
	}
	return attempted, nil
}

// deliverLane claims a batch of the lane's due messages and attempts each
// once.
func deliverLane(ctx context.Context, db *gorm.DB, lane emailLane, workerID string) (int, error) {
	messages, err := claimQueuedEmails(ctx, db, lane, workerID)
	if err != nil {
		return 0, err
	}
	var deliveries errgroup.Group
	deliveries.SetLimit(emailOutboxConcurrency)
	for i := range messages {
		deliveries.Go(func() error {
			if ctx.Err() != nil {
				return nil
			}
			if err := deliverQueuedEmail(ctx, db, &messages[i], workerID); err != nil {
				slog.Error("Email outbox failed to finalize message", "message_id", messages[i].ID, "error", err)
			}
			return nil
		})
	}
	return len(messages), deliveries.Wait()
}

func claimQueuedEmails(ctx context.Context, db *gorm.DB, lane emailLane, workerID string) ([]models.EmailOutboxMessage, error) {
	now := time.Now()
	var ids []string
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(`
			SELECT id FROM email_outbox_messages
			WHERE `+lane.where+` AND ((status = ? AND next_attempt_at <= ?) OR (status = ? AND locked_until < ?))
			ORDER BY next_attempt_at
			LIMIT ?
			FOR UPDATE SKIP LOCKED`,
			models.EmailOutboxStatusPending, now, models.EmailOutboxStatusSending, now, emailOutboxBatchSize).
			Scan(&ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		return tx.Model(&models.EmailOutboxMessage{}).Where("id IN ?", ids).Updates(map[string]interface{}{
			"status": models.EmailOutboxStatusSending, "locked_by": workerID,
			"locked_until": now.Add(emailOutboxLease), "attempts": gorm.Expr("attempts + 1"), "updated_at": now,
		}).Error
	})
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	var messages []models.EmailOutboxMessage
	err = db.WithContext(ctx).Where("id IN ? AND locked_by = ?", ids, workerID).
		Order("next_attempt_at").Find(&messages).Error
	return messages, err
}

func deliverQueuedEmail(ctx context.Context, db *gorm.DB, message *models.EmailOutboxMessage, workerID string) error {
	sendErr := errEmailExpired
	if time.Now().Before(message.ExpiresAt) {
		sendErr = sendQueuedEmail(ctx, db, message)
	}

	now := time.Now()
	updates := map[string]interface{}{"locked_by": "", "locked_until": nil, "updated_at": now}
	switch {
	case sendErr == nil:
		updates["status"] = models.EmailOutboxStatusSent
		updates["body"] = ""
		updates["last_error"] = ""
		updates["finished_at"] = now
	default:
		updates["last_error"] = truncateEmailError(sendErr.Error())
		nextAttempt := now.Add(emailRetryDelay(message.Attempts))
		if errors.Is(sendErr, errEmailExpired) || message.Attempts >= emailOutboxMaxAttempts || !nextAttempt.Before(message.ExpiresAt) {
			updates["status"] = models.EmailOutboxStatusFailed
			updates["body"] = ""
			updates["finished_at"] = now
			slog.Error("Email outbox giving up on message", "kind", message.Kind, "message_id", message.ID, "attempts", message.Attempts, "error", sendErr)
		} else {
			updates["status"] = models.EmailOutboxStatusPending
			updates["next_attempt_at"] = nextAttempt
		}
	}

	// Keep finalizing during shutdown so a sent message is recorded as sent.
	return db.WithContext(context.WithoutCancel(ctx)).Model(&models.EmailOutboxMessage{}).
		Where("id = ? AND status = ? AND locked_by = ?", message.ID, models.EmailOutboxStatusSending, workerID).
		Updates(updates).Error
}

func sendQueuedEmail(ctx context.Context, db *gorm.DB, message *models.EmailOutboxMessage) error {
	html, err := cmscrypto.DecryptString(message.Body)
	if err != nil {
		return fmt.Errorf("decrypt email body: %w", err)
	}
	email := plugins.EmailMessage{
		ID: message.ID, To: append([]string{message.Recipient}, message.MoreRecipients...),
		Cc: message.Cc, Bcc: message.Bcc, ReplyTo: message.ReplyTo, Subject: message.Subject, HTML: html,
	}
	if message.SiteID != nil {
		email.SiteID = *message.SiteID
		if err := db.WithContext(ctx).Model(&models.Site{}).Where("id = ?", email.SiteID).
			Pluck("name", &email.FromName).Error; err != nil {
			return fmt.Errorf("load the sending site: %w", err)
		}
	}
	return sendEmailNow(ctx, email)
}

// sendEmailNow hands one message to the email plugin and waits for the
// provider's answer.
func sendEmailNow(ctx context.Context, email plugins.EmailMessage) error {
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), emailOutboxSendTimeout)
	defer cancel()
	return emailTransport(sendCtx, email)
}

// emailRetryDelay doubles from emailOutboxRetryBase after each failed attempt.
func emailRetryDelay(attempts int) time.Duration {
	delay := emailOutboxRetryBase
	for i := 1; i < attempts && delay < emailOutboxRetryMax; i++ {
		delay *= 2
	}
	return min(delay, emailOutboxRetryMax)
}

func truncateEmailError(message string) string {
	if len(message) <= emailOutboxErrorLimit {
		return message
	}
	return message[:emailOutboxErrorLimit]
}

// cleanupEmailOutboxAt deletes finished messages after the retention period.
func cleanupEmailOutboxAt(ctx context.Context, db *gorm.DB, retention time.Duration, now time.Time) error {
	cutoff := now.Add(-retention)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		result := db.WithContext(ctx).Exec(`
			DELETE FROM email_outbox_messages
			WHERE id IN (
				SELECT id FROM email_outbox_messages
				WHERE finished_at < ?
				ORDER BY finished_at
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
