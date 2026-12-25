package models

import (
	"time"

	"gorm.io/gorm"
)

const (
	BackupTriggerScheduled  = "scheduled"
	BackupTriggerManual     = "manual"
	BackupTriggerPreRestore = "pre_restore"
)

const (
	BackupStatusPending   = "pending"
	BackupStatusRunning   = "running"
	BackupStatusSucceeded = "succeeded"
	BackupStatusFailed    = "failed"
	BackupStatusDeleted   = "deleted"
)

const (
	RestoreStatusPending   = "pending"
	RestoreStatusRunning   = "running"
	RestoreStatusSucceeded = "succeeded"
	RestoreStatusFailed    = "failed"
)

// What a running backup or restore is doing.
const (
	BackupPhaseDatabase  = "database"
	BackupPhaseUpload    = "upload"
	RestorePhaseDownload = "download"
	RestorePhaseApply    = "apply"
)

// BackupRepository is one Restic repository: a folder in a bucket holding
// deduplicated snapshots. Moving backups elsewhere adds a repository, and runs
// keep pointing at the one that holds them. Rows are never deleted.
type BackupRepository struct {
	ID       string `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	Provider string `json:"provider" gorm:"type:varchar(16);not null;check:chk_backup_repositories_provider,provider IN ('r2', 's3');uniqueIndex:idx_backup_repositories_location,priority:1"`
	Bucket   string `json:"bucket" gorm:"not null;uniqueIndex:idx_backup_repositories_location,priority:3"`
	Endpoint string `json:"endpoint" gorm:"not null;uniqueIndex:idx_backup_repositories_location,priority:2"`
	Region   string `json:"region" gorm:"not null;default:''"`
	Prefix   string `json:"prefix" gorm:"not null;uniqueIndex:idx_backup_repositories_location,priority:4"`
	// Encrypted reports whether opening the repository needs a password.
	Encrypted bool `json:"encrypted" gorm:"-"`

	AccessKeyEncrypted string `json:"-" gorm:"type:text;not null"`
	SecretKeyEncrypted string `json:"-" gorm:"type:text;not null"`
	PasswordEncrypted  string `json:"-" gorm:"type:text;not null;default:''"`
	// A password change is recorded here before the repository is touched, so
	// an interrupted change never loses the password that now opens it.
	PasswordChangePending    bool   `json:"-" gorm:"not null;default:false"`
	PendingPasswordEncrypted string `json:"-" gorm:"type:text;not null;default:''"`
	// InitializedAt is set once the repository is known to exist and open.
	InitializedAt *time.Time `json:"-"`
	// LockHost is the host that started changing the repository. It is cleared
	// when the change ends, so a leftover value means it was interrupted.
	LockHost string `json:"-" gorm:"not null;default:''"`
	// PruneRequestedAt is set when snapshots were removed and the space they
	// used has not been reclaimed yet.
	PruneRequestedAt *time.Time `json:"-"`
	CreatedAt        time.Time  `json:"created_at" gorm:"not null"`
	UpdatedAt        time.Time  `json:"updated_at" gorm:"not null"`
}

func (BackupRepository) TableName() string {
	return "backup_repositories"
}

func (r *BackupRepository) AfterFind(*gorm.DB) error {
	r.Encrypted = r.PasswordEncrypted != ""
	return nil
}

type BackupRun struct {
	ID            string  `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	TriggerSource string  `json:"trigger_source" gorm:"not null;check:chk_backup_runs_trigger,trigger_source IN ('scheduled', 'manual', 'pre_restore')"`
	Status        string  `json:"status" gorm:"not null;check:chk_backup_runs_status,status IN ('pending', 'running', 'succeeded', 'failed', 'deleted');index:idx_backup_runs_claim,priority:1"`
	Protected     bool    `json:"protected" gorm:"not null;default:false"`
	PluginID      string  `json:"plugin_id" gorm:"not null"`
	CreatedBy     *string `json:"created_by,omitempty" gorm:"type:uuid"`
	RepositoryID  string  `json:"repository_id" gorm:"type:uuid;not null;index:idx_backup_runs_repository"`
	SnapshotID    string  `json:"snapshot_id" gorm:"type:varchar(64);not null;default:''"`
	// Phase and ProgressPercent describe a running backup.
	Phase           string `json:"phase" gorm:"type:varchar(16);not null;default:''"`
	ProgressPercent int    `json:"progress_percent" gorm:"not null;default:0"`
	// TotalSizeBytes is everything this backup restores. StoredSizeBytes is
	// what it added to the bucket, because unchanged data is stored once.
	TotalSizeBytes    int64 `json:"total_size_bytes" gorm:"not null;default:0"`
	StoredSizeBytes   int64 `json:"stored_size_bytes" gorm:"not null;default:0"`
	DatabaseSizeBytes int64 `json:"database_size_bytes" gorm:"not null;default:0"`
	SiteCount         int   `json:"site_count" gorm:"not null;default:0"`
	AssetCount        int   `json:"asset_count" gorm:"not null;default:0"`
	// MissingFileCount is how many locally stored assets had no file on disk.
	MissingFileCount   int        `json:"missing_file_count" gorm:"not null;default:0"`
	SchemaVersion      int64      `json:"schema_version" gorm:"not null;default:0"`
	RetentionExpiresAt *time.Time `json:"retention_expires_at,omitempty" gorm:"index:idx_backup_runs_retention"`
	ErrorMessage       *string    `json:"error_message,omitempty"`
	LockedBy           string     `json:"-" gorm:"not null;default:'';index:idx_backup_runs_claim,priority:2"`
	LockedUntil        *time.Time `json:"-" gorm:"index:idx_backup_runs_claim,priority:3"`
	StartedAt          *time.Time `json:"started_at,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at" gorm:"not null;index:idx_backup_runs_created_at,sort:desc"`
	UpdatedAt          time.Time  `json:"updated_at" gorm:"not null"`

	Repository *BackupRepository `json:"repository,omitempty" gorm:"foreignKey:RepositoryID;constraint:OnUpdate:CASCADE,OnDelete:RESTRICT"`
}

func (BackupRun) TableName() string {
	return "backup_runs"
}

type RestoreRun struct {
	ID                 string     `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	BackupRunID        string     `json:"backup_run_id" gorm:"type:uuid;not null"`
	Status             string     `json:"status" gorm:"not null;check:chk_restore_runs_status,status IN ('pending', 'running', 'succeeded', 'failed');index:idx_restore_runs_claim,priority:1"`
	TriggeredBy        *string    `json:"triggered_by,omitempty" gorm:"type:uuid"`
	PreRestoreBackupID *string    `json:"pre_restore_backup_id,omitempty" gorm:"type:uuid"`
	Phase              string     `json:"phase" gorm:"type:varchar(16);not null;default:''"`
	ProgressPercent    int        `json:"progress_percent" gorm:"not null;default:0"`
	ErrorMessage       *string    `json:"error_message,omitempty"`
	LockedBy           string     `json:"-" gorm:"not null;default:'';index:idx_restore_runs_claim,priority:2"`
	LockedUntil        *time.Time `json:"-" gorm:"index:idx_restore_runs_claim,priority:3"`
	StartedAt          *time.Time `json:"started_at,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at" gorm:"not null;index:idx_restore_runs_created_at,sort:desc"`
	UpdatedAt          time.Time  `json:"updated_at" gorm:"not null"`
}

func (RestoreRun) TableName() string {
	return "restore_runs"
}
