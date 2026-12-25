package webhooks

import (
	"encoding/json"
	"math"
	"mime"
	"regexp"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/netguard"
)

var (
	targetSegmentPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	headerNamePattern    = regexp.MustCompile(`^[!#$%&'*+\-.^_` + "`" + `|~0-9A-Za-z]+$`)
)

func ValidateEndpointInput(input *EndpointInput) error {
	if input.Payload != nil {
		input.PayloadMode = input.Payload.Mode
		input.PayloadMappings = input.Payload.Mappings
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Description = strings.TrimSpace(input.Description)
	input.URL = strings.TrimSpace(input.URL)
	if input.Name == "" || len(input.Name) > 120 {
		return apperror.Invalid("name is required and must be at most 120 characters")
	}
	if len(input.Description) > 500 {
		return apperror.Invalid("description must be at most 500 characters")
	}
	if err := ValidateEndpointURL(input.URL); err != nil {
		return err
	}
	if input.Status == "" {
		input.Status = "active"
	}
	if input.Status != "active" && input.Status != "paused" {
		return apperror.Invalid("status must be active or paused")
	}
	if len(input.EventTypes) == 0 {
		return apperror.Invalid("at least one event type is required")
	}
	input.EventTypes = uniqueSorted(input.EventTypes)
	for _, eventType := range input.EventTypes {
		if !IsKnownEventType(eventType) {
			return apperror.Invalidf("unsupported event type %q", eventType)
		}
	}
	if input.PayloadMode == "" {
		input.PayloadMode = "full"
	}
	switch input.PayloadMode {
	case "full", "minimal":
		if len(input.PayloadMappings) > 0 {
			return apperror.Invalid("payload mappings are only valid in custom mode")
		}
	case "custom":
		if err := validateMappings(input.EventTypes, input.PayloadMappings); err != nil {
			return err
		}
	default:
		return apperror.Invalid("payload_mode must be full, minimal, or custom")
	}
	if input.LogRetentionDays == 0 {
		input.LogRetentionDays = 30
	}
	if input.LogRetentionDays != 7 && input.LogRetentionDays != 30 && input.LogRetentionDays != 90 {
		return apperror.Invalid("log_retention_days must be 7, 30, or 90")
	}
	if err := normalizeFilters(&input.Filters); err != nil {
		return err
	}
	return validateHeaders(input.Headers)
}

func ValidateEndpointURL(raw string) error {
	if err := netguard.ValidateURL(raw, netguard.DefaultWebhookPolicy()); err != nil {
		return apperror.Invalid("endpoint URL must be a valid HTTPS URL without credentials or a fragment, using a public host")
	}
	return nil
}

func normalizeFilters(filters *Filters) error {
	fields := []struct {
		name   string
		values *[]string
	}{
		{"content_type_keys", &filters.ContentTypeKeys},
		{"from_stage_keys", &filters.FromStageKeys},
		{"to_stage_keys", &filters.ToStageKeys},
		{"actor_types", &filters.ActorTypes},
		{"actor_ids", &filters.ActorIDs},
		{"sources", &filters.Sources},
		{"asset_mime_types", &filters.AssetMIMETypes},
	}
	for _, field := range fields {
		normalized := make([]string, 0, len(*field.values))
		for _, value := range *field.values {
			value = strings.TrimSpace(value)
			if value != "" {
				normalized = append(normalized, value)
			}
		}
		normalized = uniqueSorted(normalized)
		if len(normalized) > 50 {
			return apperror.Invalidf("%s accepts at most 50 values", field.name)
		}
		*field.values = normalized
	}
	for _, actorType := range filters.ActorTypes {
		if actorType != "user" && actorType != "system" {
			return apperror.Invalidf("unsupported actor type %q", actorType)
		}
	}
	for _, actorID := range filters.ActorIDs {
		if _, err := uuid.Parse(actorID); err != nil {
			return apperror.Invalidf("invalid actor id %q", actorID)
		}
	}
	for _, source := range filters.Sources {
		switch source {
		case "admin_api", "mcp", "scheduler", "asset_worker", "system":
		default:
			return apperror.Invalidf("unsupported source %q", source)
		}
	}
	for _, mimeType := range filters.AssetMIMETypes {
		if parsed, _, err := mime.ParseMediaType(mimeType); err != nil || parsed != mimeType {
			return apperror.Invalidf("invalid asset MIME type %q", mimeType)
		}
	}
	return nil
}

func validateMappings(eventTypes []string, mappings []PayloadMapping) error {
	if len(mappings) > 50 {
		return apperror.Invalid("custom payloads accept at most 50 mappings")
	}
	allowedPaths := map[string]bool{}
	for _, eventType := range eventTypes {
		definition, _ := EventDefinitionFor(eventType)
		for _, path := range definition.SourcePaths {
			allowedPaths[path] = true
		}
	}
	targets := make([]string, 0, len(mappings))
	for i := range mappings {
		mapping := &mappings[i]
		mapping.TargetPath = strings.TrimSpace(mapping.TargetPath)
		segments := strings.Split(mapping.TargetPath, ".")
		if len(segments) == 0 || len(segments) > 8 {
			return apperror.Invalidf("mapping target %q must contain 1 to 8 segments", mapping.TargetPath)
		}
		for _, segment := range segments {
			if !targetSegmentPattern.MatchString(segment) {
				return apperror.Invalidf("mapping target %q contains an invalid segment", mapping.TargetPath)
			}
		}
		for _, existing := range targets {
			if existing == mapping.TargetPath || strings.HasPrefix(existing+".", mapping.TargetPath+".") ||
				strings.HasPrefix(mapping.TargetPath+".", existing+".") {
				return apperror.Invalidf("mapping target %q conflicts with %q", mapping.TargetPath, existing)
			}
		}
		targets = append(targets, mapping.TargetPath)
		switch mapping.Kind {
		case "source":
			mapping.SourcePath = strings.TrimSpace(mapping.SourcePath)
			if !isAllowedSourcePath(allowedPaths, mapping.SourcePath) {
				return apperror.Invalidf("source path %q is not available for the selected events", mapping.SourcePath)
			}
			mapping.Literal = nil
		case "literal":
			if !validLiteral(mapping.Literal) {
				return apperror.Invalidf("mapping %q contains an unsupported literal", mapping.TargetPath)
			}
			mapping.SourcePath = ""
		default:
			return apperror.Invalidf("mapping %q must use source or literal kind", mapping.TargetPath)
		}
	}
	return nil
}

func isAllowedSourcePath(allowed map[string]bool, candidate string) bool {
	if allowed[candidate] {
		return true
	}
	for base := range allowed {
		if (base == "/data/document" || base == "/data/taxonomies" || base == "/data/schema" || base == "/data/workflow") &&
			strings.HasPrefix(candidate, base+"/") {
			return true
		}
	}
	return false
}

func validLiteral(value interface{}) bool {
	switch typed := value.(type) {
	case nil, string, bool:
		return true
	case float64:
		return !math.IsNaN(typed) && !math.IsInf(typed, 0)
	case float32:
		return !math.IsNaN(float64(typed)) && !math.IsInf(float64(typed), 0)
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	case json.Number:
		_, err := typed.Float64()
		return err == nil
	default:
		return false
	}
}

func validateHeaders(headers []HeaderInput) error {
	if len(headers) > 20 {
		return apperror.Invalid("at most 20 custom headers are allowed")
	}
	seen := map[string]bool{}
	for i := range headers {
		header := &headers[i]
		name := strings.ToLower(strings.TrimSpace(header.Name))
		if name == "" || len(name) > 128 || !headerNamePattern.MatchString(name) {
			return apperror.Invalidf("invalid header name %q", header.Name)
		}
		if seen[name] {
			return apperror.Invalidf("duplicate header %q", name)
		}
		seen[name] = true
		if strings.HasPrefix(name, "walnut-") {
			return apperror.Invalidf("header %q is reserved", name)
		}
		switch name {
		case "host", "content-length", "connection", "transfer-encoding", "cookie", "set-cookie":
			return apperror.Invalidf("header %q is reserved", name)
		case "authorization":
			if !header.IsSecret {
				return apperror.Invalid("authorization headers must be marked secret")
			}
		}
		if header.Value != nil && len(*header.Value) > 4096 {
			return apperror.Invalidf("header %q value is too long", name)
		}
		header.Name = name
	}
	return nil
}

func uniqueSorted(values []string) []string {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	result := make([]string, 0, len(set))
	for value := range set {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
