package webhooks

import (
	"encoding/json"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
)

type EventContext struct {
	ActorID       string
	ActorType     string
	Source        string
	CorrelationID string
	Suppress      bool
}

func SystemEventContext(source string) EventContext {
	return EventContext{ActorType: "system", Source: source}
}

type DomainEvent struct {
	Type          string
	AggregateType string
	AggregateID   string
	Data          models.JSONMap
	IsTest        bool
	OccurredAt    time.Time
}

type Filters struct {
	ContentTypeKeys []string `json:"content_type_keys"`
	FromStageKeys   []string `json:"from_stage_keys"`
	ToStageKeys     []string `json:"to_stage_keys"`
	ActorTypes      []string `json:"actor_types"`
	ActorIDs        []string `json:"actor_ids"`
	Sources         []string `json:"sources"`
	AssetMIMETypes  []string `json:"asset_mime_types"`
}

type PayloadMapping struct {
	TargetPath string      `json:"target_path"`
	Kind       string      `json:"kind"`
	SourcePath string      `json:"source_path,omitempty"`
	Literal    interface{} `json:"literal,omitempty"`
}

type HeaderInput struct {
	Name     string  `json:"name"`
	Value    *string `json:"value,omitempty"`
	IsSecret bool    `json:"is_secret"`
}

type PayloadInput struct {
	Mode     string           `json:"mode"`
	Mappings []PayloadMapping `json:"mappings"`
}

type EndpointInput struct {
	Name             string           `json:"name"`
	Description      string           `json:"description"`
	URL              string           `json:"url"`
	Status           string           `json:"status"`
	EventTypes       []string         `json:"event_types"`
	Filters          Filters          `json:"filters"`
	PayloadMode      string           `json:"payload_mode"`
	PayloadMappings  []PayloadMapping `json:"payload_mappings"`
	Payload          *PayloadInput    `json:"payload,omitempty"`
	Headers          []HeaderInput    `json:"headers"`
	LogRetentionDays int              `json:"log_retention_days"`
}

type HeaderView struct {
	Name     string  `json:"name"`
	Value    *string `json:"value,omitempty"`
	IsSecret bool    `json:"is_secret"`
}

type EndpointView struct {
	ID                      string           `json:"id"`
	SiteID                  string           `json:"site_id"`
	Name                    string           `json:"name"`
	Description             string           `json:"description"`
	URL                     string           `json:"url"`
	Status                  string           `json:"status"`
	APIVersion              string           `json:"api_version"`
	EventTypes              []string         `json:"event_types"`
	Filters                 Filters          `json:"filters"`
	PayloadMode             string           `json:"payload_mode"`
	PayloadMappings         []PayloadMapping `json:"payload_mappings"`
	Headers                 []HeaderView     `json:"headers"`
	LogRetentionDays        int              `json:"log_retention_days"`
	PreviousSecretExpiresAt *time.Time       `json:"previous_secret_expires_at,omitempty"`
	LastSuccessAt           *time.Time       `json:"last_success_at,omitempty"`
	LastFailureAt           *time.Time       `json:"last_failure_at,omitempty"`
	Health                  HealthSummary    `json:"health"`
	CreatedAt               time.Time        `json:"created_at"`
	UpdatedAt               time.Time        `json:"updated_at"`
}

type CreateResult struct {
	Endpoint      EndpointView `json:"endpoint"`
	SigningSecret string       `json:"signing_secret"`
}

type RotationResult struct {
	SigningSecret            string    `json:"signing_secret"`
	RotatedAt                time.Time `json:"rotated_at"`
	PreviousSecretValidUntil time.Time `json:"previous_secret_valid_until"`
}

type HealthSummary struct {
	Status              string     `json:"status"`
	Deliveries24H       int64      `json:"deliveries_24h"`
	SuccessRate         float64    `json:"success_rate"`
	PendingCount        int64      `json:"pending_count"`
	OldestPendingAt     *time.Time `json:"oldest_pending_at,omitempty"`
	LastSuccessAt       *time.Time `json:"last_success_at,omitempty"`
	LastFailureAt       *time.Time `json:"last_failure_at,omitempty"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
}

type SiteStats struct {
	ActiveEndpoints int64   `json:"active_endpoints"`
	Deliveries24H   int64   `json:"deliveries_24h"`
	SuccessRate     float64 `json:"success_rate"`
	PendingCount    int64   `json:"pending_count"`
}

type Metadata struct {
	APIVersion       string            `json:"api_version"`
	Events           []EventDefinition `json:"events"`
	PayloadModes     []string          `json:"payload_modes"`
	RetentionChoices []int             `json:"retention_choices"`
	Limits           map[string]int    `json:"limits"`
}

func filtersToMap(filters Filters) models.JSONMap {
	return structToMap(filters)
}

func mappingsToMap(mappings []PayloadMapping) models.JSONMap {
	return models.JSONMap{"items": mappings}
}

func structToMap(value interface{}) models.JSONMap {
	encoded, _ := json.Marshal(value)
	result := models.JSONMap{}
	_ = json.Unmarshal(encoded, &result)
	return result
}

func decodeFilters(value models.JSONMap) Filters {
	var result Filters
	encoded, _ := json.Marshal(value)
	_ = json.Unmarshal(encoded, &result)
	return result
}

func decodeMappings(value models.JSONMap) []PayloadMapping {
	raw, ok := value["items"]
	if !ok {
		return []PayloadMapping{}
	}
	encoded, _ := json.Marshal(raw)
	var result []PayloadMapping
	_ = json.Unmarshal(encoded, &result)
	if result == nil {
		return []PayloadMapping{}
	}
	return result
}
