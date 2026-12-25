package webhooks

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type Recorder struct {
	db      *gorm.DB
	context EventContext
}

func NewRecorder(db *gorm.DB, eventContext EventContext) *Recorder {
	return &Recorder{db: db, context: eventContext}
}

// recordBatchSize bounds one INSERT; each row carries a full event payload.
const recordBatchSize = 50

// Record stores the site's events whose type has an active subscriber. types
// lists every type build may return, and build runs only when at least one of
// them is subscribed to, so a mutation on a site without webhooks pays for one
// lookup instead of loading and copying the changed resource.
func (r *Recorder) Record(tx *gorm.DB, siteID string, types []string, build func() ([]DomainEvent, error)) error {
	if r == nil || r.context.Suppress {
		return nil
	}
	if tx == nil {
		tx = r.db
	}
	if tx == nil {
		return errors.New("webhook recorder database is unavailable")
	}
	if strings.TrimSpace(siteID) == "" {
		return errors.New("webhook event requires a site id")
	}
	for _, eventType := range types {
		if !IsKnownEventType(eventType) {
			return errors.New("unsupported webhook event type")
		}
	}

	var subscribed []string
	if err := tx.Table("webhook_event_subscriptions wes").
		Joins("JOIN webhook_endpoints we ON we.id = wes.webhook_endpoint_id").
		Where("we.site_id = ? AND we.status = ? AND wes.event_type IN ?", siteID, models.WebhookStatusActive, types).
		Distinct().Pluck("wes.event_type", &subscribed).Error; err != nil {
		return err
	}
	if len(subscribed) == 0 {
		return nil
	}

	events, err := build()
	if err != nil {
		return err
	}
	records := make([]models.WebhookOutboxEvent, 0, len(events))
	for _, event := range events {
		if !slices.Contains(subscribed, event.Type) {
			continue
		}
		record, err := r.outboxEvent(siteID, event)
		if err != nil {
			return err
		}
		records = append(records, record)
	}
	if len(records) == 0 {
		return nil
	}
	for batch := range slices.Chunk(records, recordBatchSize) {
		if err := tx.Create(&batch).Error; err != nil {
			return err
		}
	}
	return notifyEventRecorded(tx)
}

func (r *Recorder) outboxEvent(siteID string, event DomainEvent) (models.WebhookOutboxEvent, error) {
	if strings.TrimSpace(event.AggregateID) == "" {
		return models.WebhookOutboxEvent{}, errors.New("webhook event requires an aggregate id")
	}
	eventID, err := uuid.NewV7()
	if err != nil {
		return models.WebhookOutboxEvent{}, err
	}
	occurredAt := event.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = time.Now().UTC()
	}
	actorType := r.context.ActorType
	if actorType == "" {
		actorType = "system"
	}
	source := r.context.Source
	if source == "" {
		source = "system"
	}
	record := models.WebhookOutboxEvent{
		ID:            eventID,
		SiteID:        siteID,
		EventType:     event.Type,
		APIVersion:    models.WebhookAPIVersion,
		AggregateType: event.AggregateType,
		AggregateID:   event.AggregateID,
		ActorType:     actorType,
		Source:        source,
		CorrelationID: strings.TrimSpace(r.context.CorrelationID),
		Data:          event.Data,
		IsTest:        event.IsTest,
		OccurredAt:    occurredAt,
	}
	if actorID := strings.TrimSpace(r.context.ActorID); actorID != "" {
		record.ActorID = &actorID
	}
	return record, nil
}
