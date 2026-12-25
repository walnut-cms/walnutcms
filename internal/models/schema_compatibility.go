package models

import (
	"time"

	"github.com/google/uuid"
)

// SchemaCompatibilityState describes the data contract of the installed
// database independently of the application release or migration cursor.
// The singleton row is named "global".
type SchemaCompatibilityState struct {
	ID                         string          `gorm:"type:varchar(32);primaryKey"`
	DatabaseID                 uuid.UUID       `gorm:"type:uuid;not null;default:gen_random_uuid()"`
	TimelineID                 uuid.UUID       `gorm:"type:uuid;not null;default:gen_random_uuid()"`
	SchemaContract             uint            `gorm:"not null;default:1"`
	ActiveDataCapabilities     JSONStringSlice `gorm:"type:jsonb;not null;default:'[]'"`
	RequiredReaderCapabilities JSONStringSlice `gorm:"type:jsonb;not null;default:'[]'"`
	RequiredWriterCapabilities JSONStringSlice `gorm:"type:jsonb;not null;default:'[]'"`
	ActiveFeatures             JSONStringSlice `gorm:"type:jsonb;not null;default:'[]'"`
	// RollbackFloorMigration is the newest applied migration reviewed as
	// breaking older releases. Only releases whose migration catalog reaches
	// it may run against this database.
	RollbackFloorMigration   int64     `gorm:"not null;default:0"`
	ControllerReleaseVersion string    `gorm:"type:varchar(64);not null;default:''"`
	ControllerBuildCommit    string    `gorm:"type:varchar(128);not null;default:''"`
	ControllerOperationID    string    `gorm:"type:varchar(64);not null;default:''"`
	Generation               int64     `gorm:"not null;default:1"`
	UpdatedAt                time.Time `gorm:"not null;default:now()"`
}

func (SchemaCompatibilityState) TableName() string { return "schema_compatibility_states" }

// MigrationReceipt is inserted in the same transaction as transactional
// schema changes. It remains authoritative if the golang-migrate cursor is
// still dirty after a process crash.
type MigrationReceipt struct {
	MigrationID    int64     `gorm:"primaryKey;autoIncrement:false"`
	SHA256         string    `gorm:"type:char(64);not null"`
	RunnerRelease  string    `gorm:"not null"`
	OperationID    string    `gorm:"not null;default:''"`
	SchemaContract uint      `gorm:"not null"`
	AppliedAt      time.Time `gorm:"not null;default:now()"`
}

func (MigrationReceipt) TableName() string { return "migration_receipts" }

// MigrationAttempt records each try separately from the committed receipt.
type MigrationAttempt struct {
	ID            uuid.UUID `gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	MigrationID   int64     `gorm:"not null;index:idx_migration_attempts_migration"`
	SHA256        string    `gorm:"type:char(64);not null"`
	Status        string    `gorm:"not null;check:chk_migration_attempts_status,status IN ('running', 'applied', 'failed', 'needs_repair')"`
	RunnerRelease string    `gorm:"not null"`
	OperationID   string    `gorm:"not null;default:''"`
	ErrorMessage  string    `gorm:"not null;default:''"`
	StartedAt     time.Time `gorm:"not null;default:now()"`
	CompletedAt   *time.Time
}

func (MigrationAttempt) TableName() string { return "migration_attempts" }

// DataMigrationProgress stores resumable transformation checkpoints. A batch
// must update its affected rows and this checkpoint in one transaction. The
// immutable ID identifies the transformation.
type DataMigrationProgress struct {
	ID            string    `gorm:"type:varchar(128);primaryKey"`
	Status        string    `gorm:"not null;check:chk_data_migration_progress_status,status IN ('running', 'applied', 'failed', 'needs_repair')"`
	Checkpoint    JSONMap   `gorm:"type:jsonb;not null;default:'{}'"`
	ProcessedRows int64     `gorm:"not null;default:0"`
	UpdatedAt     time.Time `gorm:"not null;default:now()"`
}

func (DataMigrationProgress) TableName() string { return "data_migration_progress" }

// TrustedReleaseManifest is the history of releases installed on this
// database. It keeps each release's signed manifest and compatibility
// metadata, which list the releases available as rollback targets.
type TrustedReleaseManifest struct {
	ReleaseVersion    string    `gorm:"type:varchar(64);primaryKey"`
	ManifestBody      string    `gorm:"type:text;not null"`
	ManifestSignature string    `gorm:"type:text;not null"`
	CompatibilityBody string    `gorm:"type:text;not null"`
	InstalledAt       time.Time `gorm:"not null;default:now()"`
}

func (TrustedReleaseManifest) TableName() string { return "trusted_release_manifests" }
