package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

const defaultOpenAIModel = "gpt-5.5"
const defaultOpenAIMaxOutputTokens = 1200
const maxOpenAIOutputTokens = 16000
const defaultOpenAITimeoutSeconds = 180
const maxOpenAITimeoutSeconds = 300

// OpenAIPlugin publishes its started configuration as one immutable snapshot.
// Generate reads the snapshot once, so Stop or a restart never tears down a
// request mid-flight: in-flight calls finish on the configuration they began
// with and only new calls observe the change.
type OpenAIPlugin struct {
	active atomic.Pointer[openAIRuntimeConfig]
}

type openAIRuntimeConfig struct {
	client          *http.Client
	apiKey          string
	model           string
	reasoningEffort string
	textVerbosity   string
	maxOutputTokens int
	baseURL         string
}

func NewOpenAIPlugin() *OpenAIPlugin {
	return &OpenAIPlugin{}
}

func (p *OpenAIPlugin) Descriptor() Descriptor {
	return Descriptor{
		ID:           OpenAIPluginID,
		Name:         "OpenAI",
		Description:  "AI content generation and structured metadata powered by OpenAI.",
		Kind:         "builtin",
		Source:       "core",
		Version:      "1.0.0",
		Capabilities: []string{"ai.generate", "ai.structured_metadata"},
	}
}

func (p *OpenAIPlugin) Start(_ context.Context, config GlobalConfig) error {
	apiKey := strings.TrimSpace(config.Secrets["api_key"])
	model := strings.TrimSpace(valueconv.String(config.Public["model"]))
	if model == "" {
		model = defaultOpenAIModel
	}
	reasoningEffort := normalizeOption(valueconv.String(config.Public["reasoning_effort"]), "low", map[string]struct{}{
		"none": {}, "low": {}, "medium": {}, "high": {}, "xhigh": {},
	})
	textVerbosity := normalizeOption(valueconv.String(config.Public["text_verbosity"]), "low", map[string]struct{}{
		"low": {}, "medium": {}, "high": {},
	})
	maxOutputTokens := clampInt(asInt(config.Public["max_output_tokens"], defaultOpenAIMaxOutputTokens), 1, maxOpenAIOutputTokens)
	timeoutSeconds := clampInt(asInt(config.Public["timeout_seconds"], defaultOpenAITimeoutSeconds), 1, maxOpenAITimeoutSeconds)
	baseURL := strings.TrimRight(strings.TrimSpace(valueconv.String(config.Public["base_url"])), "/")
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	if err := validateOutboundBaseURL(baseURL); err != nil {
		return err
	}

	missing := make([]string, 0, 1)
	if apiKey == "" {
		missing = append(missing, "api_key")
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: %s", ErrNotConfigured, strings.Join(missing, ", "))
	}

	p.active.Store(&openAIRuntimeConfig{
		client:          &http.Client{Timeout: time.Duration(timeoutSeconds) * time.Second},
		apiKey:          apiKey,
		model:           model,
		reasoningEffort: reasoningEffort,
		textVerbosity:   textVerbosity,
		maxOutputTokens: maxOutputTokens,
		baseURL:         baseURL,
	})
	return nil
}

func (p *OpenAIPlugin) Stop(_ context.Context) error {
	if previous := p.active.Swap(nil); previous != nil {
		// Only idle connections are closed; in-flight requests keep theirs.
		previous.client.CloseIdleConnections()
	}
	return nil
}

func (p *OpenAIPlugin) ConfigStatus(config GlobalConfig) ConfigStatus {
	missing := make([]string, 0, 1)
	if strings.TrimSpace(config.Secrets["api_key"]) == "" {
		missing = append(missing, "api_key")
	}

	return ConfigStatus{
		IsConfigured: len(missing) == 0,
		Missing:      missing,
	}
}

func (p *OpenAIPlugin) Detail(config GlobalConfig) map[string]interface{} {
	model := strings.TrimSpace(valueconv.String(config.Public["model"]))
	if model == "" {
		model = defaultOpenAIModel
	}

	return map[string]interface{}{
		"model":              model,
		"reasoning_effort":   normalizeOption(valueconv.String(config.Public["reasoning_effort"]), "low", map[string]struct{}{"none": {}, "low": {}, "medium": {}, "high": {}, "xhigh": {}}),
		"text_verbosity":     normalizeOption(valueconv.String(config.Public["text_verbosity"]), "low", map[string]struct{}{"low": {}, "medium": {}, "high": {}}),
		"max_output_tokens":  clampInt(asInt(config.Public["max_output_tokens"], defaultOpenAIMaxOutputTokens), 1, maxOpenAIOutputTokens),
		"timeout_seconds":    clampInt(asInt(config.Public["timeout_seconds"], defaultOpenAITimeoutSeconds), 1, maxOpenAITimeoutSeconds),
		"api_key_configured": strings.TrimSpace(config.Secrets["api_key"]) != "",
	}
}

