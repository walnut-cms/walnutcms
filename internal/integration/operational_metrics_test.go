package integration

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func TestOperationalMetricsReadDurableState(t *testing.T) {
	env, fixtures := setupSeed(t)
	now := time.Now().UTC().Truncate(time.Second)
	due, future := now.Add(-10*time.Minute), now.Add(time.Hour)
	for _, id := range []string{plugins.EmailPluginID, plugins.OpenAIPluginID} {
		if err := env.DB.Model(&models.Plugin{}).Where("id = ?", id).Updates(map[string]interface{}{"enabled": id == plugins.EmailPluginID, "health_status": models.PluginHealthFailed}).Error; err != nil {
			t.Fatal(err)
		}
	}
	// A plugin left by a newer release never runs here, so it is not a failure.
	if err := env.DB.Create(&models.Plugin{ID: "search.newer_release", Kind: string(models.PluginKindBuiltin), Enabled: true, HealthStatus: string(models.PluginHealthFailed)}).Error; err != nil {
		t.Fatal(err)
	}
	active := models.WebhookEndpoint{SiteID: fixtures.Site.ID, Name: "active", URL: "https://example.com/hooks", Status: models.WebhookStatusActive}
	paused := models.WebhookEndpoint{SiteID: fixtures.Site.ID, Name: "paused", URL: "https://example.com/hooks", Status: models.WebhookStatusPaused}
	for _, endpoint := range []*models.WebhookEndpoint{&active, &paused} {
		if err := env.DB.Create(endpoint).Error; err != nil {
			t.Fatal(err)
		}
	}
	event := models.WebhookOutboxEvent{ID: uuid.New(), SiteID: fixtures.Site.ID, EventType: "content.updated", AggregateType: "content_entry", AggregateID: fixtures.ArticleEntry.ID.String(), ActorType: "system", Source: "system", OccurredAt: due}
	testEvent := event
	testEvent.ID, testEvent.IsTest = uuid.New(), true
	for _, value := range []*models.WebhookOutboxEvent{&event, &testEvent} {
		if err := env.DB.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, value := range []struct {
		endpoint, event uuid.UUID
		status          string
		next            time.Time
		lease           *time.Time
	}{
		{active.ID, event.ID, models.WebhookDeliveryPending, due, nil},
		{active.ID, event.ID, models.WebhookDeliveryPending, future, nil},
		{active.ID, event.ID, models.WebhookDeliveryProcessing, due.Add(-time.Hour), &future},
		{paused.ID, event.ID, models.WebhookDeliveryPending, due.Add(-time.Hour), nil},
		{active.ID, testEvent.ID, models.WebhookDeliveryPending, due.Add(-time.Hour), nil},
	} {
		delivery := models.WebhookDelivery{WebhookEndpointID: value.endpoint, WebhookOutboxEventID: value.event, Generation: i, Status: value.status, NextAttemptAt: value.next, LockedUntil: value.lease, RetentionUntil: future}
		if err := env.DB.Create(&delivery).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, probe := range services.OperationalProbes(env.DB) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		values, err := probe.Read(ctx)
		cancel()
		if err != nil {
			t.Fatalf("%s: %v", probe.Name, err)
		}
		switch probe.Name {
		case "plugins":
			if values["plugins_failed"] != 1 {
				t.Fatalf("disabled plugin counted: %+v", values)
			}
		case "webhooks":
			if values["webhook_outbox_pending"] != 1 || values["webhook_deliveries_pending"] != 3 || values["webhook_delivery_oldest_due_timestamp_seconds"] != float64(due.Unix()) {
				t.Fatalf("incorrect backlog: %+v", values)
			}
		case "backups":
			if values["backup_enabled"] != 0 || values["backup_freshness_deadline_timestamp_seconds"] != 0 {
				t.Fatalf("disabled backup reported overdue: %+v", values)
			}
		}
	}
}
