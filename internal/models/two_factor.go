package models

import (
	"time"

	appcrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"gorm.io/gorm"
)

// UserTOTPCredential stores one active authenticator secret and, while an
// enrollment is in progress, one pending replacement. Secrets are encrypted by
// GORM hooks before they reach the database.
type UserTOTPCredential struct {
	UserID           string     `json:"-" gorm:"type:uuid;primaryKey"`
	Secret           string     `json:"-" gorm:"column:secret_ciphertext;type:text;not null;default:''"`
	EnabledAt        *time.Time `json:"enabled_at,omitempty"`
	LastUsedStep     *int64     `json:"-"`
	FailedAttempts   int        `json:"-" gorm:"not null;default:0;check:chk_user_totp_failed_attempts,failed_attempts >= 0"`
	LockedUntil      *time.Time `json:"-"`
	PendingSecret    string     `json:"-" gorm:"column:pending_secret_ciphertext;type:text;not null;default:''"`
	PendingTokenHash *string    `json:"-" gorm:"type:char(64);uniqueIndex:idx_user_totp_pending_token_hash"`
	PendingExpiresAt *time.Time `json:"-"`
	PendingAttempts  int        `json:"-" gorm:"not null;default:0;check:chk_user_totp_pending_attempts,pending_attempts >= 0"`
	CreatedAt        time.Time  `json:"created_at" gorm:"not null"`
	UpdatedAt        time.Time  `json:"updated_at" gorm:"not null"`

	User User `json:"-" gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
}

func (UserTOTPCredential) TableName() string {
	return "user_totp_credentials"
}

func (c *UserTOTPCredential) BeforeSave(*gorm.DB) error {
	var err error
	c.Secret, err = appcrypto.EncryptString(c.Secret)
	if err != nil {
		return err
	}
	c.PendingSecret, err = appcrypto.EncryptString(c.PendingSecret)
	return err
}

func (c *UserTOTPCredential) AfterFind(*gorm.DB) error {
	return c.decryptSecrets()
}

func (c *UserTOTPCredential) decryptSecrets() error {
	var err error
	c.Secret, err = appcrypto.DecryptString(c.Secret)
	if err != nil {
		return err
	}
	c.PendingSecret, err = appcrypto.DecryptString(c.PendingSecret)
	return err
}

type UserRecoveryCode struct {
	ID        string     `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	UserID    string     `json:"-" gorm:"type:uuid;not null;index:idx_user_recovery_codes_user"`
	CodeHash  string     `json:"-" gorm:"type:char(64);not null;uniqueIndex:idx_user_recovery_codes_hash"`
	UsedAt    *time.Time `json:"used_at,omitempty" gorm:"index:idx_user_recovery_codes_used"`
	CreatedAt time.Time  `json:"created_at" gorm:"not null"`

	User User `json:"-" gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
}

func (UserRecoveryCode) TableName() string {
	return "user_recovery_codes"
}

type UserLoginChallenge struct {
	ID                     string     `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	UserID                 string     `json:"-" gorm:"type:uuid;not null;index:idx_user_login_challenges_user"`
	TokenHash              string     `json:"-" gorm:"type:char(64);not null;uniqueIndex:idx_user_login_challenges_hash"`
	CredentialsFingerprint string     `json:"-" gorm:"type:char(64);not null"`
	PublicKeyJWK           string     `json:"-" gorm:"type:text;not null"`
	PublicKeyThumbprint    string     `json:"-" gorm:"type:varchar(43);not null"`
	DeviceName             string     `json:"-" gorm:"not null;default:''"`
	IPAddress              string     `json:"-" gorm:"not null;default:''"`
	ResponseMode           string     `json:"-" gorm:"type:varchar(16);not null;check:chk_user_login_challenge_response_mode,response_mode IN ('cookie','token')"`
	Attempts               int        `json:"-" gorm:"not null;default:0;check:chk_user_login_challenge_attempts,attempts >= 0"`
	ExpiresAt              time.Time  `json:"-" gorm:"not null;index:idx_user_login_challenges_expiry"`
	ConsumedAt             *time.Time `json:"-" gorm:"index:idx_user_login_challenges_consumed"`
	CreatedAt              time.Time  `json:"created_at" gorm:"not null"`

	User User `json:"-" gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
}

func (UserLoginChallenge) TableName() string {
	return "user_login_challenges"
}
