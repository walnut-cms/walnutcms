package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	appcrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pagination"
)

type DeliverySummary struct {
	ID               string     `json:"id"`
	EventID          string     `json:"event_id"`
	EventType        string     `json:"event_type"`
	Generation       int        `json:"generation"`
	Status           string     `json:"status"`
	IsTest           bool       `json:"test"`
	AttemptCount     int        `json:"attempt_count"`
	NextAttemptAt    time.Time  `json:"next_attempt_at"`
	LastHTTPStatus   *int       `json:"last_http_status,omitempty"`
	LastDurationMS   *int64     `json:"last_duration_ms,omitempty"`
	LastErrorCode    string     `json:"last_error_code,omitempty"`
	LastErrorMessage string     `json:"last_error_message,omitempty"`
	SucceededAt      *time.Time `json:"succeeded_at,omitempty"`
	FailedAt         *time.Time `json:"failed_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
}

type DeliveryDetail struct {
	DeliverySummary
	TargetURL       string                  `json:"target_url"`
	PreparedPayload models.JSONMap          `json:"prepared_payload,omitempty"`
	PayloadRedacted bool                    `json:"payload_redacted"`
	Attempts        []models.WebhookAttempt `json:"attempts"`
}

func (s *Service) DispatchBatch(ctx context.Context, workerID string, limit int) (int, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	now := time.Now().UTC()
	leaseUntil := now.Add(30 * time.Second)
	var ids []uuid.UUID
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(`
			SELECT id FROM webhook_outbox_events
			WHERE dispatched_at IS NULL AND (locked_until IS NULL OR locked_until < ?)
			ORDER BY occurred_at ASC
			LIMIT ?
			FOR UPDATE SKIP LOCKED`, now, limit).Scan(&ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		return tx.Model(&models.WebhookOutboxEvent{}).Where("id IN ?", ids).
			Updates(map[string]interface{}{"locked_by": workerID, "locked_until": leaseUntil}).Error
	})
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	processed := 0
	for _, id := range ids {
		if err := s.dispatchOne(ctx, id, workerID); err != nil {
			return processed, err
		}
		processed++
	}
	return processed, nil
}

func (s *Service) dispatchOne(ctx context.Context, id uuid.UUID, workerID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var event models.WebhookOutboxEvent
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&event, "id = ? AND dispatched_at IS NULL AND locked_by = ?", id, workerID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		var endpoints []models.WebhookEndpoint
		if err := tx.Distinct("webhook_endpoints.*").
			Joins("JOIN webhook_event_subscriptions wes ON wes.webhook_endpoint_id = webhook_endpoints.id").
			Where("webhook_endpoints.site_id = ? AND webhook_endpoints.status = ? AND wes.event_type = ? AND webhook_endpoints.created_at <= ?",
				event.SiteID, models.WebhookStatusActive, event.EventType, event.OccurredAt).
			Preload("Headers").Find(&endpoints).Error; err != nil {
			return err
		}
		var created int64
		for i := range endpoints {
			endpoint := &endpoints[i]
			if !MatchesFilters(&event, decodeFilters(endpoint.Filters)) {
				continue
			}
			delivery, err := prepareDelivery(&event, endpoint)
			if err != nil {
				return err
			}
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(delivery)
			if result.Error != nil {
				return result.Error
			}
			created += result.RowsAffected
		}
		if created > 0 {
			if err := notifyDeliveriesReady(tx); err != nil {
				return err
			}
		}
		now := time.Now().UTC()
		return tx.Model(&event).Updates(map[string]interface{}{
			"dispatched_at": now, "locked_by": "", "locked_until": nil,
		}).Error
	})
}

func prepareDelivery(event *models.WebhookOutboxEvent, endpoint *models.WebhookEndpoint) (*models.WebhookDelivery, error) {
	payload, err := BuildPayload(event, endpoint)
	if err != nil {
		return nil, err
	}
	headers := make(map[string]string, len(endpoint.Headers))
	secretHeaderNames := make([]string, 0, len(endpoint.Headers))
	for _, header := range endpoint.Headers {
		value, err := appcrypto.DecryptString(header.ValueCiphertext)
		if err != nil {
			return nil, err
		}
		headers[header.Name] = value
		if header.IsSecret {
			secretHeaderNames = append(secretHeaderNames, header.Name)
		}
	}
	headersCiphertext, err := encodeHeaders(headers, secretHeaderNames)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	return &models.WebhookDelivery{
		WebhookOutboxEventID:      event.ID,
		WebhookEndpointID:         endpoint.ID,
		Status:                    models.WebhookDeliveryPending,
		NextAttemptAt:             now,
		RetentionUntil:            now.Add(time.Duration(endpoint.LogRetentionDays) * 24 * time.Hour),
		PreparedPayload:           payload,
		TargetURL:                 endpoint.URL,
		HeadersSnapshotCiphertext: headersCiphertext,
		SigningSecretCiphertext:   endpoint.SigningSecretCiphertext,
	}, nil
}

func (s *Service) ListDeliveries(siteID, endpointID, status string, test *bool, limit, offset int) ([]DeliverySummary, int64, error) {
	id, err := uuid.Parse(endpointID)
	if err != nil {
		return nil, 0, ErrNotFound
	}
	limit, offset = pagination.Normalize(limit, offset, 20, pagination.MaxLimit)
	query := s.db.Model(&models.WebhookDelivery{}).
		Joins("JOIN webhook_endpoints we ON we.id = webhook_deliveries.webhook_endpoint_id").
		Joins("JOIN webhook_outbox_events wo ON wo.id = webhook_deliveries.webhook_outbox_event_id").
		Where("we.site_id = ? AND webhook_deliveries.webhook_endpoint_id = ?", siteID, id)
	if status != "" {
		query = query.Where("webhook_deliveries.status = ?", status)
	}
	if test != nil {
		query = query.Where("wo.is_test = ?", *test)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var deliveries []models.WebhookDelivery
	// A list row shows none of the payload or credential columns, which can
	// hold megabytes per delivery.
	if err := query.Omit("PreparedPayload", "HeadersSnapshotCiphertext", "SigningSecretCiphertext").
		Preload("Event", func(db *gorm.DB) *gorm.DB { return db.Select("id", "event_type", "is_test") }).
		Order("webhook_deliveries.created_at DESC").
		Limit(limit).Offset(offset).Find(&deliveries).Error; err != nil {
		return nil, 0, err
	}
	result := make([]DeliverySummary, 0, len(deliveries))
	for _, delivery := range deliveries {
		result = append(result, deliverySummary(delivery))
	}
	return result, total, nil
}

func (s *Service) GetDelivery(siteID, endpointID, deliveryID string, includePayload bool) (*DeliveryDetail, error) {
	var delivery models.WebhookDelivery
	if err := s.db.
		Joins("JOIN webhook_endpoints we ON we.id = webhook_deliveries.webhook_endpoint_id").
		Where("we.site_id = ? AND webhook_deliveries.webhook_endpoint_id = ? AND webhook_deliveries.id = ?", siteID, endpointID, deliveryID).
		Preload("Event").First(&delivery).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var attempts []models.WebhookAttempt
	if err := s.db.Where("webhook_delivery_id = ?", delivery.ID).
		Order("attempt_number ASC").Find(&attempts).Error; err != nil {
		return nil, err
	}
	detail := &DeliveryDetail{
		DeliverySummary: deliverySummary(delivery),
		TargetURL:       delivery.TargetURL,
		PayloadRedacted: !includePayload,
		Attempts:        attempts,
	}
	if includePayload {
		detail.PreparedPayload = delivery.PreparedPayload
	} else {
		for i := range detail.Attempts {
			detail.Attempts[i].RequestBodyPreview = ""
			detail.Attempts[i].ResponseBodyPreview = ""
			detail.Attempts[i].RequestHeaders = models.JSONMap{}
			detail.Attempts[i].ResponseHeaders = models.JSONMap{}
		}
	}
	return detail, nil
}

func (s *Service) Replay(siteID, endpointID, deliveryID string) (*models.WebhookDelivery, error) {
	var created models.WebhookDelivery
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var original models.WebhookDelivery
		if err := tx.Joins("JOIN webhook_endpoints we ON we.id = webhook_deliveries.webhook_endpoint_id").
			Where("we.site_id = ? AND webhook_deliveries.webhook_endpoint_id = ? AND webhook_deliveries.id = ?", siteID, endpointID, deliveryID).
			First(&original).Error; err != nil {
			return err
		}
		var endpoint models.WebhookEndpoint
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("log_retention_days").First(&endpoint, "id = ?", original.WebhookEndpointID).Error; err != nil {
			return err
		}
		var maximum int
		if err := tx.Model(&models.WebhookDelivery{}).
			Where("webhook_outbox_event_id = ? AND webhook_endpoint_id = ?", original.WebhookOutboxEventID, original.WebhookEndpointID).
			Select("COALESCE(MAX(generation), 0)").Scan(&maximum).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		created = models.WebhookDelivery{
			WebhookOutboxEventID:      original.WebhookOutboxEventID,
			WebhookEndpointID:         original.WebhookEndpointID,
			Generation:                maximum + 1,
			ReplayOfID:                &original.ID,
			Status:                    models.WebhookDeliveryPending,
			NextAttemptAt:             now,
			RetentionUntil:            now.Add(time.Duration(endpoint.LogRetentionDays) * 24 * time.Hour),
			PreparedPayload:           cloneMap(original.PreparedPayload),
			TargetURL:                 original.TargetURL,
			HeadersSnapshotCiphertext: original.HeadersSnapshotCiphertext,
			SigningSecretCiphertext:   original.SigningSecretCiphertext,
		}
		if err := tx.Create(&created).Error; err != nil {
			return err
		}
		return notifyDeliveriesReady(tx)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &created, err
}

func (s *Service) CreateTestDelivery(siteID, endpointID, eventType string) (*models.WebhookDelivery, error) {
	if !IsKnownEventType(eventType) {
		return nil, apperror.Invalid("unsupported event type")
	}
	var created *models.WebhookDelivery
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var endpoint models.WebhookEndpoint
		if err := tx.Preload("Headers").Preload("Subscriptions").
			First(&endpoint, "id = ? AND site_id = ?", endpointID, siteID).Error; err != nil {
			return err
		}
		subscribed := false
		for _, subscription := range endpoint.Subscriptions {
			if subscription.EventType == eventType {
				subscribed = true
			}
		}
		if !subscribed {
			return apperror.Invalid("test event must be subscribed by the endpoint")
		}
		eventID, err := uuid.NewV7()
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		event := models.WebhookOutboxEvent{
			ID: eventID, SiteID: siteID, EventType: eventType, APIVersion: models.WebhookAPIVersion,
			AggregateType: "test", AggregateID: "test", ActorType: "system", Source: "system",
			CorrelationID: "test_" + uuid.NewString(), Data: sampleData(eventType), IsTest: true,
			OccurredAt: now, DispatchedAt: &now,
		}
		if err := tx.Create(&event).Error; err != nil {
			return err
		}
		created, err = prepareDelivery(&event, &endpoint)
		if err != nil {
			return err
		}
		if err := tx.Create(created).Error; err != nil {
			return err
		}
		return notifyDeliveriesReady(tx)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return created, err
}

func deliverySummary(delivery models.WebhookDelivery) DeliverySummary {
	return DeliverySummary{
		ID: delivery.ID.String(), EventID: ExternalEventID(delivery.WebhookOutboxEventID.String()),
		EventType: delivery.Event.EventType, Generation: delivery.Generation, Status: delivery.Status,
		IsTest: delivery.Event.IsTest, AttemptCount: delivery.AttemptCount, NextAttemptAt: delivery.NextAttemptAt,
		LastHTTPStatus: delivery.LastHTTPStatus, LastDurationMS: delivery.LastDurationMS,
		LastErrorCode: delivery.LastErrorCode, LastErrorMessage: delivery.LastErrorMessage,
		SucceededAt: delivery.SucceededAt, FailedAt: delivery.FailedAt, CreatedAt: delivery.CreatedAt,
	}
}

func sampleData(eventType string) models.JSONMap {
	now := time.Now().UTC()
	if strings.HasPrefix(eventType, "asset.") {
		return models.JSONMap{
			"id": "asset_test", "filename": "example.jpg", "url": "https://cdn.example.com/example.jpg",
			"mime_type": "image/jpeg", "size_bytes": 1024, "alt_text": "Example asset", "created_at": now,
		}
	}
	if strings.HasPrefix(eventType, "content_type.") {
		return models.JSONMap{"id": "type_test", "key": "article", "name": "Article", "schema": models.JSONMap{}}
	}
	if eventType == EventWorkflowUpdated {
		return models.JSONMap{"id": "workflow_test", "key": "editorial_default", "name": "Editorial workflow", "workflow": models.JSONMap{}}
	}
	return models.JSONMap{
		"id": "entry_test", "content_type_id": "type_test", "content_type_key": "article",
		"slug": "example", "display_title": "Example entry", "version": 1,
		"previous_stage_key": "draft", "current_stage_key": "published",
		"published_at": now, "created_at": now, "updated_at": now,
		"document": models.JSONMap{"title": "Example entry"}, "taxonomies": models.JSONMap{},
	}
}

func marshalPreparedPayload(payload models.JSONMap) ([]byte, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal webhook payload: %w", err)
	}
	if len(encoded) > 2<<20 {
		return nil, errors.New("prepared webhook payload exceeds 2 MiB")
	}
	return encoded, nil
}
