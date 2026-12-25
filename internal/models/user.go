package models

import (
	"time"

	"github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/security/passwords"
)

type UserRole string

const (
	RoleSuperAdmin UserRole = "super_admin"
	RoleAdmin      UserRole = "admin"
	RoleEditor     UserRole = "editor"
	RoleAuthor     UserRole = "author"
	RoleViewer     UserRole = "viewer"
)

type User struct {
	ID    string `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	Email string `json:"email" gorm:"uniqueIndex;not null;check:chk_users_email_normalized,email = lower(btrim(email))"`
	Name  string `json:"name" gorm:"not null;default:''"`
	// PasswordHash is nil for an account that cannot sign in with a password.
	// The check fixes the algorithm but not its cost, so the cost can be raised
	// without a schema change.
	PasswordHash       *string    `json:"-" gorm:"type:text;check:chk_users_password_hash_argon2id,password_hash LIKE '$argon2id$v=19$%'"`
	AvatarURL          string     `json:"avatar_url,omitempty" gorm:"not null;default:''"`
	Bio                string     `json:"bio,omitempty" gorm:"not null;default:''"`
	Role               string     `json:"role" gorm:"not null;default:'author'"`
	IsVerified         bool       `json:"is_verified" gorm:"not null;default:false"`
	IsApproved         bool       `json:"is_approved" gorm:"not null"`
	IsActive           bool       `json:"is_active" gorm:"not null"`
	MustChangePassword bool       `json:"must_change_password" gorm:"not null;default:false"`
	LastLoginAt        *time.Time `json:"last_login_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at" gorm:"not null"`
	UpdatedAt          time.Time  `json:"updated_at" gorm:"not null"`

	// UILocale is the dashboard language and the language of email sent to
	// the user.
	UILocale string `json:"ui_locale" gorm:"column:ui_locale;not null;default:'en';check:chk_users_ui_locale,ui_locale ~ '^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?$'"`

	Sites []UserSite `json:"sites,omitempty" gorm:"foreignKey:UserID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (User) TableName() string {
	return "users"
}

func (u *User) SetPassword(password string) error {
	if err := passwords.Validate(password); err != nil {
		return err
	}
	hash, err := passwords.Hash(password)
	if err != nil {
		return err
	}
	u.PasswordHash = &hash
	return nil
}

// CheckPassword reports whether password is the account's password. An account
// without one never matches, and takes as long to say so as one that has it.
func (u *User) CheckPassword(password string) bool {
	if u.PasswordHash == nil {
		_, _ = passwords.Verify(passwords.DummyHash, password)
		return false
	}
	ok, err := passwords.Verify(*u.PasswordHash, password)
	return err == nil && ok
}

// CredentialsFingerprint identifies the account's current password without
// revealing it. Tokens and challenges record it, so changing, setting, or
// removing the password makes them invalid.
func (u *User) CredentialsFingerprint() string {
	if u.PasswordHash == nil {
		return crypto.HashSHA256Hex("")
	}
	return crypto.HashSHA256Hex(*u.PasswordHash)
}

type UserSite struct {
	ID        string    `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	UserID    string    `json:"user_id" gorm:"type:uuid;not null;uniqueIndex:idx_user_sites_user_site,priority:1"`
	SiteID    string    `json:"site_id" gorm:"not null;index:idx_user_sites_site;uniqueIndex:idx_user_sites_user_site,priority:2"`
	Role      string    `json:"role" gorm:"not null;default:'author'"`
	CreatedAt time.Time `json:"created_at" gorm:"not null"`

	User User `json:"-" gorm:"foreignKey:UserID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Site Site `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (UserSite) TableName() string {
	return "user_sites"
}

type PasswordResetToken struct {
	ID        string     `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	UserID    string     `json:"user_id" gorm:"type:uuid;not null;index:idx_password_reset_tokens_user"`
	TokenHash string     `json:"-" gorm:"uniqueIndex:idx_password_reset_tokens_hash;not null"`
	ExpiresAt time.Time  `json:"expires_at" gorm:"not null"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	CreatedAt time.Time  `json:"created_at" gorm:"not null"`

	User User `json:"-" gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
}

func (PasswordResetToken) TableName() string {
	return "password_reset_tokens"
}

type EmailVerificationToken struct {
	ID        string     `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	UserID    string     `json:"user_id" gorm:"type:uuid;not null;index:idx_email_verification_tokens_user"`
	TokenHash string     `json:"-" gorm:"uniqueIndex;not null"`
	ExpiresAt time.Time  `json:"expires_at" gorm:"not null"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	CreatedAt time.Time  `json:"created_at" gorm:"not null"`

	User User `json:"-" gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
}

func (EmailVerificationToken) TableName() string {
	return "email_verification_tokens"
}
