package models

import "time"

// InstanceState contains cross-process operational state for one WalnutCMS
// database. The application always uses the singleton row named "global".
type InstanceState struct {
	ID                        string     `json:"id" gorm:"type:varchar(32);primaryKey"`
	MaintenanceMode           bool       `json:"maintenance_mode" gorm:"not null;default:false"`
	MaintenanceReason         string     `json:"maintenance_reason" gorm:"type:varchar(255);not null;default:''"`
	MaintenanceOwner          string     `json:"maintenance_owner" gorm:"type:varchar(255);not null;default:''"`
	MaintenanceLeaseExpiresAt *time.Time `json:"maintenance_lease_expires_at,omitempty"`
	// BackgroundPausedAt is set while a copy restored onto a new server waits
	// for an administrator to activate it. Until then the instance serves
	// requests but sends, publishes, deletes, and schedules nothing.
	BackgroundPausedAt *time.Time `json:"background_paused_at,omitempty"`
	UpdatedAt          time.Time  `json:"updated_at" gorm:"not null;default:now()"`
}

func (InstanceState) TableName() string {
	return "instance_states"
}

// RestoreRecoveryState is operational state that must survive replacement of
// the application tables during pg_restore. WalnutCMS excludes this table from
// its database dumps and always uses the singleton row named "global".
type RestoreRecoveryState struct {
	ID               string    `json:"id" gorm:"type:varchar(32);primaryKey"`
	RecoveryRequired bool      `json:"recovery_required" gorm:"not null;default:false"`
	Reason           string    `json:"reason" gorm:"type:varchar(255);not null;default:''"`
	Owner            string    `json:"owner" gorm:"type:varchar(255);not null;default:''"`
	UpdatedAt        time.Time `json:"updated_at" gorm:"not null;default:now()"`
}

func (RestoreRecoveryState) TableName() string {
	return "restore_recovery_states"
}
