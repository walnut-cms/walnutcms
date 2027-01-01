package webhooks

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	appcrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/testdatabase"
)

// PostgreSQL refuses text that is not UTF-8 or holds a NUL. An attempt that
// cannot be saved leaves its delivery claimed, so it is sent again every time
// the claim expires.
func TestDeliveryIsRecordedWhateverTheReceiverReplies(t *testing.T) {
	connection := testdatabase.IsolatedURL(t)
	if err := database.RunMigrations(connection); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenWithPool(context.Background(), connection, 4, 2, time.Minute, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	appcrypto.Init("test-encryption-key-at-least-32-characters")
	secret, err := appcrypto.EncryptString("whsec_test")
	if err != nil {
		t.Fatal(err)
	}
	headers, err := encodeHeaders(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	site := models.Site{ID: "site-one", Name: "Site one", IsActive: true}
	if err := db.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	endpoint := models.WebhookEndpoint{
		ID: uuid.New(), SiteID: site.ID, Name: "receiver", URL: "https://1.1.1.1/hook", Status: models.WebhookStatusActive,
		APIVersion: models.WebhookAPIVersion, PayloadMode: models.WebhookPayloadFull, Filters: models.JSONMap{},
		PayloadMappings: models.JSONMap{}, SigningSecretCiphertext: secret, LogRetentionDays: 30,
	}
	if err := db.Create(&endpoint).Error; err != nil {
		t.Fatal(err)
	}

	// Stands in for any value the database refuses that nothing cleans yet.
	if err := db.Exec(`ALTER TABLE webhook_attempts ADD CHECK (response_body_preview <> 'refused')`).Error; err != nil {
		t.Fatal(err)
	}

	const ok = "HTTP/1.1 200 OK\r\nConnection: close\r\n"
	tests := []struct {
		name, reply     string
		payload         models.JSONMap
		status          string
		responsePreview string
		errorMessage    string
		logRefused      bool
	}{
		{name: "plain", reply: ok + "\r\nfine", status: models.WebhookDeliverySucceeded, responsePreview: "fine"},
		{name: "body in another encoding", reply: ok + "\r\ncaf\xe9", status: models.WebhookDeliverySucceeded, responsePreview: "caf\uFFFD"},
		{name: "body with a NUL", reply: ok + "\r\na\x00b", status: models.WebhookDeliverySucceeded, responsePreview: "ab"},
		{
			name: "body cut inside a character", reply: ok + "\r\n" + strings.Repeat("a", maxResponsePreview-1) + "é and more",
			status: models.WebhookDeliverySucceeded, responsePreview: strings.Repeat("a", maxResponsePreview-1),
		},
		{
			name: "long body in another encoding", reply: ok + "\r\nfine" + strings.Repeat("\x80", maxResponsePreview),
			status: models.WebhookDeliverySucceeded, responsePreview: "fine\uFFFD",
		},
		{name: "log refused after a success", reply: ok + "\r\nrefused", status: models.WebhookDeliverySucceeded, errorMessage: logNotSaved, logRefused: true},
		{
			name: "log refused after a failure", reply: "HTTP/1.1 500 Oops\r\nConnection: close\r\n\r\nrefused",
			status: models.WebhookDeliveryPending, errorMessage: logNotSaved, logRefused: true,
		},
		{name: "header in another encoding", reply: ok + "X-Note: caf\xe9\r\n\r\nfine", status: models.WebhookDeliverySucceeded, responsePreview: "fine"},
		{
			name: "status text in another encoding", reply: "HTTP/1.1 400 caf\xe9\x00\r\nConnection: close\r\n\r\n",
			status: models.WebhookDeliveryFailed, errorMessage: "400 caf\uFFFD",
		},
		{
			// The opening `{"text":"` is nine bytes, so the limit falls inside a letter.
			name: "request cut inside a character", reply: ok + "\r\nfine", payload: models.JSONMap{"text": strings.Repeat("é", maxRequestPreview)},
			status: models.WebhookDeliverySucceeded, responsePreview: "fine",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sent := 0
			receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent++
				_, _ = io.Copy(io.Discard, r.Body)
				conn, _, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				_, _ = io.WriteString(conn, test.reply)
			}))
			defer receiver.Close()
			coordinator := NewCoordinator(db, nil, nil, nil)
			transport := receiver.Client().Transport.(*http.Transport).Clone()
			transport.TLSClientConfig.ServerName = "example.com"
			transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, receiver.Listener.Addr().String())
			}
			coordinator.sender.client = &http.Client{Transport: transport}

			payload := test.payload
			if payload == nil {
				payload = models.JSONMap{"ok": true}
			}
			event := models.WebhookOutboxEvent{
				ID: uuid.New(), SiteID: site.ID, EventType: EventContentCreated, APIVersion: models.WebhookAPIVersion,
				AggregateType: "content", AggregateID: "entry", ActorType: "system", Source: "system",
				Data: models.JSONMap{}, OccurredAt: time.Now(),
			}
			if err := db.Create(&event).Error; err != nil {
				t.Fatal(err)
			}
			delivery := models.WebhookDelivery{
				ID: uuid.New(), WebhookOutboxEventID: event.ID, WebhookEndpointID: endpoint.ID, Status: models.WebhookDeliveryPending,
				NextAttemptAt: time.Now().Add(-time.Minute), RetentionUntil: time.Now().Add(time.Hour), PreparedPayload: payload,
				TargetURL: endpoint.URL, HeadersSnapshotCiphertext: headers, SigningSecretCiphertext: secret,
			}
			if err := db.Create(&delivery).Error; err != nil {
				t.Fatal(err)
			}

			claimed, err := coordinator.claimDeliveries(context.Background(), "worker", 1)
			if err != nil || len(claimed) != 1 {
				t.Fatalf("claimed %d deliveries, err=%v", len(claimed), err)
			}
			coordinator.processDelivery(context.Background(), &claimed[0], "worker")

			// No other case may pick this delivery up again if saving it failed.
			t.Cleanup(func() { db.Delete(&models.WebhookDelivery{}, "id = ?", delivery.ID) })
			var saved models.WebhookDelivery
			if err := db.First(&saved, "id = ?", delivery.ID).Error; err != nil {
				t.Fatal(err)
			}
			if sent != 1 || saved.Status != test.status || saved.AttemptCount != 1 {
				t.Fatalf("sent %d times: status %q, %d attempts", sent, saved.Status, saved.AttemptCount)
			}
			if test.status == models.WebhookDeliveryPending && time.Until(saved.NextAttemptAt) < 50*time.Second {
				t.Errorf("next attempt in %s, want the usual delay", time.Until(saved.NextAttemptAt))
			}
			if test.logRefused {
				if saved.LastErrorMessage != test.errorMessage {
					t.Errorf("error message: %q", saved.LastErrorMessage)
				}
				return
			}
			var attempt models.WebhookAttempt
			if err := db.First(&attempt, "webhook_delivery_id = ?", delivery.ID).Error; err != nil {
				t.Fatal(err)
			}
			if attempt.ResponseBodyPreview != test.responsePreview {
				t.Errorf("response preview: got %d bytes ending %q", len(attempt.ResponseBodyPreview), tail(attempt.ResponseBodyPreview))
			}
			if attempt.ErrorMessage != test.errorMessage || saved.LastErrorMessage != test.errorMessage {
				t.Errorf("error message: attempt %q, delivery %q", attempt.ErrorMessage, saved.LastErrorMessage)
			}
			if test.payload != nil && (!attempt.RequestBodyTruncated || !strings.HasSuffix(attempt.RequestBodyPreview, "é")) {
				t.Errorf("request preview: truncated=%v ending %q", attempt.RequestBodyTruncated, tail(attempt.RequestBodyPreview))
			}
		})
	}
}

func tail(value string) string { return value[max(0, len(value)-8):] }
