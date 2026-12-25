package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

type PluginKind string

const (
	PluginKindBuiltin PluginKind = "builtin"
	PluginKindSidecar PluginKind = "sidecar"
)

// Sidecar lifecycles. Job plugins run once per job; service plugins stay
// running while enabled.
const (
	PluginLifecycleJob     = "job"
	PluginLifecycleService = "service"
)

type PluginRuntimeState string

const (
	PluginRuntimeStateDisabled PluginRuntimeState = "disabled"
	PluginRuntimeStateStarting PluginRuntimeState = "starting"
	PluginRuntimeStateRunning  PluginRuntimeState = "running"
	PluginRuntimeStateFailed   PluginRuntimeState = "failed"
	PluginRuntimeStateStopped  PluginRuntimeState = "stopped"
)

type PluginHealthStatus string

const (
	PluginHealthInactive PluginHealthStatus = "inactive"
	PluginHealthHealthy  PluginHealthStatus = "healthy"
	PluginHealthFailed   PluginHealthStatus = "failed"
)

type PluginScopeType string

const (
	PluginScopeGlobal PluginScopeType = "global"
	PluginScopeSite   PluginScopeType = "site"
)

type JSONStringSlice []string

func (j JSONStringSlice) Value() (driver.Value, error) {
	if j == nil {
		return []byte("[]"), nil
	}

	return json.Marshal(j)
}

func (j *JSONStringSlice) Scan(value interface{}) error {
	if j == nil {
		return fmt.Errorf("json string slice scan target is nil")
	}

	if value == nil {
		*j = make(JSONStringSlice, 0)
		return nil
	}

	switch typedValue := value.(type) {
	case []byte:
		if len(typedValue) == 0 {
			*j = make(JSONStringSlice, 0)
			return nil
		}
		return json.Unmarshal(typedValue, j)
	case string:
		if typedValue == "" {
			*j = make(JSONStringSlice, 0)
			return nil
		}
		return json.Unmarshal([]byte(typedValue), j)
	default:
		return fmt.Errorf("unsupported JSONStringSlice scan type %T", value)
	}
}

// Plugin approval states. Built-in plugins ship with the CMS and need no
// approval. Sidecars start in pending and only run once a super admin
// approves the permissions their manifest requests.
const (
	PluginApprovalNotRequired = "not_required"
	PluginApprovalPending     = "pending"
	PluginApprovalApproved    = "approved"
)

type Plugin struct {
	ID          string  `json:"id" gorm:"primaryKey"`
	Name        string  `json:"name" gorm:"not null"`
	Description string  `json:"description" gorm:"not null;default:''"`
	Kind        string  `json:"kind" gorm:"not null;check:chk_plugins_kind,kind IN ('builtin', 'sidecar')"`
	Source      string  `json:"source" gorm:"not null"`
	Version     string  `json:"version" gorm:"not null"`
	SiteID      *string `json:"site_id,omitempty" gorm:"index:idx_plugins_site"`
	Managed     bool    `json:"managed" gorm:"not null;default:false"`
	// Lifecycle is empty for built-ins and job or service for sidecars.
	Lifecycle string `json:"lifecycle,omitempty" gorm:"not null;default:'';check:chk_plugins_lifecycle,lifecycle IN ('', 'job', 'service')"`
	// PackagePath is the stored .cms-plugin.zip on the CMS host. The runner
	// downloads it through the runner API and verifies PackageChecksum.
	PackagePath     string  `json:"-" gorm:"not null;default:''"`
	PackageChecksum string  `json:"package_checksum,omitempty" gorm:"not null;default:''"`
	PackageSize     int64   `json:"package_size,omitempty" gorm:"not null;default:0;check:chk_plugins_package_size,package_size >= 0"`
	Manifest        JSONMap `json:"manifest,omitempty" gorm:"type:jsonb;not null;default:'{}'"`
	// RequestedPermissions mirrors the current manifest. GrantedPermissions
	// is what a super admin approved; run tokens carry exactly that set.
	RequestedPermissions JSONStringSlice `json:"requested_permissions" gorm:"type:jsonb;not null;default:'[]'"`
	GrantedPermissions   JSONStringSlice `json:"granted_permissions" gorm:"type:jsonb;not null;default:'[]'"`
	ApprovalState        string          `json:"approval_state" gorm:"not null;default:'not_required';check:chk_plugins_approval_state,approval_state IN ('not_required', 'pending', 'approved')"`
	ApprovedAt           *time.Time      `json:"approved_at,omitempty"`
	ApprovedBy           *string         `json:"approved_by,omitempty" gorm:"type:uuid"`
	Enabled              bool            `json:"enabled" gorm:"not null;default:false"`
	RuntimeState         string          `json:"runtime_state" gorm:"not null;default:'disabled';check:chk_plugins_runtime_state,runtime_state IN ('disabled', 'starting', 'running', 'failed', 'stopped')"`
	HealthStatus         string          `json:"health_status" gorm:"not null;default:'inactive';check:chk_plugins_health_status,health_status IN ('inactive', 'healthy', 'failed')"`
	LastError            *string         `json:"last_error,omitempty"`
	Capabilities         JSONStringSlice `json:"capabilities" gorm:"type:jsonb;not null;default:'[]'"`
	RestartCount         int             `json:"restart_count" gorm:"not null;default:0"`
	ConsecutiveFailures  int             `json:"consecutive_failures" gorm:"not null;default:0"`
	NextRetryAt          *time.Time      `json:"next_retry_at,omitempty"`
	RetryVersion         string          `json:"-" gorm:"not null;default:''"`
	LastStartedAt        *time.Time      `json:"last_started_at,omitempty"`
	LastHeartbeatAt      *time.Time      `json:"last_heartbeat_at,omitempty"`
	StatusPayload        JSONMap         `json:"status_payload" gorm:"type:jsonb;not null;default:'{}'"`
	EnabledAt            *time.Time      `json:"enabled_at,omitempty"`
	DisabledAt           *time.Time      `json:"disabled_at,omitempty"`
	InstalledAt          *time.Time      `json:"installed_at,omitempty"`
	CreatedAt            time.Time       `json:"created_at" gorm:"not null"`
	UpdatedAt            time.Time       `json:"updated_at" gorm:"not null"`
	Configs              []PluginConfig  `json:"configs,omitempty" gorm:"foreignKey:PluginID;references:ID;constraint:OnDelete:CASCADE"`
	Site                 *Site           `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Approver             *User           `json:"-" gorm:"foreignKey:ApprovedBy;constraint:OnDelete:SET NULL"`
}

func (Plugin) TableName() string {
	return "plugins"
}

type PluginConfig struct {
	PluginID            string    `json:"plugin_id" gorm:"primaryKey"`
	ScopeType           string    `json:"scope_type" gorm:"primaryKey;check:chk_plugin_configs_scope_type,scope_type IN ('global', 'site')"`
	ScopeID             string    `json:"scope_id" gorm:"primaryKey;default:''"`
	ConfigJSON          JSONMap   `json:"config_json" gorm:"type:jsonb;not null;default:'{}'"`
	SecretJSONEncrypted string    `json:"-" gorm:"type:text;not null;default:''"`
	CreatedAt           time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt           time.Time `json:"updated_at" gorm:"not null"`
}

func (PluginConfig) TableName() string {
	return "plugin_configs"
}
