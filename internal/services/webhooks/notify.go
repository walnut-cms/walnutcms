package webhooks

import (
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

// Writers notify inside the transaction that creates the work, so replicas
// wake only after it commits. Each channel wakes one loop type: recorded
// events wake the dispatcher, and claimable deliveries wake delivery workers.
const (
	webhookEventChannel    = "walnut_webhook_events"
	webhookDeliveryChannel = "walnut_webhook_deliveries"
)

var (
	eventWake    = database.Subscribe(webhookEventChannel)
	deliveryWake = database.Subscribe(webhookDeliveryChannel)
)

func notifyEventRecorded(tx *gorm.DB) error {
	return database.Notify(tx, webhookEventChannel)
}

func notifyDeliveriesReady(tx *gorm.DB) error {
	return database.Notify(tx, webhookDeliveryChannel)
}

// notifyIfActive wakes delivery workers when an endpoint may have resumed, so
// deliveries held while it was paused are claimed immediately.
func notifyIfActive(tx *gorm.DB, status string) error {
	if status != models.WebhookStatusActive {
		return nil
	}
	return notifyDeliveriesReady(tx)
}
