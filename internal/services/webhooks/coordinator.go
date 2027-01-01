package webhooks

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/config"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/observability"
)

// logNotSaved replaces the error message of a delivery whose last attempt has
// no log.
const logNotSaved = "The log of this attempt could not be saved"

var errLeaseLost = errors.New("webhook delivery lease was lost")

type Coordinator struct {
	db          *gorm.DB
	service     *Service
	sender      *SecureSender
	config      *config.Config
	maintenance func() bool
	enterWork   func() func()
	instanceID  string
}

func NewCoordinator(db *gorm.DB, cfg *config.Config, maintenance func() bool, enterWork func() func()) *Coordinator {
	timeout := 10 * time.Second
	if cfg != nil && cfg.WebhookRequestTimeoutSecs > 0 {
		timeout = time.Duration(cfg.WebhookRequestTimeoutSecs) * time.Second
	}
	return &Coordinator{
		db: db, service: NewService(db), sender: NewSecureSender(timeout), config: cfg,
		maintenance: maintenance, enterWork: enterWork, instanceID: "wh_" + uuid.NewString(),
	}
}

func (c *Coordinator) Run(ctx context.Context) {
	workers := 4
	poll := 500 * time.Millisecond
	if c.config != nil {
		if c.config.WebhookWorkers > 0 {
			workers = c.config.WebhookWorkers
		}
		if c.config.WebhookPollIntervalMS > 0 {
			poll = time.Duration(c.config.WebhookPollIntervalMS) * time.Millisecond
		}
	}
	var wg sync.WaitGroup
	wg.Add(workers + 2)
	go func() {
		defer wg.Done()
		c.dispatchLoop(ctx, poll)
	}()
	for i := 0; i < workers; i++ {
		go func(index int) {
			defer wg.Done()
			c.deliveryLoop(ctx, poll, fmt.Sprintf("%s_%d", c.instanceID, index))
		}(i)
	}
	go func() {
		defer wg.Done()
		c.cleanupLoop(ctx)
	}()
	<-ctx.Done()
	wg.Wait()
}

func (c *Coordinator) dispatchLoop(ctx context.Context, poll time.Duration) {
	backoff := pollBackoff{base: poll}
	timer := time.NewTimer(poll)
	defer timer.Stop()
	for {
		if !waitForWork(ctx, timer, eventWake) {
			return
		}
		worked := false
		c.withActiveWork(func() {
			limit := 100
			if c.config != nil && c.config.WebhookDispatchBatchSize > 0 {
				limit = c.config.WebhookDispatchBatchSize
			}
			count, err := c.service.DispatchBatch(ctx, c.instanceID+"_dispatcher", limit)
			worked = count > 0
			if err != nil {
				observability.Default.WebhookErrors.WithLabelValues("dispatch").Inc()
				slog.Error("Webhook dispatcher error", "error", err)
			}
		})
		timer.Reset(backoff.next(worked, rand.Float64()))
	}
}

func (c *Coordinator) deliveryLoop(ctx context.Context, poll time.Duration, workerID string) {
	backoff := pollBackoff{base: poll}
	timer := time.NewTimer(poll)
	defer timer.Stop()
	for {
		if !waitForWork(ctx, timer, deliveryWake) {
			return
		}
		worked := false
		var nextDue *time.Time
		c.withActiveWork(func() {
			limit := 25
			if c.config != nil && c.config.WebhookDeliveryBatchSize > 0 {
				limit = c.config.WebhookDeliveryBatchSize
			}
			deliveries, err := c.claimDeliveries(ctx, workerID, limit)
			worked = len(deliveries) > 0
			if err != nil {
				observability.Default.WebhookErrors.WithLabelValues("claim").Inc()
				slog.Error("Webhook claim error", "error", err)
				return
			}
			if !worked {
				if nextDue, err = c.nextDeliveryDue(ctx); err != nil {
					slog.Warn("Webhook next delivery lookup failed", "error", err)
				}
				return
			}
			// One wake reaches one idle worker. A worker that finds work
			// wakes another, so a burst fans out across the pool and the
			// chain stops at the first worker that finds nothing.
			database.Wake(webhookDeliveryChannel)
			// Keep the claim and every external send/finalization in one
			// drain unit. A restore cannot commit between delivery and its
			// durable attempt record.
			for i := range deliveries {
				if ctx.Err() != nil {
					return
				}
				c.processDelivery(ctx, &deliveries[i], workerID)
			}
		})
		delay := backoff.next(worked, rand.Float64())
		if nextDue != nil {
			delay = min(delay, max(poll, time.Until(*nextDue)))
		}
		timer.Reset(delay)
	}
}

