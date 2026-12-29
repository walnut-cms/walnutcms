package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func completeResendConfig() GlobalConfig {
	return GlobalConfig{
		Public: map[string]interface{}{
			"provider":       EmailProviderResend,
			"from_email":     "noreply@example.com",
			"from_name":      `Café "Walnut"`,
			"reply_to_email": "support@example.com",
		},
		Secrets: map[string]string{"resend_api_key": "re_test"},
	}
}

func startResendPlugin(t *testing.T, config GlobalConfig, handler http.HandlerFunc) *EmailPlugin {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	plugin := NewEmailPlugin()
	if err := plugin.Start(context.Background(), config); err != nil {
		t.Fatalf("start email plugin: %v", err)
	}
	sender, ok := plugin.active.Load().sender.(*resendSender)
	if !ok {
		t.Fatalf("expected a Resend sender, got %T", plugin.active.Load().sender)
	}
	if sender.endpoint != "https://api.resend.com/emails" {
		t.Fatalf("unexpected endpoint %q", sender.endpoint)
	}
	sender.endpoint = server.URL
	return plugin
}

func TestResendConfigStatusOnlyNeedsResendSettings(t *testing.T) {
	plugin := NewEmailPlugin()
	status := plugin.ConfigStatus(GlobalConfig{Public: map[string]interface{}{"provider": EmailProviderResend}})
	if expected := []string{"from_email", "from_name", "resend_api_key"}; !reflect.DeepEqual(status.Missing, expected) {
		t.Fatalf("expected missing fields %v, got %v", expected, status.Missing)
	}
	if status := plugin.ConfigStatus(completeResendConfig()); !status.IsConfigured {
		t.Fatalf("expected a complete configuration, missing %v", status.Missing)
	}
	unknown := plugin.ConfigStatus(GlobalConfig{Public: map[string]interface{}{"provider": "pigeon"}})
	if unknown.IsConfigured || !reflect.DeepEqual(unknown.Missing, []string{"provider"}) {
		t.Fatalf("expected an unknown provider to be reported, got %+v", unknown)
	}
}

func TestResendSendBuildsExpectedRequest(t *testing.T) {
	var body map[string]interface{}
	var header http.Header
	plugin := startResendPlugin(t, completeResendConfig(), func(w http.ResponseWriter, r *http.Request) {
		header = r.Header
		if r.Method != http.MethodPost {
			t.Errorf("unexpected method %s", r.Method)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = w.Write([]byte(`{"id":"49a3999c"}`))
	})

	if err := plugin.Send(context.Background(), EmailMessage{
		ID: "message-1", To: []string{"editor@example.com"}, Subject: "Welcome ✓", HTML: "<p>Hello, editor.</p>",
	}); err != nil {
		t.Fatalf("send email: %v", err)
	}
	expected := map[string]interface{}{
		"from":     `"Café \"Walnut\"" <noreply@example.com>`,
		"to":       []interface{}{"editor@example.com"},
		"subject":  "Welcome ✓",
		"html":     "<p>Hello, editor.</p>",
		"reply_to": "support@example.com",
	}
	if !reflect.DeepEqual(body, expected) {
		t.Fatalf("unexpected request body %v", body)
	}
	if got := header.Get("Authorization"); got != "Bearer re_test" {
		t.Fatalf("unexpected authorization header %q", got)
	}
	if got := header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("unexpected content type %q", got)
	}
}

func TestResendIdempotencyKeyFollowsMessageAndPayload(t *testing.T) {
	var keys []string
	plugin := startResendPlugin(t, completeResendConfig(), func(_ http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
	})
	send := func(message EmailMessage) {
		t.Helper()
		if err := plugin.Send(context.Background(), message); err != nil {
			t.Fatalf("send email: %v", err)
		}
	}
	message := EmailMessage{ID: "message-1", To: []string{"editor@example.com"}, Subject: "Hello", HTML: "<p>One</p>"}
	send(message)
	send(message)
	message.HTML = "<p>Two</p>"
	send(message)
	message.ID = ""
	send(message)

	if !strings.HasPrefix(keys[0], "message-1-") || keys[0] != keys[1] {
		t.Fatalf("expected a retry to reuse its key, got %v", keys)
	}
	if keys[2] == keys[0] {
		t.Fatalf("expected a changed payload to use a new key, got %v", keys)
	}
	if keys[3] != "" {
		t.Fatalf("expected no key without a message ID, got %q", keys[3])
	}
}

func TestResendSendReportsProviderErrorsWithoutTheKey(t *testing.T) {
	for name, testCase := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"documented error": {http.StatusForbidden, `{"statusCode":403,"name":"validation_error","message":"The example.com domain is not verified."}`, "403 Forbidden: The example.com domain is not verified."},
		"unreadable error": {http.StatusBadGateway, `<html>bad gateway</html>`, "502 Bad Gateway"},
	} {
		t.Run(name, func(t *testing.T) {
			plugin := startResendPlugin(t, completeResendConfig(), func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(testCase.status)
				_, _ = w.Write([]byte(testCase.body))
			})
			err := plugin.Send(context.Background(), EmailMessage{To: []string{"editor@example.com"}})
			if err == nil || !strings.HasSuffix(err.Error(), "Resend: "+testCase.want) {
				t.Fatalf("expected error ending in %q, got %v", testCase.want, err)
			}
			if strings.Contains(err.Error(), "re_test") {
				t.Fatalf("error leaks the API key: %v", err)
			}
		})
	}
}

func TestEmailConfigRejectsUnusableValues(t *testing.T) {
	plugin := NewEmailPlugin()
	for field, value := range map[string]string{
		"provider":       "pigeon",
		"from_email":     "WalnutCMS <noreply@example.com>",
		"reply_to_email": "support",
		"from_name":      "Walnut\nCMS",
	} {
		config := completeResendConfig()
		config.Public[field] = value
		err := plugin.ValidateConfig(config)
		var configErr *ConfigError
		if !errors.As(err, &configErr) || !strings.HasPrefix(configErr.Reason, field) {
			t.Fatalf("expected %s to be rejected, got %v", field, err)
		}
		if !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("expected %v to count as a configuration error", err)
		}
	}
	if err := plugin.ValidateConfig(GlobalConfig{Public: map[string]interface{}{}}); err != nil {
		t.Fatalf("expected unfinished settings to be accepted, got %v", err)
	}
}

func TestEmailDetailReportsBothProvidersWithoutSecrets(t *testing.T) {
	config := completeSESConfig()
	config.Secrets["resend_api_key"] = "re_test"
	expected := map[string]interface{}{
		"provider":                     EmailProviderSES,
		"region":                       "us-east-1",
		"from_email":                   "noreply@example.com",
		"from_name":                    "WalnutCMS",
		"reply_to_email":               "support@example.com",
		"access_key_id_configured":     true,
		"secret_access_key_configured": true,
		"resend_api_key_configured":    true,
	}
	if detail := NewEmailPlugin().Detail(config); !reflect.DeepEqual(detail, expected) {
		t.Fatalf("unexpected detail %v", detail)
	}
}
