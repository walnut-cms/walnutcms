package models

import "time"

// UserSession is one independently revocable browser/device session. The JWT
// identifies this row while every request is signed by the device's
// non-exportable P-256 private key. Only the public key is persisted.
type UserSession struct {
	ID                           string     `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	UserID                       string     `json:"user_id" gorm:"type:uuid;not null;index:idx_user_sessions_user"`
	PublicKeyJWK                 string     `json:"-" gorm:"type:text;not null"`
	PublicKeyThumbprint          string     `json:"key_thumbprint" gorm:"type:varchar(43);not null;index:idx_user_sessions_key_thumbprint"`
	DeviceName                   string     `json:"device_name" gorm:"not null;default:''"`
	IPAddress                    string     `json:"ip_address,omitempty" gorm:"not null;default:''"`
	LastSeenAt                   time.Time  `json:"last_seen_at" gorm:"not null"`
	ReauthenticatedAt            time.Time  `json:"reauthenticated_at" gorm:"not null"`
	ExpiresAt                    time.Time  `json:"expires_at" gorm:"not null;index:idx_user_sessions_expiry"`
	RevokedAt                    *time.Time `json:"revoked_at,omitempty" gorm:"index:idx_user_sessions_revoked"`
	CreatedAt                    time.Time  `json:"created_at" gorm:"not null"`
	PendingPasswordHash          *string    `json:"-" gorm:"type:text;check:chk_session_pending_password,(pending_password_hash IS NULL AND pending_password_expires_at IS NULL AND pending_password_fingerprint IS NULL AND pending_password_mfa_enrolled_at IS NULL) OR (pending_password_hash IS NOT NULL AND pending_password_expires_at IS NOT NULL AND pending_password_fingerprint IS NOT NULL AND pending_password_mfa_enrolled_at IS NOT NULL)"`
	PendingPasswordExpiresAt     *time.Time `json:"-" gorm:"index:idx_sessions_pending_password_expiry"`
	PendingPasswordFingerprint   *string    `json:"-" gorm:"type:char(64)"`
	PendingPasswordMFAEnrolledAt *time.Time `json:"-"`

	User User `json:"-" gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
}

func (UserSession) TableName() string {
	return "user_sessions"
}

func (s *UserSession) IsActive(now time.Time) bool {
	return s.RevokedAt == nil && now.Before(s.ExpiresAt)
}

func (s *UserSession) HasPendingPasswordChange(now time.Time) bool {
	return s.PendingPasswordExpiresAt != nil && now.Before(*s.PendingPasswordExpiresAt)
}