// waitForWork blocks until the poll timer fires or another component signals
// new work. It reports false when ctx ends.
func waitForWork(ctx context.Context, timer *time.Timer, wake <-chan struct{}) bool {
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
	case <-wake:
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}
	return true
}

// nextDeliveryDue returns when the earliest scheduled retry or expired lease
// becomes claimable, so an idle worker sleeps until then rather than waiting
// for the full idle ceiling.
func (c *Coordinator) nextDeliveryDue(ctx context.Context) (*time.Time, error) {
	var due sql.NullTime
	err := c.db.WithContext(ctx).Raw(`
		SELECT MIN(CASE WHEN wd.status = 'pending' THEN wd.next_attempt_at ELSE wd.locked_until END)
		FROM webhook_deliveries wd
		JOIN webhook_endpoints we ON we.id = wd.webhook_endpoint_id
		WHERE we.status = 'active' AND wd.status IN ('pending', 'processing')`).Row().Scan(&due)
	if err != nil || !due.Valid {
		return nil, err
	}
	return &due.Time, nil
}

func (c *Coordinator) claimDeliveries(ctx context.Context, workerID string, limit int) ([]models.WebhookDelivery, error) {
	now := time.Now().UTC()
	leaseUntil := now.Add(c.deliveryLeaseDuration())
	var ids []uuid.UUID
	err := c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(`
			SELECT wd.id FROM webhook_deliveries wd
			JOIN webhook_endpoints we ON we.id = wd.webhook_endpoint_id
			WHERE we.status = 'active'
			  AND ((wd.status = 'pending' AND wd.next_attempt_at <= ?) OR (wd.status = 'processing' AND wd.locked_until < ?))
			ORDER BY wd.next_attempt_at ASC
			LIMIT ?
			FOR UPDATE SKIP LOCKED`, now, now, limit).Scan(&ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		return tx.Model(&models.WebhookDelivery{}).Where("id IN ?", ids).
			Updates(map[string]interface{}{"status": models.WebhookDeliveryProcessing, "locked_by": workerID, "locked_until": leaseUntil}).Error
	})
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	var deliveries []models.WebhookDelivery
	err = c.db.WithContext(ctx).Preload("Event").
		Where("id IN ? AND locked_by = ?", ids, workerID).Find(&deliveries).Error
	return deliveries, err
}

