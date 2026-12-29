package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	cmscrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
)

const (
	// A send times out well before its lease ends, so no other replica sends
	// the same message again.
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

// emailLane is one outbox table with its own worker, so a flood or a slow
// provider on one lane never delays the other.
type emailLane struct {
	table string
	// columns selects a claimedEmail from the table.
	columns string
	// perSite sends one message per site at a time, so a site whose provider
	// hangs keeps a single worker busy and the other sites use the rest.
	perSite bool
	wake    <-chan struct{}
}

var emailLanes = []emailLane{
	{
		table:   models.EmailOutboxMessage{}.TableName(),
		columns: "id, kind, jsonb_build_array(recipient) AS recipients, subject, body, attempts, expires_at",
		wake:    database.Subscribe(emailOutboxChannel),
	},
	{
		table:   models.SiteEmailOutboxMessage{}.TableName(),
		columns: "id, kind, site_id, recipients, cc, bcc, reply_to, subject, body, attempts, expires_at",
		perSite: true,
		wake:    database.Subscribe(emailOutboxChannel),
	},
}

// claimedEmail is a message of either lane while it is being delivered.
type claimedEmail struct {
	ID         string
	Kind       string
	SiteID     string
	Recipients models.JSONStringSlice
	Cc         models.JSONStringSlice
	Bcc        models.JSONStringSlice
	ReplyTo    string
	Subject    string
	Body       string
	Attempts   int
	ExpiresAt  time.Time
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

// QueuedEmail is an email about someone's account.
type QueuedEmail struct {
	Kind      string
	UserID    string
	Recipient string
	Subject   string
	HTML      string
	// ExpiresAt stops delivery once the message is no longer useful, such as
	// when the link it carries has expired.
	ExpiresAt time.Time
}

// QueueEmail stores the message in tx. Queue it in the transaction that
// creates the state it announces so neither exists without the other.
func QueueEmail(tx *gorm.DB, email QueuedEmail) error {
	return queueOutboxMessage(tx, email.HTML, func(body string) any {
		return &models.EmailOutboxMessage{
			UserID: email.UserID, Kind: email.Kind, Recipient: email.Recipient,
			Subject: email.Subject, Body: body, Status: models.EmailOutboxStatusPending,
			NextAttemptAt: time.Now(), ExpiresAt: email.ExpiresAt,
		}
	})
}

// QueuedSiteEmail is an email sent on behalf of a site.
type QueuedSiteEmail struct {
	Kind      string
	SiteID    string
	FormID    *uuid.UUID
	To        []string
	Cc        []string
	Bcc       []string
	ReplyTo   string
	Subject   string
	HTML      string
	ExpiresAt time.Time
	// VisitorInbox is set on a reply to a visitor.
	VisitorInbox string
}

// QueueSiteEmail stores the message in tx, as QueueEmail does.
func QueueSiteEmail(tx *gorm.DB, email QueuedSiteEmail) error {
	return queueOutboxMessage(tx, email.HTML, func(body string) any {
		return &models.SiteEmailOutboxMessage{
			SiteID: email.SiteID, FormID: email.FormID, Kind: email.Kind,
			Recipients: email.To, Cc: email.Cc, Bcc: email.Bcc, ReplyTo: email.ReplyTo, VisitorInbox: email.VisitorInbox,
			Subject: email.Subject, Body: body, Status: models.EmailOutboxStatusPending,
			NextAttemptAt: time.Now(), ExpiresAt: email.ExpiresAt,
		}
	})
}

func queueOutboxMessage(tx *gorm.DB, html string, message func(body string) any) error {
	body, err := cmscrypto.EncryptString(html)
	if err != nil {
		return fmt.Errorf("encrypt email body: %w", err)
	}
	if err := tx.Create(message(body)).Error; err != nil {
		return err
	}
	return database.Notify(tx, emailOutboxChannel)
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

// runEmailLane claims a message whenever a send finishes, so a slow one holds
// up nothing but its own worker.
func runEmailLane(ctx context.Context, lane emailLane, workerID string) {
	ticker := time.NewTicker(emailOutboxSafetyInterval)
	defer ticker.Stop()
	finished := make(chan struct{}, emailOutboxConcurrency)
	sending := 0
	for ctx.Err() == nil {
		if free := emailOutboxConcurrency - sending; free > 0 {
			sending += lane.sendInBackground(ctx, workerID, free, finished)
		}
		select {
		case <-ctx.Done():
		case <-lane.wake:
		case <-ticker.C:
		case <-finished:
			sending--
		}
	}
	for ; sending > 0; sending-- {
		<-finished
	}
}

// sendInBackground starts up to limit deliveries unless background work is
// paused, and returns how many. Each one signals finished when it is done.
func (lane emailLane) sendInBackground(ctx context.Context, workerID string, limit int, finished chan<- struct{}) int {
	leave := EnterMaintenanceWork()
	if IsBackgroundWorkPaused() {
		leave()
		return 0
	}
	deliveries, started, err := lane.deliver(ctx, database.GetDB(), workerID, limit, func() { finished <- struct{}{} })
	if err != nil {
		slog.Error("Email outbox error", "table", lane.table, "error", err)
	}
	go func() {
		deliveries.Wait()
		leave()
	}()
	return started
}

// DeliverQueuedEmails attempts every due message once and returns how many it
// attempted.
func DeliverQueuedEmails(ctx context.Context, db *gorm.DB, workerID string) (int, error) {
	attempted := 0
	for _, lane := range emailLanes {
		for {
			deliveries, started, err := lane.deliver(ctx, db, workerID, emailOutboxConcurrency, func() {})
			deliveries.Wait()
			attempted += started
			if err != nil {
				return attempted, err
			}
			if started == 0 {
				break
			}
		}
	}
	return attempted, nil
}

// deliver claims up to limit due messages and attempts each once in its own
// goroutine, which calls finished at the end.
func (lane emailLane) deliver(ctx context.Context, db *gorm.DB, workerID string, limit int, finished func()) (*sync.WaitGroup, int, error) {
	deliveries := &sync.WaitGroup{}
	messages, err := lane.claim(ctx, db, workerID, limit)
	for i := range messages {
		deliveries.Go(func() {
			defer finished()
			if err := lane.deliverClaimed(ctx, db, &messages[i], workerID); err != nil {
				slog.Error("Email outbox failed to finalize message", "message_id", messages[i].ID, "error", err)
			}
		})
	}
	return deliveries, len(messages), err
}

func (lane emailLane) claim(ctx context.Context, db *gorm.DB, workerID string, limit int) ([]claimedEmail, error) {
	now := time.Now()
	const due = "((status = @pending AND next_attempt_at <= @now) OR (status = @sending AND locked_until < @now))"
	query := "SELECT id FROM " + lane.table + " WHERE " + due
	if lane.perSite {
		query += ` AND id IN (
			SELECT DISTINCT ON (site_id) id FROM ` + lane.table + ` AS queued
			WHERE ` + due + ` AND NOT EXISTS (
				SELECT 1 FROM ` + lane.table + ` AS busy
				WHERE busy.site_id = queued.site_id AND busy.status = @sending AND busy.locked_until >= @now)
			ORDER BY site_id, next_attempt_at)`
	}
	query += " ORDER BY next_attempt_at LIMIT @limit FOR UPDATE SKIP LOCKED"

	var ids []string
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(query, map[string]interface{}{
			"pending": models.EmailOutboxStatusPending, "sending": models.EmailOutboxStatusSending, "now": now, "limit": limit,
		}).Scan(&ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		return tx.Table(lane.table).Where("id IN ?", ids).Updates(map[string]interface{}{
			"status": models.EmailOutboxStatusSending, "locked_by": workerID,
			"locked_until": now.Add(emailOutboxLease), "attempts": gorm.Expr("attempts + 1"), "updated_at": now,
		}).Error
	})
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	var messages []claimedEmail
	err = db.WithContext(ctx).Table(lane.table).Select(lane.columns).
		Where("id IN ? AND locked_by = ?", ids, workerID).Order("next_attempt_at").Scan(&messages).Error
	return messages, err
}

func (lane emailLane) deliverClaimed(ctx context.Context, db *gorm.DB, message *claimedEmail, workerID string) error {
	sendErr := errEmailExpired
	if time.Now().Before(message.ExpiresAt) {
		sendErr = sendClaimedEmail(ctx, db, message)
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
	return db.WithContext(context.WithoutCancel(ctx)).Table(lane.table).
		Where("id = ? AND status = ? AND locked_by = ?", message.ID, models.EmailOutboxStatusSending, workerID).
		Updates(updates).Error
}

func sendClaimedEmail(ctx context.Context, db *gorm.DB, message *claimedEmail) error {
	html, err := cmscrypto.DecryptString(message.Body)
	if err != nil {
		return fmt.Errorf("decrypt email body: %w", err)
	}
	email := plugins.EmailMessage{
		ID: message.ID, SiteID: message.SiteID, To: message.Recipients, Cc: message.Cc, Bcc: message.Bcc,
		ReplyTo: message.ReplyTo, Subject: message.Subject, HTML: html,
	}
	if email.SiteID != "" {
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
	for _, lane := range emailLanes {
		if err := lane.cleanup(ctx, db, now.Add(-retention)); err != nil {
			return err
		}
	}
	return nil
}

func (lane emailLane) cleanup(ctx context.Context, db *gorm.DB, cutoff time.Time) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		result := db.WithContext(ctx).Exec(`
			DELETE FROM `+lane.table+`
			WHERE id IN (
				SELECT id FROM `+lane.table+`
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
