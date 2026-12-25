package webhooks

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/models"
)

func MatchesFilters(event *models.WebhookOutboxEvent, filters Filters) bool {
	if event == nil {
		return false
	}
	data := event.Data
	return matchString(filters.ContentTypeKeys, stringValue(data["content_type_key"])) &&
		matchString(filters.FromStageKeys, stringValue(data["previous_stage_key"])) &&
		matchString(filters.ToStageKeys, stringValue(data["current_stage_key"])) &&
		matchString(filters.ActorTypes, event.ActorType) &&
		matchString(filters.ActorIDs, pointerValue(event.ActorID)) &&
		matchString(filters.Sources, event.Source) &&
		matchString(filters.AssetMIMETypes, stringValue(data["mime_type"]))
}

func BuildPayload(event *models.WebhookOutboxEvent, endpoint *models.WebhookEndpoint) (models.JSONMap, error) {
	if event == nil || endpoint == nil {
		return nil, fmt.Errorf("event and endpoint are required")
	}
	data := cloneMap(event.Data)
	switch endpoint.PayloadMode {
	case models.WebhookPayloadMinimal:
		data = minimalData(event)
	case models.WebhookPayloadCustom:
		custom := models.JSONMap{}
		for _, mapping := range decodeMappings(endpoint.PayloadMappings) {
			var value interface{}
			var exists bool
			if mapping.Kind == "literal" {
				value, exists = mapping.Literal, true
			} else {
				value, exists = resolvePointer(models.JSONMap{"data": event.Data}, mapping.SourcePath)
			}
			if exists {
				setPath(custom, mapping.TargetPath, cloneValue(value))
			}
		}
		data = custom
	case models.WebhookPayloadFull:
	default:
		return nil, fmt.Errorf("unsupported payload mode %q", endpoint.PayloadMode)
	}

	actor := models.JSONMap{"type": event.ActorType}
	if event.ActorID != nil {
		actor["id"] = *event.ActorID
	} else {
		actor["id"] = nil
	}
	return models.JSONMap{
		"id":             ExternalEventID(event.ID.String()),
		"type":           event.EventType,
		"api_version":    event.APIVersion,
		"occurred_at":    event.OccurredAt,
		"site_id":        event.SiteID,
		"source":         event.Source,
		"actor":          actor,
		"correlation_id": event.CorrelationID,
		"test":           event.IsTest,
		"data":           data,
	}, nil
}

func ExternalEventID(id string) string {
	return "evt_" + strings.ReplaceAll(id, "-", "")
}

func minimalData(event *models.WebhookOutboxEvent) models.JSONMap {
	keys := []string{
		"id", "content_type_id", "content_type_key", "version", "previous_stage_key",
		"current_stage_key", "mime_type", "key", "created_at", "updated_at",
		"published_at", "last_published_at", "scheduled_at", "archived_at", "author_id",
	}
	result := models.JSONMap{}
	for _, key := range keys {
		if value, ok := event.Data[key]; ok {
			result[key] = cloneValue(value)
		}
	}
	return result
}

func resolvePointer(root interface{}, pointer string) (interface{}, bool) {
	if pointer == "" || pointer == "/" {
		return root, true
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, false
	}
	current := root
	for _, rawSegment := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		segment := strings.ReplaceAll(strings.ReplaceAll(rawSegment, "~1", "/"), "~0", "~")
		object, ok := current.(map[string]interface{})
		if !ok {
			if typed, typedOK := current.(models.JSONMap); typedOK {
				object = map[string]interface{}(typed)
			} else {
				return nil, false
			}
		}
		current, ok = object[segment]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func setPath(target models.JSONMap, path string, value interface{}) {
	segments := strings.Split(path, ".")
	current := target
	for _, segment := range segments[:len(segments)-1] {
		next, ok := current[segment].(models.JSONMap)
		if !ok {
			next = models.JSONMap{}
			current[segment] = next
		}
		current = next
	}
	current[segments[len(segments)-1]] = value
}

func cloneMap(input models.JSONMap) models.JSONMap {
	if input == nil {
		return models.JSONMap{}
	}
	encoded, _ := json.Marshal(input)
	result := models.JSONMap{}
	_ = json.Unmarshal(encoded, &result)
	return result
}

func cloneValue(input interface{}) interface{} {
	encoded, _ := json.Marshal(input)
	var result interface{}
	_ = json.Unmarshal(encoded, &result)
	return result
}

func matchString(allowed []string, actual string) bool {
	if len(allowed) == 0 {
		return true
	}
	if actual == "" {
		return false
	}
	for _, value := range allowed {
		if value == actual {
			return true
		}
	}
	return false
}

func stringValue(value interface{}) string {
	result, _ := value.(string)
	return result
}

func pointerValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