func (c *Coordinator) processDelivery(ctx context.Context, delivery *models.WebhookDelivery, workerID string) {
	renewed, err := c.renewDeliveryLease(ctx, delivery.ID, workerID)
	if err != nil {
		observability.Default.WebhookErrors.WithLabelValues("lease").Inc()
		slog.Error("Webhook delivery lease renewal failed", "delivery_id", delivery.ID, "error", err)
		return
	}
	if !renewed {
		// A later item in a sequentially processed batch may have been reclaimed
		// after its original lease expired. Never send from a stale claim.
		return
	}
	attemptNumber := delivery.AttemptCount + 1
	// Once an attempt has been claimed, allow it to finish during the server's
	// drain window even after the claim loops have been canceled.
	drainContext := context.WithoutCancel(ctx)
	sendCtx, cancel := context.WithTimeout(drainContext, c.sender.timeout)
	result := c.sender.Send(sendCtx, delivery, &delivery.Event, attemptNumber)
	cancel()

	now := time.Now().UTC()
	bodyHash := sha256.Sum256(result.RequestBody)
	attempt := models.WebhookAttempt{
		WebhookDeliveryID: delivery.ID, AttemptNumber: attemptNumber, TargetURL: delivery.TargetURL,
		StartedAt: now.Add(-result.Duration), FinishedAt: now, HTTPStatus: result.HTTPStatus,
		DurationMS: result.Duration.Milliseconds(), ErrorCode: result.ErrorCode,
		ErrorMessage: truncate(result.ErrorMessage, 2000), RequestHeaders: result.RequestHeaders,
		RequestBodyPreview: truncate(string(result.RequestBody), maxRequestPreview), RequestBodySHA256: hex.EncodeToString(bodyHash[:]),
		RequestBodyTruncated: len(result.RequestBody) > maxRequestPreview, ResponseHeaders: result.ResponseHeaders,
		ResponseBodyPreview: result.ResponseBody, ResponseBodyTruncated: result.ResponseBodyTruncated,
	}
	success := result.HTTPStatus != nil && *result.HTTPStatus >= 200 && *result.HTTPStatus < 300 && result.ErrorCode == ""
	retryable := shouldRetry(result)
	outcome := "failed"
	if success {
		outcome = "succeeded"
	} else if retryable && attemptNumber < 5 {
		outcome = "retry"
	}
	finalize := func(tx *gorm.DB, errorMessage string) error {
		updates := map[string]interface{}{
			"attempt_count": attemptNumber, "last_http_status": result.HTTPStatus,
			"last_duration_ms": result.Duration.Milliseconds(), "last_error_code": result.ErrorCode,
			"last_error_message": errorMessage, "locked_by": "", "locked_until": nil,
		}
		endpointUpdates := map[string]interface{}{}
		if success {
			updates["status"] = models.WebhookDeliverySucceeded
			updates["succeeded_at"] = now
			if !delivery.Event.IsTest {
				endpointUpdates["last_success_at"] = now
			}
		} else if retryable && attemptNumber < 5 {
			delay := retryDelay(attemptNumber + 1)
			if result.RetryAfter > delay {
				delay = result.RetryAfter
			}
			updates["status"] = models.WebhookDeliveryPending
			updates["next_attempt_at"] = now.Add(delay)
		} else {
			updates["status"] = models.WebhookDeliveryFailed
			updates["failed_at"] = now
			if !delivery.Event.IsTest {
				endpointUpdates["last_failure_at"] = now
			}
		}
		update := tx.Model(&models.WebhookDelivery{}).
			Where("id = ? AND locked_by = ?", delivery.ID, workerID).Updates(updates)
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected == 0 {
			return errLeaseLost
		}
		if len(endpointUpdates) > 0 {
			return tx.Model(&models.WebhookEndpoint{}).Where("id = ?", delivery.WebhookEndpointID).Updates(endpointUpdates).Error
		}
		return nil
	}
	err = c.db.WithContext(drainContext).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&attempt).Error; err != nil {
			return err
		}
		return finalize(tx, attempt.ErrorMessage)
	})
	if err != nil && !errors.Is(err, errLeaseLost) {
		// Without an outcome the delivery would be sent again every time its
		// claim expires, and never reach the attempt limit.
		observability.Default.WebhookErrors.WithLabelValues("log").Inc()
		slog.Error("Webhook attempt log could not be saved", "delivery_id", delivery.ID, "attempt", attemptNumber, "error", err)
		err = c.db.WithContext(drainContext).Transaction(func(tx *gorm.DB) error { return finalize(tx, logNotSaved) })
	}
	if err != nil {
		observability.Default.WebhookErrors.WithLabelValues("finalize").Inc()
		slog.Error("Webhook delivery finalize failed", "delivery_id", delivery.ID, "error", err)
	} else if !delivery.Event.IsTest {
		observability.Default.WebhookDeliveries.WithLabelValues(outcome).Inc()
	}
}

func (c *Coordinator) deliveryLeaseDuration() time.Duration {
	duration := c.sender.timeout + 15*time.Second
	if duration < 30*time.Second {
		return 30 * time.Second
	}
	return duration
}

func (c *Coordinator) renewDeliveryLease(ctx context.Context, deliveryID uuid.UUID, workerID string) (bool, error) {
	update := c.db.WithContext(ctx).Model(&models.WebhookDelivery{}).
		Where("id = ? AND status = ? AND locked_by = ?", deliveryID, models.WebhookDeliveryProcessing, workerID).
		Update("locked_until", time.Now().UTC().Add(c.deliveryLeaseDuration()))
	return update.RowsAffected == 1, update.Error
}

