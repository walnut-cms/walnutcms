package webhooks

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
)

type staticResolver []net.IPAddr

func (r staticResolver) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return r, nil
}

func TestSignPayloadCanonicalInput(t *testing.T) {
	body := []byte(`{"ok":true}`)
	got := SignPayload("whsec_test", "1720000000", body)
	mac := hmac.New(sha256.New, []byte("whsec_test"))
	_, _ = mac.Write(append([]byte("1720000000."), body...))
	want := "v1=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(got), []byte(want)) {
		t.Fatalf("signature mismatch: %s", got)
	}
	if !VerifySignature("whsec_test", "1720000000", body, got) {
		t.Fatal("constant-time verification rejected a valid signature")
	}
	if VerifySignature("wrong", "1720000000", body, got) {
		t.Fatal("verification accepted the wrong secret")
	}
}

func TestValidateResolvedURLRejectsMixedAnswers(t *testing.T) {
	target, _ := url.Parse("https://hooks.example.com/events")
	resolver := staticResolver{
		{IP: net.ParseIP("1.1.1.1")},
		{IP: net.ParseIP("127.0.0.1")},
	}
	if err := ValidateResolvedURL(context.Background(), resolver, target); err == nil {
		t.Fatal("mixed public/private DNS answers accepted")
	}
}

func TestDialContextTriesEveryValidatedAddress(t *testing.T) {
	first := net.ParseIP("192.0.1.1")
	second := net.ParseIP("192.0.1.2")
	sender := NewSecureSender(time.Second)
	sender.SetResolverForTests(staticResolver{{IP: first}, {IP: second}})
	var attempted []string
	sender.SetDialAddressForTests(func(_ context.Context, _, address string) (net.Conn, error) {
		attempted = append(attempted, address)
		if len(attempted) == 1 {
			return nil, fmt.Errorf("first address unavailable")
		}
		left, right := net.Pipe()
		right.Close()
		return left, nil
	})

	connection, err := sender.dialContext(context.Background(), "tcp", "hooks.example.com:443")
	if err != nil {
		t.Fatalf("second validated address was not attempted: %v", err)
	}
	connection.Close()
	want := []string{"192.0.1.1:443", "192.0.1.2:443"}
	if !reflect.DeepEqual(attempted, want) {
		t.Fatalf("unexpected dial attempts: got %v want %v", attempted, want)
	}
}

func TestDeliveryLeaseDurationCoversRequestTimeout(t *testing.T) {
	coordinator := &Coordinator{sender: NewSecureSender(10 * time.Second)}
	if got := coordinator.deliveryLeaseDuration(); got != 30*time.Second {
		t.Fatalf("unexpected default lease: %s", got)
	}
	coordinator.sender.timeout = 45 * time.Second
	if got := coordinator.deliveryLeaseDuration(); got != time.Minute {
		t.Fatalf("lease does not cover request timeout: %s", got)
	}
}

func TestCoordinatorGuardsClaimedWorkThroughFinalization(t *testing.T) {
	maintenance := false
	gateHeld := false
	entries := 0
	releases := 0
	coordinator := &Coordinator{
		maintenance: func() bool { return maintenance },
		enterWork: func() func() {
			entries++
			gateHeld = true
			return func() {
				releases++
				gateHeld = false
			}
		},
	}

	ran := coordinator.withActiveWork(func() {
		if !gateHeld {
			t.Fatal("webhook work ran outside the maintenance drain gate")
		}
	})
	if !ran || gateHeld || entries != 1 || releases != 1 {
		t.Fatalf("unexpected active work lifecycle: ran=%t held=%t entries=%d releases=%d", ran, gateHeld, entries, releases)
	}

	maintenance = true
	ran = coordinator.withActiveWork(func() {
		t.Fatal("webhook work ran during maintenance")
	})
	if ran || gateHeld || entries != 2 || releases != 2 {
		t.Fatalf("unexpected paused work lifecycle: ran=%t held=%t entries=%d releases=%d", ran, gateHeld, entries, releases)
	}
}

func TestRedactHeaders(t *testing.T) {
	headers := http.Header{
		"X-Secret":      []string{"do-not-log"},
		"X-Visible":     []string{"operational"},
		"Authorization": []string{"Bearer hidden"},
	}
	got := redactHeaders(headers, map[string]bool{"x-secret": true})
	if got["X-Secret"] != "[REDACTED]" || got["Authorization"] != "[REDACTED]" {
		t.Fatal("sensitive header value was retained")
	}
	if got["X-Visible"] != "operational" {
		t.Fatal("non-secret header was unexpectedly removed")
	}
}

func TestRetryContract(t *testing.T) {
	for _, status := range []int{408, 409, 425, 429, 500, 503} {
		if !shouldRetry(SendResult{HTTPStatus: &status}) {
			t.Errorf("status %d should retry", status)
		}
	}
	for _, status := range []int{400, 401, 404, 422} {
		if shouldRetry(SendResult{HTTPStatus: &status}) {
			t.Errorf("status %d should not retry", status)
		}
	}
	if shouldRetry(SendResult{ErrorCode: "destination_blocked"}) {
		t.Fatal("blocked destination should not retry")
	}
	if !shouldRetry(SendResult{ErrorCode: "dns_error"}) {
		t.Fatal("transient DNS error should retry")
	}
}

func TestRetryJitterBounds(t *testing.T) {
	for attempt, base := range map[int]time.Duration{
		2: time.Minute, 3: 5 * time.Minute, 4: 30 * time.Minute, 5: 2 * time.Hour,
	} {
		for range 100 {
			got := retryDelay(attempt)
			if got < base || got > time.Duration(float64(base)*1.2) {
				t.Fatalf("attempt %d outside jitter bounds: %s", attempt, got)
			}
		}
	}
}

func TestHealthDerivation(t *testing.T) {
	now := time.Now()
	if got := deriveHealthStatus(nil, 0, nil, now); got != "never_used" {
		t.Fatal(got)
	}
	healthy := make([]string, 20)
	for i := range healthy {
		healthy[i] = models.WebhookDeliverySucceeded
	}
	if got := deriveHealthStatus(healthy, 0, nil, now); got != "healthy" {
		t.Fatal(got)
	}
	healthy[0] = models.WebhookDeliveryFailed
	if got := deriveHealthStatus(healthy, 0, nil, now); got != "healthy" {
		t.Fatal(got)
	}
	healthy[1] = models.WebhookDeliveryFailed
	if got := deriveHealthStatus(healthy, 0, nil, now); got != "degraded" {
		t.Fatal(got)
	}
	healthy[2] = models.WebhookDeliveryFailed
	if got := deriveHealthStatus(healthy, 0, nil, now); got != "failing" {
		t.Fatal(got)
	}
}

// dialContext exercises dial-time DNS revalidation through the shared netguard
// client.
func (s *SecureSender) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	transport, ok := s.client.Transport.(*http.Transport)
	if !ok || transport.DialContext == nil {
		return nil, fmt.Errorf("secure sender transport is unavailable")
	}
	return transport.DialContext(ctx, network, address)
}
