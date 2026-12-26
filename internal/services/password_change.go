package services

import (
	"context"
	"errors"
	"time"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const PasswordChangeLifetime = 30 * time.Minute

var (
	ErrCurrentPasswordInvalid = errors.New("current password is incorrect")
	ErrPasswordChangePending  = errors.New("verify the pending password change first")
	ErrPasswordChangeExpired  = errors.New("password change has expired or is no longer pending")
	ErrPasswordChangeStale    = errors.New("credentials changed; start a new password change")
)

type PasswordChangeStatus struct {
	Pending   bool       `json:"pending"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

func PendingPasswordChangeStatus(session *models.UserSession, now time.Time) PasswordChangeStatus {
	if session.HasPendingPasswordChange(now) {
		return PasswordChangeStatus{Pending: true, ExpiresAt: session.PendingPasswordExpiresAt}
	}
	return PasswordChangeStatus{}
}

func clearPendingPasswordUpdates() map[string]interface{} {
	return map[string]interface{}{
		"pending_password_hash": nil, "pending_password_expires_at": nil,
		"pending_password_fingerprint": nil, "pending_password_mfa_enrolled_at": nil,
	}
}

func revokedSessionUpdates(now time.Time) map[string]interface{} {
	updates := clearPendingPasswordUpdates()
	updates["revoked_at"] = now
	return updates
}

// Expiry is enforced on reads, independently of this bounded physical cleanup.
func CleanupExpiredPasswordChanges(ctx context.Context, db *gorm.DB, now time.Time) error {
	ids := db.Model(&models.UserSession{}).Select("id").
		Where("pending_password_expires_at <= ?", now).Limit(500)
	return db.WithContext(ctx).Model(&models.UserSession{}).Where("id IN (?)", ids).
		Where("pending_password_expires_at <= ?", now).Updates(clearPendingPasswordUpdates()).Error
}

// Lock MFA before user/session rows, matching enrollment and revocation paths.
func lockPasswordChangeState(tx *gorm.DB, userID, sessionID string) (*models.User, *models.UserSession, *models.UserTOTPCredential, error) {
	var credential models.UserTOTPCredential
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&credential, "user_id = ?", userID).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, nil, err
	}
	var user models.User
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, "id = ?", userID).Error; err != nil {
		return nil, nil, nil, err
	}
	var session models.UserSession
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&session, "id = ? AND user_id = ?", sessionID, userID).Error; err != nil {
		return nil, nil, nil, err
	}
	if !user.IsActive || !session.IsActive(time.Now()) {
		return nil, nil, nil, ErrInvalidDeviceSession
	}
	return &user, &session, &credential, nil
}

func StartPasswordChange(userID, sessionID, currentPassword, newPassword string) (*models.User, PasswordChangeStatus, error) {
	// Perform expensive password hashing outside row locks, then recheck the
	// credential fingerprint under lock before staging or applying the hash.
	var snapshot models.User
	if err := database.GetDB().First(&snapshot, "id = ?", userID).Error; err != nil {
		return nil, PasswordChangeStatus{}, err
	}
	if !snapshot.CheckPassword(currentPassword) {
		return nil, PasswordChangeStatus{}, ErrCurrentPasswordInvalid
	}
	fingerprint := snapshot.CredentialsFingerprint()
	if err := snapshot.SetPassword(newPassword); err != nil {
		return nil, PasswordChangeStatus{}, err
	}
	var updated *models.User
	var status PasswordChangeStatus
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		user, session, credential, err := lockPasswordChangeState(tx, userID, sessionID)
		if err != nil {
			return err
		}
		now := time.Now()
		if fingerprint != user.CredentialsFingerprint() {
			return ErrPasswordChangeStale
		}
		if session.HasPendingPasswordChange(now) {
			return ErrPasswordChangePending
		}
		if credential.EnabledAt != nil {
			expiresAt := now.Add(PasswordChangeLifetime).Truncate(time.Microsecond)
			if err := tx.Model(session).Updates(map[string]interface{}{
				"pending_password_hash": snapshot.PasswordHash, "pending_password_expires_at": expiresAt,
				"pending_password_fingerprint": fingerprint, "pending_password_mfa_enrolled_at": credential.EnabledAt,
			}).Error; err != nil {
				return err
			}
			status = PasswordChangeStatus{Pending: true, ExpiresAt: &expiresAt}
			return nil
		}
		if err := applyPasswordChangeTx(tx, user, session, *snapshot.PasswordHash, false, now); err != nil {
			return err
		}
		updated = user
		return nil
	})
	return updated, status, err
}

func ConfirmPasswordChange(userID, sessionID, code string) (*models.User, error) {
	var updated *models.User
	var authenticationErr error
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		user, session, credential, err := lockPasswordChangeState(tx, userID, sessionID)
		if err != nil {
			return err
		}
		now := time.Now()
		if !session.HasPendingPasswordChange(now) {
			authenticationErr = ErrPasswordChangeExpired
			return tx.Model(session).Updates(clearPendingPasswordUpdates()).Error
		}
		if session.PendingPasswordFingerprint == nil || *session.PendingPasswordFingerprint != user.CredentialsFingerprint() ||
			credential.EnabledAt == nil || session.PendingPasswordMFAEnrolledAt == nil || !credential.EnabledAt.Equal(*session.PendingPasswordMFAEnrolledAt) {
			authenticationErr = ErrPasswordChangeStale
			return tx.Model(session).Updates(clearPendingPasswordUpdates()).Error
		}
		if _, err := verifySecondFactorWithPolicyTx(tx, userID, code, now, false); err != nil {
			if isTwoFactorAuthenticationError(err) {
				authenticationErr = err
				return nil
			}
			return err
		}
		if err := applyPasswordChangeTx(tx, user, session, *session.PendingPasswordHash, true, now); err != nil {
			return err
		}
		updated = user
		return nil
	})
	if err == nil {
		err = authenticationErr
	}
	return updated, err
}

func applyPasswordChangeTx(tx *gorm.DB, user *models.User, session *models.UserSession, hash string, verifiedTOTP bool, now time.Time) error {
	user.PasswordHash = &hash
	user.MustChangePassword = false
	if err := tx.Model(user).Updates(map[string]interface{}{"password_hash": hash, "must_change_password": false}).Error; err != nil {
		return err
	}
	if err := consumePasswordResetTokens(tx, user.ID, now); err != nil {
		return err
	}
	if err := tx.Delete(&models.UserLoginChallenge{}, "user_id = ?", user.ID).Error; err != nil {
		return err
	}
	if err := RevokeOtherSessionsForUser(tx, user.ID, session.ID); err != nil {
		return err
	}
	updates := clearPendingPasswordUpdates()
	if verifiedTOTP {
		updates["reauthenticated_at"] = now
		updates["last_seen_at"] = now
	}
	return tx.Model(session).Updates(updates).Error
}
