package models

import (
	"time"

	"github.com/google/uuid"
)

const (
	WebhookAPIVersion = "2026-07-01"

	WebhookStatusActive = "active"
	WebhookStatusPaused = "paused"

	WebhookPayloadFull    = "full"
	WebhookPayloadMinimal = "minimal"
	WebhookPayloadCustom  = "custom"

	WebhookDeliveryPending    = "pending"
	WebhookDeliveryProcessing = "processing"
	WebhookDeliverySucceeded  = "succeeded"
	WebhookDeliveryFailed     = "failed"
	WebhookDeliveryCanceled   = "canceled"
)

type WebhookEndpoint struct {
	ID          uuid.UUID `json:"id" gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	SiteID      string    `json:"site_id" gorm:"not null;uniqueIndex:idx_webhook_endpoints_site_name,priority:1;index:idx_webhook_endpoints_site_status,priority:1"`
	Name        string    `json:"name" gorm:"type:varchar(120);not null;uniqueIndex:idx_webhook_endpoints_site_name,priority:2"`
	Description string    `json:"description" gorm:"type:varchar(500);not null;default:''"`
	URL         string    `json:"url" gorm:"type:varchar(2048);not null"`
	Status      string    `json:"status" gorm:"type:varchar(16);not null;default:'active';index:idx_webhook_endpoints_site_status,priority:2;check:chk_webhook_endpoint_status,status IN ('active','paused')"`
	APIVersion  string    `json:"api_version" gorm:"type:varchar(16);not null;default:'2026-07-01';check:chk_webhook_api_version,api_version = '2026-07-01'"`
	PayloadMode string    `json:"payload_mode" gorm:"type:varchar(16);not null;default:'full';check:chk_webhook_payload_mode,payload_mode IN ('full','minimal','custom')"`

	Filters         JSONMap `json:"filters" gorm:"type:jsonb;not null;default:'{}'"`
	PayloadMappings JSONMap `json:"payload_mappings" gorm:"type:jsonb;not null;default:'{}'"`

	SigningSecretCiphertext         string     `json:"-" gorm:"type:text;not null"`
	PreviousSigningSecretCiphertext string     `json:"-" gorm:"type:text;not null;default:''"`
	PreviousSecretExpiresAt         *time.Time `json:"previous_secret_expires_at,omitempty"`
	LogRetentionDays                int        `json:"log_retention_days" gorm:"not null;default:30;check:chk_webhook_retention,log_retention_days IN (7,30,90)"`
	CreatedBy                       *string    `json:"created_by,omitempty" gorm:"type:uuid"`
	UpdatedBy                       *string    `json:"updated_by,omitempty" gorm:"type:uuid"`
	LastSuccessAt                   *time.Time `json:"last_success_at,omitempty"`
	LastFailureAt                   *time.Time `json:"last_failure_at,omitempty"`
	CreatedAt                       time.Time  `json:"created_at" gorm:"not null"`
	UpdatedAt                       time.Time  `json:"updated_at" gorm:"not null"`

	Site          Site                       `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Creator       *User                      `json:"-" gorm:"foreignKey:CreatedBy;constraint:OnDelete:SET NULL"`
	Updater       *User                      `json:"-" gorm:"foreignKey:UpdatedBy;constraint:OnDelete:SET NULL"`
	Subscriptions []WebhookEventSubscription `json:"subscriptions,omitempty" gorm:"foreignKey:WebhookEndpointID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Headers       []WebhookHeader            `json:"headers,omitempty" gorm:"foreignKey:WebhookEndpointID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (WebhookEndpoint) TableName() string { return "webhook_endpoints" }

type WebhookEventSubscription struct {
	ID                uuid.UUID `json:"id" gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	WebhookEndpointID uuid.UUID `json:"webhook_endpoint_id" gorm:"type:uuid;not null;uniqueIndex:idx_webhook_subscription_event,priority:1"`
	EventType         string    `json:"event_type" gorm:"type:varchar(80);not null;index;uniqueIndex:idx_webhook_subscription_event,priority:2"`
	CreatedAt         time.Time `json:"created_at" gorm:"not null"`

	Endpoint WebhookEndpoint `json:"-" gorm:"foreignKey:WebhookEndpointID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (WebhookEventSubscription) TableName() string { return "webhook_event_subscriptions" }

type WebhookHeader struct {
	ID                uuid.UUID `json:"id" gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	WebhookEndpointID uuid.UUID `json:"webhook_endpoint_id" gorm:"type:uuid;not null;uniqueIndex:idx_webhook_header_name,priority:1"`
	Name              string    `json:"name" gorm:"type:varchar(128);not null;uniqueIndex:idx_webhook_header_name,priority:2"`
	ValueCiphertext   string    `json:"-" gorm:"type:text;not null"`
	IsSecret          bool      `json:"is_secret" gorm:"not null;default:false"`
	CreatedAt         time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt         time.Time `json:"updated_at" gorm:"not null"`

	Endpoint WebhookEndpoint `json:"-" gorm:"foreignKey:WebhookEndpointID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (WebhookHeader) TableName() string { return "webhook_headers" }

type WebhookOutboxEvent struct {
	ID            uuid.UUID `json:"id" gorm:"type:uuid;primaryKey"`
	SiteID        string    `json:"site_id" gorm:"not null;index"`
	EventType     string    `json:"type" gorm:"type:varchar(80);not null"`
	APIVersion    string    `json:"api_version" gorm:"type:varchar(16);not null;default:'2026-07-01';check:chk_webhook_outbox_api_version,api_version = '2026-07-01'"`
	AggregateType string    `json:"aggregate_type" gorm:"type:varchar(40);not null"`
	AggregateID   string    `json:"aggregate_id" gorm:"type:varchar(128);not null"`
	ActorType     string    `json:"actor_type" gorm:"type:varchar(16);not null;check:chk_webhook_actor_type,actor_type IN ('user','system')"`
	// ActorID has no foreign key, so an event keeps naming who caused it after
	// the account is deleted.
	ActorID       *string    `json:"actor_id,omitempty" gorm:"type:uuid"`
	Source        string     `json:"source" gorm:"type:varchar(32);not null;check:chk_webhook_source,source IN ('admin_api','mcp','scheduler','asset_worker','system')"`
	CorrelationID string     `json:"correlation_id" gorm:"type:varchar(128);not null;default:''"`
	Data          JSONMap    `json:"data" gorm:"type:jsonb;not null;default:'{}'"`
	IsTest        bool       `json:"test" gorm:"not null;default:false"`
	OccurredAt    time.Time  `json:"occurred_at" gorm:"not null;index;index:idx_webhook_outbox_dispatch,priority:3"`
	LockedBy      string     `json:"-" gorm:"type:varchar(128);not null;default:''"`
	LockedUntil   *time.Time `json:"-" gorm:"index:idx_webhook_outbox_dispatch,priority:2"`
	DispatchedAt  *time.Time `json:"dispatched_at,omitempty" gorm:"index:idx_webhook_outbox_dispatch,priority:1"`
	CreatedAt     time.Time  `json:"created_at" gorm:"not null"`

	Site Site `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (WebhookOutboxEvent) TableName() string { return "webhook_outbox_events" }

type WebhookDelivery struct {
	ID                        uuid.UUID  `json:"id" gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	WebhookOutboxEventID      uuid.UUID  `json:"event_id" gorm:"type:uuid;not null;uniqueIndex:idx_webhook_delivery_generation,priority:1"`
	WebhookEndpointID         uuid.UUID  `json:"webhook_endpoint_id" gorm:"type:uuid;not null;uniqueIndex:idx_webhook_delivery_generation,priority:2;index:idx_webhook_deliveries_endpoint,priority:1"`
	Generation                int        `json:"generation" gorm:"not null;default:0;uniqueIndex:idx_webhook_delivery_generation,priority:3;check:chk_webhook_delivery_generation,generation >= 0"`
	ReplayOfID                *uuid.UUID `json:"replay_of_id,omitempty" gorm:"type:uuid;index:idx_webhook_deliveries_replay,where:replay_of_id IS NOT NULL"`
	Status                    string     `json:"status" gorm:"type:varchar(16);not null;default:'pending';index:idx_webhook_delivery_claim,priority:1;check:chk_webhook_delivery_status,status IN ('pending','processing','succeeded','failed','canceled')"`
	AttemptCount              int        `json:"attempt_count" gorm:"not null;default:0;check:chk_webhook_delivery_attempts,attempt_count >= 0"`
	NextAttemptAt             time.Time  `json:"next_attempt_at" gorm:"not null;index:idx_webhook_delivery_claim,priority:2"`
	LockedBy                  string     `json:"-" gorm:"type:varchar(128);not null;default:''"`
	LockedUntil               *time.Time `json:"-" gorm:"index:idx_webhook_delivery_claim,priority:3"`
	LastHTTPStatus            *int       `json:"last_http_status,omitempty"`
	LastDurationMS            *int64     `json:"last_duration_ms,omitempty"`
	LastErrorCode             string     `json:"last_error_code,omitempty" gorm:"type:varchar(64);not null;default:''"`
	LastErrorMessage          string     `json:"last_error_message,omitempty" gorm:"type:varchar(2000);not null;default:''"`
	SucceededAt               *time.Time `json:"succeeded_at,omitempty"`
	FailedAt                  *time.Time `json:"failed_at,omitempty"`
	RetentionUntil            time.Time  `json:"retention_until" gorm:"not null;index"`
	PreparedPayload           JSONMap    `json:"prepared_payload,omitempty" gorm:"type:jsonb;not null;default:'{}'"`
	TargetURL                 string     `json:"target_url" gorm:"type:text;not null"`
	HeadersSnapshotCiphertext string     `json:"-" gorm:"type:text;not null"`
	SigningSecretCiphertext   string     `json:"-" gorm:"type:text;not null"`
	CreatedAt                 time.Time  `json:"created_at" gorm:"not null;index:idx_webhook_deliveries_endpoint,priority:2,sort:desc"`
	UpdatedAt                 time.Time  `json:"updated_at" gorm:"not null"`

	Event    WebhookOutboxEvent `json:"event,omitempty" gorm:"foreignKey:WebhookOutboxEventID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Endpoint WebhookEndpoint    `json:"-" gorm:"foreignKey:WebhookEndpointID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	ReplayOf *WebhookDelivery   `json:"-" gorm:"foreignKey:ReplayOfID;constraint:OnUpdate:CASCADE,OnDelete:SET NULL"`
}

func (WebhookDelivery) TableName() string { return "webhook_deliveries" }

type WebhookAttempt struct {
	ID                    uuid.UUID `json:"id" gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	WebhookDeliveryID     uuid.UUID `json:"delivery_id" gorm:"type:uuid;not null;uniqueIndex:idx_webhook_attempt_number,priority:1"`
	AttemptNumber         int       `json:"attempt_number" gorm:"not null;uniqueIndex:idx_webhook_attempt_number,priority:2;check:chk_webhook_attempt_number,attempt_number > 0"`
	TargetURL             string    `json:"target_url" gorm:"type:text;not null"`
	StartedAt             time.Time `json:"started_at" gorm:"not null"`
	FinishedAt            time.Time `json:"finished_at" gorm:"not null"`
	HTTPStatus            *int      `json:"http_status,omitempty"`
	DurationMS            int64     `json:"duration_ms" gorm:"not null;default:0"`
	ErrorCode             string    `json:"error_code,omitempty" gorm:"type:varchar(64);not null;default:''"`
	ErrorMessage          string    `json:"error_message,omitempty" gorm:"type:varchar(2000);not null;default:''"`
	RequestHeaders        JSONMap   `json:"request_headers,omitempty" gorm:"type:jsonb;not null;default:'{}'"`
	RequestBodyPreview    string    `json:"request_body_preview,omitempty" gorm:"type:text;not null;default:''"`
	RequestBodySHA256     string    `json:"request_body_sha256" gorm:"type:char(64);not null"`
	RequestBodyTruncated  bool      `json:"request_body_truncated" gorm:"not null;default:false"`
	ResponseHeaders       JSONMap   `json:"response_headers,omitempty" gorm:"type:jsonb;not null;default:'{}'"`
	ResponseBodyPreview   string    `json:"response_body_preview,omitempty" gorm:"type:text;not null;default:''"`
	ResponseBodyTruncated bool      `json:"response_body_truncated" gorm:"not null;default:false"`
	CreatedAt             time.Time `json:"created_at" gorm:"not null"`

	Delivery WebhookDelivery `json:"-" gorm:"foreignKey:WebhookDeliveryID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (WebhookAttempt) TableName() string { return "webhook_attempts" }