func (p *OpenAIPlugin) Generate(ctx context.Context, request AIRequest) (map[string]interface{}, error) {
	config := p.active.Load()
	if config == nil {
		return nil, ErrUnavailable
	}

	inputPayload, err := json.Marshal(request.Input)
	if err != nil {
		return nil, fmt.Errorf("serialize AI input context: %w", err)
	}

	payload := map[string]interface{}{
		"model":             config.model,
		"instructions":      request.Instructions,
		"input":             string(inputPayload),
		"max_output_tokens": clampInt(request.MinOutputTokens, config.maxOutputTokens, maxOpenAIOutputTokens),
		"text": map[string]interface{}{
			"verbosity": config.textVerbosity,
			"format": map[string]interface{}{
				"type":   "json_schema",
				"name":   "cms_ai_generation",
				"schema": request.Schema,
				"strict": true,
			},
		},
	}
	if config.reasoningEffort != "none" {
		payload["reasoning"] = map[string]interface{}{
			"effort": config.reasoningEffort,
		}
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, config.baseURL+"/responses", bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+config.apiKey)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := config.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("openai returned status %d: %s", resp.StatusCode, extractOpenAIErrorMessage(body))
	}

	text, err := extractOpenAIText(body)
	if err != nil {
		return nil, err
	}

	var result map[string]interface{}
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		return nil, fmt.Errorf("openai returned invalid structured output: %w", err)
	}
	return result, nil
}

func extractOpenAIText(body []byte) (string, error) {
	var payload map[string]interface{}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", err
	}

	if payload["status"] == "incomplete" {
		details, _ := payload["incomplete_details"].(map[string]interface{})
		return "", fmt.Errorf("openai stopped before finishing the answer: %v", details["reason"])
	}

	if outputText, ok := payload["output_text"].(string); ok && strings.TrimSpace(outputText) != "" {
		return outputText, nil
	}

	output, _ := payload["output"].([]interface{})
	for _, rawItem := range output {
		item, _ := rawItem.(map[string]interface{})
		content, _ := item["content"].([]interface{})
		for _, rawContent := range content {
			contentItem, _ := rawContent.(map[string]interface{})
			if text, ok := contentItem["text"].(string); ok && strings.TrimSpace(text) != "" {
				return text, nil
			}
			if refusal, ok := contentItem["refusal"].(string); ok && strings.TrimSpace(refusal) != "" {
				return "", fmt.Errorf("openai refused the request")
			}
		}
	}

	return "", fmt.Errorf("openai response did not include output text")
}

func extractOpenAIErrorMessage(body []byte) string {
	var payload struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err == nil && strings.TrimSpace(payload.Error.Message) != "" {
		parts := []string{strings.TrimSpace(payload.Error.Message)}
		if payload.Error.Type != "" {
			parts = append(parts, "type="+payload.Error.Type)
		}
		if payload.Error.Code != "" {
			parts = append(parts, "code="+payload.Error.Code)
		}
		return strings.Join(parts, " ")
	}
	bodyText := strings.TrimSpace(string(body))
	if len(bodyText) > 500 {
		bodyText = bodyText[:500]
	}
	if bodyText == "" {
		return "empty response body"
	}
	return bodyText
}

// validateOutboundBaseURL guards against SSRF and API-key exfiltration: the
// configured base URL (to which the API key is sent as a bearer token) must be
// an absolute https URL that does not resolve to a private, loopback, or
// link-local address.
// testAllowInsecureBaseURL relaxes outbound URL validation so unit tests can
// point the plugin at a local httptest server. It must never be set outside of
// tests.
var testAllowInsecureBaseURL = false

func validateOutboundBaseURL(raw string) error {
	if testAllowInsecureBaseURL {
		return nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: invalid base_url: %v", ErrNotConfigured, err)
	}
	if parsed.Scheme != "https" {
		return fmt.Errorf("%w: base_url must use https", ErrNotConfigured)
	}
	host := parsed.Hostname()
	if host == "" {
		return fmt.Errorf("%w: base_url must include a host", ErrNotConfigured)
	}

	// Reject literal IPs in private/loopback/link-local ranges. Hostnames are
	// allowed (they typically point at a public API gateway); resolving every
	// possible DNS answer here would be brittle, so we block the obvious cases.
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			return fmt.Errorf("%w: base_url may not point at a private address", ErrNotConfigured)
		}
	} else if strings.EqualFold(host, "localhost") {
		return fmt.Errorf("%w: base_url may not point at localhost", ErrNotConfigured)
	}

	return nil
}

func normalizeOption(value string, fallback string, allowed map[string]struct{}) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if _, ok := allowed[value]; ok {
		return value
	}
	return fallback
}

func clampInt(value int, min int, max int) int {
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

func asInt(value interface{}, fallback int) int {
	switch typedValue := value.(type) {
	case int:
		if typedValue > 0 {
			return typedValue
		}
	case int64:
		if typedValue > 0 {
			return int(typedValue)
		}
	case float64:
		if typedValue > 0 {
			return int(typedValue)
		}
	case json.Number:
		if parsed, err := typedValue.Int64(); err == nil && parsed > 0 {
			return int(parsed)
		}
	}
	return fallback
}
