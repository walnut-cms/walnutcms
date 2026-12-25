package models

import "time"

// InstanceSetupToken is the one-time credential used to claim ownership of a
// new WalnutCMS installation. Only a SHA-256 hash is persisted; the raw token
// is returned once to the server operator that creates it.
type InstanceSetupToken struct {
	ID        string     `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	TokenHash string     `json:"-" gorm:"type:char(64);not null;uniqueIndex:idx_instance_setup_tokens_hash"`
	ExpiresAt time.Time  `json:"expires_at" gorm:"not null;index:idx_instance_setup_tokens_active"`
	UsedAt    *time.Time `json:"used_at,omitempty" gorm:"index:idx_instance_setup_tokens_active"`
	RevokedAt *time.Time `json:"revoked_at,omitempty" gorm:"index:idx_instance_setup_tokens_active"`
	CreatedAt time.Time  `json:"created_at" gorm:"not null;default:now()"`
}

func (InstanceSetupToken) TableName() string {
	return "instance_setup_tokens"
}
