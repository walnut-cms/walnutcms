package services

import (
	"errors"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
)

// AccountAccessAdvisoryLock serializes every write that can change whether an
// account may sign in: user role and state edits, user deletion, and the
// verification and approval settings. Holders check the last usable super
// admin with AssertUsableSuperAdminRemains.
const AccountAccessAdvisoryLock int64 = 0x5553455241444d // "USERADM"

const (
	settingRequireEmailVerification = "require_email_verification"
	settingRequireAdminApproval     = "require_admin_approval"
)

// DefaultRequireEmailVerification is off because a new installation has no
// email plugin to send the verification message.
const DefaultRequireEmailVerification = false

// AccountAccessPolicy holds the instance settings that, with is_active,
// decide whether an account may sign in and use its sessions. Sign-in, the
// session middleware and the last super admin guard all apply it, so an
// account the guard counts as usable is one that can actually sign in.
type AccountAccessPolicy struct {
	RequireEmailVerification bool
	RequireAdminApproval     bool
}

// AccountAccessDenial is why an account may not sign in, or empty when it may.
type AccountAccessDenial string

const (
	AccountAccessAllowed    AccountAccessDenial = ""
	AccountDisabled         AccountAccessDenial = "account_disabled"
	AccountEmailNotVerified AccountAccessDenial = "email_not_verified"
	AccountPendingApproval  AccountAccessDenial = "account_pending"
)

// ErrLastUsableSuperAdmin means a change would leave no super admin who can
// sign in.
var ErrLastUsableSuperAdmin = errors.New("change would leave no super admin who can sign in")

// AccountAccessPolicy returns the policy from the settings cache, for request
// paths that are not inside a transaction.
func (s *SettingsService) AccountAccessPolicy() AccountAccessPolicy {
	return AccountAccessPolicy{
		RequireEmailVerification: s.RequireEmailVerification(),
		RequireAdminApproval:     s.RequireAdminApproval(),
	}
}

// ReadAccountAccessPolicy reads the policy through db instead of the settings
// cache, so checks inside a transaction see committed values and reuse its
// connection.
func ReadAccountAccessPolicy(db *gorm.DB) (AccountAccessPolicy, error) {
	verification, err := readBoolSetting(db, settingRequireEmailVerification, DefaultRequireEmailVerification)
	if err != nil {
		return AccountAccessPolicy{}, err
	}
	approval, err := readBoolSetting(db, settingRequireAdminApproval, true)
	if err != nil {
		return AccountAccessPolicy{}, err
	}
	return AccountAccessPolicy{RequireEmailVerification: verification, RequireAdminApproval: approval}, nil
}

// withSettings returns the policy after values, a settings write, is applied.
// Keys absent from values, or holding non-bool values, keep their current
// setting.
func (p AccountAccessPolicy) withSettings(values map[string]interface{}) AccountAccessPolicy {
	if value, ok := values[settingRequireEmailVerification].(bool); ok {
		p.RequireEmailVerification = value
	}
	if value, ok := values[settingRequireAdminApproval].(bool); ok {
		p.RequireAdminApproval = value
	}
	return p
}

// Check reports why user may not sign in under the policy.
func (p AccountAccessPolicy) Check(user *models.User) AccountAccessDenial {
	switch {
	case !user.IsActive:
		return AccountDisabled
	case p.RequireEmailVerification && !user.IsVerified:
		return AccountEmailNotVerified
	case p.RequireAdminApproval && !user.IsApproved:
		return AccountPendingApproval
	default:
		return AccountAccessAllowed
	}
}

// IsUsableSuperAdmin reports whether user is a super admin who can sign in
// under the policy. One who was invited but has not set a password cannot.
func (p AccountAccessPolicy) IsUsableSuperAdmin(user *models.User) bool {
	return user.Role == string(models.RoleSuperAdmin) && user.PasswordHash != nil && p.Check(user) == AccountAccessAllowed
}

// countUsableSuperAdmins counts super admins other than excludeUserID who can
// sign in under the policy. It mirrors IsUsableSuperAdmin in SQL.
func (p AccountAccessPolicy) countUsableSuperAdmins(db *gorm.DB, excludeUserID string) (int64, error) {
	query := db.Model(&models.User{}).Where("role = ? AND is_active = ? AND password_hash IS NOT NULL", models.RoleSuperAdmin, true)
	if p.RequireEmailVerification {
		query = query.Where("is_verified = ?", true)
	}
	if p.RequireAdminApproval {
		query = query.Where("is_approved = ?", true)
	}
	if excludeUserID != "" {
		query = query.Where("id <> ?", excludeUserID)
	}
	var count int64
	err := query.Count(&count).Error
	return count, err
}

// AssertUsableSuperAdminRemains returns ErrLastUsableSuperAdmin when no super
// admin other than excludeUserID can sign in under the policy. Pass the user
// a change removes or locks out as excludeUserID. The caller holds
// AccountAccessAdvisoryLock in tx.
func AssertUsableSuperAdminRemains(tx *gorm.DB, policy AccountAccessPolicy, excludeUserID string) error {
	remaining, err := policy.countUsableSuperAdmins(tx, excludeUserID)
	if err != nil {
		return err
	}
	if remaining == 0 {
		return ErrLastUsableSuperAdmin
	}
	return nil
}

// LockAccountAccess takes AccountAccessAdvisoryLock for the rest of tx.
func LockAccountAccess(tx *gorm.DB) error {
	return tx.Exec("SELECT pg_advisory_xact_lock(?)", AccountAccessAdvisoryLock).Error
}

// assertSettingsKeepUsableSuperAdmin rejects a settings write that would lock
// out every super admin who can sign in now. Installs that have none yet, such
// as before first-owner setup, are not blocked.
func assertSettingsKeepUsableSuperAdmin(tx *gorm.DB, values map[string]interface{}) error {
	_, verification := values[settingRequireEmailVerification]
	_, approval := values[settingRequireAdminApproval]
	if !verification && !approval {
		return nil
	}
	if err := LockAccountAccess(tx); err != nil {
		return err
	}
	current, err := ReadAccountAccessPolicy(tx)
	if err != nil {
		return err
	}
	next := current.withSettings(values)
	if next == current {
		return nil
	}
	usableNow, err := current.countUsableSuperAdmins(tx, "")
	if err != nil || usableNow == 0 {
		return err
	}
	return AssertUsableSuperAdminRemains(tx, next, "")
}
