package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	appcrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/netguard"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

const (
	maxRequestPreview  = 256 << 10
	maxResponsePreview = 64 << 10
)

type Resolver = netguard.Resolver

type SendResult struct {
	HTTPStatus            *int
	Duration              time.Duration
	ErrorCode             string
	ErrorMessage          string
	RequestHeaders        models.JSONMap
	RequestBody           []byte
	ResponseHeaders       models.JSONMap
	ResponseBody          string
	ResponseBodyTruncated bool
	RetryAfter            time.Duration
}

type SecureSender struct {
	guard   *netguard.Client
	client  *http.Client
	timeout time.Duration
}

func NewSecureSender(timeout time.Duration) *SecureSender {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	policy := netguard.DefaultWebhookPolicy()
	policy.RequestTimeout = timeout
	policy.ResponseHeaderTimeout = timeout
	guard := netguard.NewClient(policy)
	return &SecureSender{
		guard:   guard,
		client:  guard.HTTPClient(),
		timeout: timeout,
	}
}

func (s *SecureSender) Send(ctx context.Context, delivery *models.WebhookDelivery, event *models.WebhookOutboxEvent, attempt int) SendResult {
	started := time.Now()
	result := SendResult{}
	body, err := marshalPreparedPayload(delivery.PreparedPayload)
	if err != nil {
		result.ErrorCode, result.ErrorMessage = "payload_invalid", err.Error()
		return result
	}
	target, err := url.Parse(delivery.TargetURL)
	if err != nil {
		result.ErrorCode, result.ErrorMessage = "destination_invalid", err.Error()
		return result
	}
	if err := ValidateResolvedURL(ctx, nil, target); err != nil {
		result.ErrorCode, result.ErrorMessage = "destination_blocked", err.Error()
		return result
	}
	customHeaders, secretHeaderNames, err := decodeHeaders(delivery.HeadersSnapshotCiphertext)
	if err != nil {
		result.ErrorCode, result.ErrorMessage = "headers_invalid", err.Error()
		return result
	}
	secret, err := appcrypto.DecryptString(delivery.SigningSecretCiphertext)
	if err != nil {
		result.ErrorCode, result.ErrorMessage = "secret_unavailable", err.Error()
		return result
	}
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		result.ErrorCode, result.ErrorMessage = "request_invalid", err.Error()
		return result
	}
	for key, value := range customHeaders {
		req.Header.Set(key, value)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "WalnutCMS-Webhooks/1.0")
	req.Header.Set("Walnut-Event-ID", ExternalEventID(event.ID.String()))
	req.Header.Set("Walnut-Event-Type", event.EventType)
	req.Header.Set("Walnut-Delivery-ID", delivery.ID.String())
	req.Header.Set("Walnut-Attempt", strconv.Itoa(attempt))
	req.Header.Set("Walnut-Timestamp", timestamp)
	req.Header.Set("Idempotency-Key", ExternalEventID(event.ID.String()))
	req.Header.Set("Walnut-Signature", SignPayload(secret, timestamp, body))
	result.RequestHeaders = redactHeaders(req.Header, secretHeaderNames)
	result.RequestBody = body

	response, err := s.client.Do(req)
	result.Duration = time.Since(started)
	if err != nil {
		result.ErrorCode, result.ErrorMessage = classifyTransportError(err), truncate(err.Error(), 2000)
		return result
	}
	defer response.Body.Close()
	status := response.StatusCode
	result.HTTPStatus = &status
	result.ResponseHeaders = redactHeaders(response.Header, nil)
	reader := io.LimitReader(response.Body, maxResponsePreview+1)
	responseBody, readErr := io.ReadAll(reader)
	result.ResponseBodyTruncated = len(responseBody) > maxResponsePreview
	result.ResponseBody = truncate(string(responseBody), maxResponsePreview)
	if readErr != nil {
		result.ErrorCode, result.ErrorMessage = "response_read_failed", truncate(readErr.Error(), 2000)
		return result
	}
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		result.RetryAfter = parseRetryAfter(response.Header.Get("Retry-After"), time.Now())
	}
	if status < 200 || status >= 300 {
		result.ErrorCode = "http_" + strconv.Itoa(status)
		result.ErrorMessage = truncate(response.Status, 2000)
	}
	return result
}

func SignPayload(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(body)
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifySignature is provided for examples and tests of the receiver contract.
// Receivers must separately enforce the five-minute timestamp window.
func VerifySignature(secret, timestamp string, body []byte, signature string) bool {
	expected := SignPayload(secret, timestamp, body)
	return hmac.Equal([]byte(expected), []byte(signature))
}

func ValidateResolvedURL(ctx context.Context, resolver Resolver, target *url.URL) error {
	if err := ValidateEndpointURL(target.String()); err != nil {
		return err
	}
	return netguard.ValidateResolvedURL(ctx, resolver, target, netguard.DefaultWebhookPolicy())
}

// SetResolverForTests overrides DNS resolution used by the hardened client.
func (s *SecureSender) SetResolverForTests(resolver Resolver) {
	s.guard.SetResolver(resolver)
}

// SetDialAddressForTests overrides the low-level dialer used after DNS checks.
func (s *SecureSender) SetDialAddressForTests(dial func(context.Context, string, string) (net.Conn, error)) {
	s.guard.SetDialAddress(dial)
}

func redactHeaders(headers http.Header, secretNames map[string]bool) models.JSONMap {
	result := models.JSONMap{}
	totalBytes := 0
	const maxRetainedHeaderBytes = 64 << 10
	for name, values := range headers {
		if len(result) >= 100 || totalBytes >= maxRetainedHeaderBytes {
			result["_truncated"] = true
			break
		}
		lower := strings.ToLower(name)
		var value string
		switch lower {
		case "authorization", "cookie", "set-cookie", "proxy-authorization", "proxy-authenticate",
			"www-authenticate", "walnut-signature":
			value = "[REDACTED]"
		default:
			if secretNames[lower] {
				value = "[REDACTED]"
			} else {
				value = strings.Join(values, ", ")
			}
		}
		if len(value) > 4096 {
			value = value[:4096]
		}
		totalBytes += len(name) + len(value)
		result[name] = value
	}
	return result
}

func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 {
		duration := time.Duration(seconds) * time.Second
		if duration > 2*time.Hour {
			return 2 * time.Hour
		}
		return duration
	}
	if parsed, err := http.ParseTime(value); err == nil && parsed.After(now) {
		duration := parsed.Sub(now)
		if duration > 2*time.Hour {
			return 2 * time.Hour
		}
		return duration
	}
	return 0
}

func classifyTransportError(err error) string {
	if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		return "timeout"
	}
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "redirect") {
		return "unsafe_redirect"
	}
	if strings.Contains(message, "dns") || strings.Contains(message, "lookup") {
		return "dns_error"
	}
	return "network_error"
}

// truncate shortens value without splitting a character and makes it
// storable: a delivery whose attempt PostgreSQL refuses is sent again every
// time its claim expires.
func truncate(value string, limit int) string {
	if len(value) > limit {
		// At most three bytes: text in another encoding may have no boundary.
		for stop := max(0, limit-utf8.UTFMax+1); limit > stop && !utf8.RuneStart(value[limit]); {
			limit--
		}
		value = value[:limit]
	}
	return valueconv.StorableText(value)
}
