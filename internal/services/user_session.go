package services

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

const (
	RecentReauthenticationTTL = 30 * time.Minute
	sessionLastSeenWriteDelay = time.Hour
)

var (
	ErrInvalidDeviceSession = errors.New("invalid device session")
	ErrSessionNotFound      = errors.New("session not found")
)

// CreateUserSessionWithDB creates a session using the supplied database handle.
// Passing a transaction allows authentication state and session issuance to
// commit or roll back together.
func CreateUserSessionWithDB(db *gorm.DB, userID, publicKeyJWK, publicKeyThumbprint, deviceName, ipAddress string) (*models.UserSession, error) {
	if db == nil {
		db = database.GetDB()
	}
	now := time.Now()
	session := &models.UserSession{
		UserID:              userID,
		PublicKeyJWK:        publicKeyJWK,
		PublicKeyThumbprint: publicKeyThumbprint,
		DeviceName:          normalizedDeviceName(deviceName),
		IPAddress:           strings.TrimSpace(ipAddress),
		LastSeenAt:          now,
		ReauthenticatedAt:   now,
		ExpiresAt:           now.Add(GetSettings().GetSessionLifetime()),
	}
	if err := db.Create(session).Error; err != nil {
		return nil, err
	}
	return session, nil
}

// ValidateUserSession returns the user's active device session with its User
// loaded.
func ValidateUserSession(sessionID, userID string) (*models.UserSession, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, ErrInvalidDeviceSession
	}

	var session models.UserSession
	if err := database.GetDB().
		InnerJoins("User").
		Where("user_sessions.id = ? AND user_sessions.user_id = ?", sessionID, userID).
		Take(&session).Error; err != nil {
		return nil, ErrInvalidDeviceSession
	}

	now := time.Now()
	if !session.IsActive(now) {
		return nil, ErrInvalidDeviceSession
	}

	if now.Sub(session.LastSeenAt) >= sessionLastSeenWriteDelay {
		if err := database.GetDB().Model(&models.UserSession{}).Where("id = ?", session.ID).Update("last_seen_at", now).Error; err != nil {
			return nil, err
		}
		session.LastSeenAt = now
	}
	return &session, nil
}

func ReauthenticateUserSession(sessionID, userID string) error {
	now := time.Now()
	result := database.GetDB().Model(&models.UserSession{}).
		Where("id = ? AND user_id = ? AND revoked_at IS NULL AND expires_at > ?", sessionID, userID, now).
		Updates(map[string]interface{}{"reauthenticated_at": now, "last_seen_at": now})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrSessionNotFound
	}
	return nil
}

func RevokeUserSession(sessionID, userID string) error {
	now := time.Now()
	result := database.GetDB().Model(&models.UserSession{}).
		Where("id = ? AND user_id = ? AND revoked_at IS NULL", sessionID, userID).
		Updates(revokedSessionUpdates(now))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrSessionNotFound
	}
	return nil
}

func ListUserSessions(userID string) ([]models.UserSession, error) {
	var sessions []models.UserSession
	err := database.GetDB().
		Where("user_id = ? AND revoked_at IS NULL AND expires_at > ?", userID, time.Now()).
		Order("last_seen_at DESC").
		Find(&sessions).Error
	return sessions, err
}

func RevokeSessionsForUser(tx *gorm.DB, userID string) error {
	if tx == nil {
		tx = database.GetDB()
	}
	now := time.Now()
	return tx.Model(&models.UserSession{}).
		Where("user_id = ? AND revoked_at IS NULL", userID).
		Updates(revokedSessionUpdates(now)).Error
}

func RevokeOtherSessionsForUser(tx *gorm.DB, userID, currentSessionID string) error {
	if tx == nil {
		tx = database.GetDB()
	}
	now := time.Now()
	query := tx.Model(&models.UserSession{}).
		Where("user_id = ? AND revoked_at IS NULL", userID)
	if strings.TrimSpace(currentSessionID) != "" {
		query = query.Where("id <> ?", currentSessionID)
	}
	return query.Updates(revokedSessionUpdates(now)).Error
}

func IsRecentlyReauthenticated(session *models.UserSession, now time.Time) bool {
	if session == nil || !session.IsActive(now) {
		return false
	}
	return !session.ReauthenticatedAt.IsZero() &&
		now.Sub(session.ReauthenticatedAt) <= RecentReauthenticationTTL
}

func normalizedDeviceName(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "Unknown browser"
	}
	const maxLength = 255
	if len(value) > maxLength {
		return value[:maxLength]
	}
	return value
}
