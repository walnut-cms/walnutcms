package plugins

import (
	"context"
	"time"

	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

const EmailPluginID = "email.aws_ses"
const BackupPluginID = "backup.object_storage"
const OpenAIPluginID = "ai.openai"

type Descriptor struct {
	ID           string
	Name         string
	Description  string
	Kind         string
	Source       string
	Version      string
	Capabilities []string
}

type GlobalConfig struct {
	Public  map[string]interface{}
	Secrets map[string]string
}

type Runtime interface {
	Descriptor() Descriptor
	Start(context.Context, GlobalConfig) error
	Stop(context.Context) error
	ConfigStatus(GlobalConfig) ConfigStatus
	Detail(GlobalConfig) map[string]interface{}
}

// configValidator is implemented by built-ins that reject malformed settings
// before they are saved.
type configValidator interface {
	ValidateConfig(GlobalConfig) error
}

type EmailMessage struct {
	// ID identifies the message across delivery attempts, so a provider that
	// supports it can drop a repeated send.
	ID string
	// SiteID is set for a message sent on behalf of a site. It goes through
	// the site's own email setup when it has one.
	SiteID string
	// FromName replaces the system sender's name. A site's own setup keeps
	// the name configured there.
	FromName string
	// ReplyTo replaces the configured reply address when set.
	ReplyTo string
	To      []string
	Cc      []string
	Bcc     []string
	Subject string
	HTML    string
}

type EmailRuntime interface {
	Runtime
	Send(context.Context, EmailMessage) error
}

type AIRequest struct {
	Instructions string
	Input        map[string]interface{}
	Schema       map[string]interface{}
	// MinOutputTokens is how much room the answer needs when the size of the
	// input decides it, as for a translation. It raises a lower configured
	// output limit for this request. Zero keeps the configured limit.
	MinOutputTokens int
}

type AIRuntime interface {
	Runtime
	Generate(context.Context, AIRequest) (map[string]interface{}, error)
}

type ConfigStatus struct {
	IsConfigured bool     `json:"is_configured"`
	Missing      []string `json:"missing"`
}

type Snapshot struct {
	ID                  string       `json:"id"`
	Name                string       `json:"name"`
	Description         string       `json:"description"`
	Kind                string       `json:"kind"`
	Source              string       `json:"source"`
	Version             string       `json:"version"`
	Managed             bool         `json:"managed"`
	Enabled             bool         `json:"enabled"`
	RuntimeState        string       `json:"runtime_state"`
	HealthStatus        string       `json:"health_status"`
	LastError           string       `json:"last_error,omitempty"`
	RestartCount        int          `json:"restart_count"`
	ConsecutiveFailures int          `json:"consecutive_failures"`
	NextRetryAt         *time.Time   `json:"next_retry_at,omitempty"`
	LastStartedAt       *time.Time   `json:"last_started_at,omitempty"`
	Capabilities        []string     `json:"capabilities"`
	ConfigStatus        ConfigStatus `json:"config_status"`

	// Sidecar-only fields.
	SiteID               string                        `json:"site_id,omitempty"`
	Publisher            string                        `json:"publisher,omitempty"`
	Lifecycle            string                        `json:"lifecycle,omitempty"`
	ApprovalState        string                        `json:"approval_state"`
	RequestedPermissions []pluginmanifest.Permission   `json:"requested_permissions,omitempty"`
	GrantedPermissions   []string                      `json:"granted_permissions,omitempty"`
	ApprovedAt           *time.Time                    `json:"approved_at,omitempty"`
	Resources            *pluginmanifest.Resources     `json:"resources,omitempty"`
	Platforms            []string                      `json:"platforms,omitempty"`
	PackageChecksum      string                        `json:"package_checksum,omitempty"`
	PackageSize          int64                         `json:"package_size,omitempty"`
	InstalledAt          *time.Time                    `json:"installed_at,omitempty"`
	LastHeartbeatAt      *time.Time                    `json:"last_heartbeat_at,omitempty"`
	StatusPayload        map[string]interface{}        `json:"status_payload,omitempty"`
	ImportJob            *pluginmanifest.ImportJobSpec `json:"import_job,omitempty"`
	ActiveRun            *RunSummary                   `json:"active_run,omitempty"`
	// HasActiveJob is true while an import job is pending or running, also
	// before a runner has started a run for it.
	HasActiveJob bool        `json:"has_active_job,omitempty"`
	LastRun      *RunSummary `json:"last_run,omitempty"`
}

type Detail struct {
	Snapshot
	GlobalConfig map[string]interface{} `json:"global_config,omitempty"`
	// OwnEmailSites are the sites that send through their own email setup.
	// Only the email plugin has them.
	OwnEmailSites []SiteRef `json:"own_email_sites,omitempty"`
}

type SiteRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type RunSummary struct {
	ID         string     `json:"id"`
	Status     string     `json:"status"`
	JobID      string     `json:"job_id,omitempty"`
	RunnerID   string     `json:"runner_id"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	ExitCode   *int       `json:"exit_code,omitempty"`
	Error      string     `json:"error,omitempty"`
	LogTail    string     `json:"log_tail,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// RunnerStatus tells the admin whether sidecars can run and how well they
// are isolated.
type RunnerStatus struct {
	// Mode is embedded, external, or disabled (see config.PluginRunnerMode).
	Mode string `json:"mode"`
	// Configured is false when external runners cannot authenticate because
	// PLUGIN_RUNNER_SECRET is missing.
	Configured bool `json:"configured"`
	// Online is true when at least one runner synced recently.
	Online   bool              `json:"online"`
	Runners  []RunnerSummary   `json:"runners"`
	Warnings []IsolationNotice `json:"warnings"`
	// Services is set where an administrator can turn the plugin services on
	// and off: installations made with the installer.
	Services *RunnerServices `json:"services,omitempty"`
}

type RunnerServices struct {
	Enabled bool `json:"enabled"`
	// Command changes the setting on the server. It is empty when the
	// dashboard can do it.
	Command string `json:"command,omitempty"`
}

type RunnerSummary struct {
	ID         string                `json:"id"`
	Name       string                `json:"name"`
	Version    string                `json:"version"`
	Platform   string                `json:"platform"`
	Mode       string                `json:"mode"`
	Isolation  runnerproto.Isolation `json:"isolation"`
	MemoryMB   int                   `json:"memory_mb"`
	MaxRuns    int                   `json:"max_runs"`
	Egress     bool                  `json:"egress"`
	ActiveRuns int                   `json:"active_runs"`
	StartedAt  time.Time             `json:"started_at"`
	LastSeenAt time.Time             `json:"last_seen_at"`
}

// NoticeRunnerOffline means no runner is connected.
const NoticeRunnerOffline = "runner_offline"

type IsolationNotice struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
