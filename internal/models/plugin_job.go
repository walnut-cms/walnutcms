package models

import "time"

type PluginJobStatus string

const (
	PluginJobStatusPending   PluginJobStatus = "pending"
	PluginJobStatusRunning   PluginJobStatus = "running"
	PluginJobStatusCompleted PluginJobStatus = "completed"
	PluginJobStatusFailed    PluginJobStatus = "failed"
	PluginJobStatusCanceled  PluginJobStatus = "canceled"
)

var PluginJobActiveStatuses = []string{string(PluginJobStatusPending), string(PluginJobStatusRunning)}

// PluginJobMaxAttempts bounds how often a job is handed to a new run after a
// runner disappeared before the plugin claimed it.
const PluginJobMaxAttempts = 3

// PluginJob is a unit of work the admin hands to a sidecar: an uploaded
// source file plus options. Job plugins get a dedicated run per job; service
// plugins discover pending jobs in their heartbeat response. The plugin
// claims the job (pending -> running), fetches the file, and reports the
// terminal status. FilePath points inside the plugin base dir and is cleared
// once the job reaches a terminal state.
//
// RunID records the run that claimed the job. Only that run may read or
// finish it, canceling the job stops that run, and the run ending fails the
// job if it was still running, whichever lifecycle the plugin has.
type PluginJob struct {
	ID         string     `json:"id" gorm:"primaryKey;type:uuid;default:gen_random_uuid()"`
	PluginID   string     `json:"plugin_id" gorm:"not null;index:idx_plugin_jobs_plugin_status,priority:1"`
	SiteID     string     `json:"site_id" gorm:"not null;index"`
	Kind       string     `json:"kind" gorm:"not null"`
	Status     string     `json:"status" gorm:"not null;default:'pending';index:idx_plugin_jobs_plugin_status,priority:2;check:chk_plugin_jobs_status,status IN ('pending', 'running', 'completed', 'failed', 'canceled')"`
	Payload    JSONMap    `json:"payload" gorm:"type:jsonb;not null;default:'{}'"`
	FilePath   string     `json:"-" gorm:"not null;default:''"`
	FileName   string     `json:"file_name" gorm:"not null;default:''"`
	FileSize   int64      `json:"file_size" gorm:"not null;default:0"`
	Message    string     `json:"message,omitempty" gorm:"not null;default:''"`
	Attempts   int        `json:"attempts" gorm:"not null;default:0;check:chk_plugin_jobs_attempts,attempts >= 0"`
	RunID      *string    `json:"-" gorm:"type:uuid;index:idx_plugin_jobs_run;check:chk_plugin_jobs_running_run,status <> 'running' OR run_id IS NOT NULL"`
	CreatedBy  *string    `json:"created_by,omitempty" gorm:"type:uuid"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at" gorm:"not null"`
	UpdatedAt  time.Time  `json:"updated_at" gorm:"not null"`

	Plugin   Plugin     `json:"-" gorm:"foreignKey:PluginID;constraint:OnDelete:CASCADE"`
	Site     Site       `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	ClaimRun *PluginRun `json:"-" gorm:"foreignKey:RunID;constraint:OnDelete:SET NULL"`
	Creator  *User      `json:"-" gorm:"foreignKey:CreatedBy;constraint:OnDelete:SET NULL"`
}

func (PluginJob) TableName() string {
	return "plugin_jobs"
}
