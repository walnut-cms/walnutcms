package models

import (
	"slices"
	"time"
)

// Plugin run statuses. A run is one execution of a sidecar on a plugin
// runner: assigned by the CMS, started by the runner, and finished when the
// process exits, is stopped, or its runner stops renewing the lease.
const (
	PluginRunStatusAssigned  = "assigned"
	PluginRunStatusRunning   = "running"
	PluginRunStatusStopping  = "stopping"
	PluginRunStatusSucceeded = "succeeded"
	PluginRunStatusFailed    = "failed"
	PluginRunStatusStopped   = "stopped"
	PluginRunStatusLost      = "lost"
)

// PluginRunActiveStatuses are the statuses that hold a runner slot and a
// live token. At most one active run exists per plugin.
var PluginRunActiveStatuses = []string{PluginRunStatusAssigned, PluginRunStatusRunning, PluginRunStatusStopping}

// PluginRun records one sidecar execution. The partial indexes spell the
// active statuses as an OR chain because GORM splits index options on
// commas; Postgres still uses them for `status IN (...)` queries. The CMS assigns it to a runner
// together with a run-scoped token, the runner renews LeaseExpiresAt while
// the process lives, and a run whose lease lapses is marked lost.
type PluginRun struct {
	ID              string     `json:"id" gorm:"primaryKey;type:uuid;default:gen_random_uuid()"`
	PluginID        string     `json:"plugin_id" gorm:"not null;index:idx_plugin_runs_plugin_created,priority:1;uniqueIndex:idx_plugin_runs_active_plugin,where:(status = 'assigned' OR status = 'running' OR status = 'stopping')"`
	JobID           *string    `json:"job_id,omitempty" gorm:"type:uuid;index:idx_plugin_runs_job"`
	RunnerID        string     `json:"runner_id" gorm:"not null;index:idx_plugin_runs_runner_status,priority:1"`
	Status          string     `json:"status" gorm:"not null;index:idx_plugin_runs_runner_status,priority:2;check:chk_plugin_runs_status,status IN ('assigned', 'running', 'stopping', 'succeeded', 'failed', 'stopped', 'lost')"`
	PluginVersion   string     `json:"plugin_version" gorm:"not null"`
	PackageChecksum string     `json:"package_checksum" gorm:"not null"`
	MemoryLimitMB   int        `json:"memory_limit_mb" gorm:"not null;check:chk_plugin_runs_memory,memory_limit_mb > 0"`
	LeaseExpiresAt  time.Time  `json:"lease_expires_at" gorm:"not null;index:idx_plugin_runs_lease,where:(status = 'assigned' OR status = 'running' OR status = 'stopping')"`
	DeadlineAt      *time.Time `json:"deadline_at,omitempty"`
	StopRequestedAt *time.Time `json:"stop_requested_at,omitempty"`
	StopReason      string     `json:"stop_reason,omitempty" gorm:"not null;default:''"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
	ExitCode        *int       `json:"exit_code,omitempty"`
	Error           string     `json:"error,omitempty" gorm:"not null;default:''"`
	// LogTail keeps the last part of the plugin's output so a failed run can
	// be diagnosed from the admin UI without shell access to the runner.
	LogTail   string    `json:"log_tail,omitempty" gorm:"type:text;not null;default:''"`
	CreatedAt time.Time `json:"created_at" gorm:"not null;index:idx_plugin_runs_plugin_created,priority:2,sort:desc"`
	UpdatedAt time.Time `json:"updated_at" gorm:"not null"`

	Plugin Plugin     `json:"-" gorm:"foreignKey:PluginID;constraint:OnDelete:CASCADE"`
	Job    *PluginJob `json:"-" gorm:"foreignKey:JobID;constraint:OnDelete:SET NULL"`
}

func (PluginRun) TableName() string {
	return "plugin_runs"
}

func (r *PluginRun) IsActive() bool {
	return IsActivePluginRunStatus(r.Status)
}

// IsActivePluginRunStatus reports whether a run in status still holds a
// runner slot (and its token still works).
func IsActivePluginRunStatus(status string) bool {
	return slices.Contains(PluginRunActiveStatuses, status)
}

// Plugin runner modes. A container runner is a separate process without CMS
// secrets; an embedded runner lives inside a single-process CMS.
const (
	PluginRunnerModeContainer = "container"
	PluginRunnerModeEmbedded  = "embedded"
)

// PluginRunner is the registry row a runner refreshes on every sync. Rows
// are ephemeral: each runner process registers under a fresh ID and stale
// rows are removed by the worker.
type PluginRunner struct {
	ID        string  `json:"id" gorm:"primaryKey"`
	Name      string  `json:"name" gorm:"not null"`
	Version   string  `json:"version" gorm:"not null;default:''"`
	Platform  string  `json:"platform" gorm:"not null"`
	Mode      string  `json:"mode" gorm:"not null;check:chk_plugin_runners_mode,mode IN ('container', 'embedded')"`
	Isolation JSONMap `json:"isolation" gorm:"type:jsonb;not null;default:'{}'"`
	MemoryMB  int     `json:"memory_mb" gorm:"not null;check:chk_plugin_runners_memory,memory_mb > 0"`
	MaxRuns   int     `json:"max_runs" gorm:"not null;check:chk_plugin_runners_max_runs,max_runs > 0"`
	// Egress is true when the runner gives network:public plugins a proxy.
	Egress     bool      `json:"egress" gorm:"not null;default:false"`
	StartedAt  time.Time `json:"started_at" gorm:"not null"`
	LastSeenAt time.Time `json:"last_seen_at" gorm:"not null;index"`
	CreatedAt  time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt  time.Time `json:"updated_at" gorm:"not null"`
}

func (PluginRunner) TableName() string {
	return "plugin_runners"
}