func shouldRetry(result SendResult) bool {
	if result.HTTPStatus == nil {
		switch result.ErrorCode {
		case "payload_invalid", "destination_blocked", "destination_invalid", "unsafe_redirect", "headers_invalid", "secret_unavailable":
			return false
		default:
			return true
		}
	}
	status := *result.HTTPStatus
	return status == 408 || status == 409 || status == 425 || status == 429 || status >= 500
}

func retryDelay(attempt int) time.Duration {
	var base time.Duration
	switch attempt {
	case 2:
		base = time.Minute
	case 3:
		base = 5 * time.Minute
	case 4:
		base = 30 * time.Minute
	default:
		base = 2 * time.Hour
	}
	// Jitter is delayed-only so an attempt never runs before the documented
	// base backoff while still spreading concurrent retries by up to 20%.
	factor := 1 + rand.Float64()*0.2
	return time.Duration(float64(base) * factor)
}

func (c *Coordinator) cleanupLoop(ctx context.Context) {
	c.cleanup(ctx)
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.cleanup(ctx)
		}
	}
}

func (c *Coordinator) cleanup(ctx context.Context) {
	c.withActiveWork(func() {
		c.cleanupActive(ctx)
	})
}

func (c *Coordinator) cleanupActive(ctx context.Context) {
	now := time.Now().UTC()
	if err := c.db.WithContext(ctx).Exec(`
		DELETE FROM webhook_deliveries
		WHERE id IN (SELECT id FROM webhook_deliveries WHERE retention_until < ? LIMIT 1000)`, now).Error; err != nil {
		observability.Default.WebhookErrors.WithLabelValues("cleanup").Inc()
		slog.Error("Webhook retention cleanup error", "error", err)
	}
	if err := c.db.WithContext(ctx).Exec(`
		DELETE FROM webhook_outbox_events
		WHERE id IN (
			SELECT wo.id FROM webhook_outbox_events wo
			LEFT JOIN webhook_deliveries wd ON wd.webhook_outbox_event_id = wo.id
			WHERE wd.id IS NULL AND wo.occurred_at < ?
			LIMIT 1000
		)`, now.Add(-24*time.Hour)).Error; err != nil {
		observability.Default.WebhookErrors.WithLabelValues("cleanup").Inc()
		slog.Error("Webhook outbox cleanup error", "error", err)
	}
	_ = c.db.WithContext(ctx).Exec(`
		UPDATE webhook_endpoints
		SET previous_signing_secret_ciphertext = '', previous_secret_expires_at = NULL
		WHERE id IN (
			SELECT id FROM webhook_endpoints
			WHERE previous_secret_expires_at IS NOT NULL AND previous_secret_expires_at < ?
			LIMIT 1000
		)`, now).Error
	_ = c.db.WithContext(ctx).Exec(`
		UPDATE webhook_deliveries
		SET status = ?, locked_by = '', locked_until = NULL
		WHERE id IN (
			SELECT id FROM webhook_deliveries
			WHERE status = ? AND locked_until < ?
			LIMIT 1000
		)`, models.WebhookDeliveryPending, models.WebhookDeliveryProcessing, now).Error
}

func (c *Coordinator) isMaintenance() bool {
	return c.maintenance != nil && c.maintenance()
}

func (c *Coordinator) withActiveWork(work func()) bool {
	leave := func() {}
	if c.enterWork != nil {
		leave = c.enterWork()
	}
	defer leave()
	if c.isMaintenance() {
		return false
	}
	work()
	return true
}

// idlePollCeiling bounds idle discovery. New work arrives through database
// notifications, so idle polling only recovers notifications lost while a
// listener reconnects.
const idlePollCeiling = 30 * time.Second

// pollBackoff jitters below the ceiling so idle discovery never exceeds it.
type pollBackoff struct{ base, delay time.Duration }

func (b *pollBackoff) next(worked bool, jitter float64) time.Duration {
	ceiling := max(b.base, idlePollCeiling)
	if worked {
		b.delay = b.base
		return b.base
	}
	if b.delay == 0 {
		b.delay = b.base
	}
	b.delay = min(b.delay*2, ceiling)
	return max(b.base, time.Duration(float64(b.delay)*(0.8+0.2*jitter)))
}
