package services

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	SetupTokenPrefix     = "wlc_setup_"
	DefaultSetupTokenTTL = time.Hour
)

var (
	ErrInstanceAlreadyInitialized = errors.New("instance is already initialized")
	ErrActiveSetupTokenExists     = errors.New("an active setup token already exists")
	ErrInvalidSetupToken          = errors.New("setup token is invalid or expired")
)

type InstanceSetupState string

const (
	InstanceSetupTokenRequired InstanceSetupState = "token_required"
	InstanceSetupClaimReady    InstanceSetupState = "claim_ready"
	InstanceSetupInitialized   InstanceSetupState = "initialized"
)

type InstanceSetupStatus struct {
	State          InstanceSetupState
	TokenExpiresAt *time.Time
}

// GetInstanceSetupStatus reports only the public setup state. It intentionally
// never exposes a token prefix or hash.
func GetInstanceSetupStatus(db *gorm.DB, now time.Time) (InstanceSetupStatus, error) {
	if db == nil {
		return InstanceSetupStatus{}, fmt.Errorf("database is required")
	}

	var users int64
	if err := db.Model(&models.User{}).Count(&users).Error; err != nil {
		return InstanceSetupStatus{}, err
	}
	if users > 0 {
		return InstanceSetupStatus{State: InstanceSetupInitialized}, nil
	}

	var token models.InstanceSetupToken
	err := db.Where("expires_at > ? AND used_at IS NULL AND revoked_at IS NULL", now.UTC()).
		Order("created_at DESC").First(&token).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return InstanceSetupStatus{State: InstanceSetupTokenRequired}, nil
	}
	if err != nil {
		return InstanceSetupStatus{}, err
	}
	expiresAt := token.ExpiresAt.UTC()
	return InstanceSetupStatus{State: InstanceSetupClaimReady, TokenExpiresAt: &expiresAt}, nil
}

// CreateInstanceSetupToken creates a high-entropy, one-hour token for an empty
// installation. Rotating explicitly revokes every earlier unconsumed token.
func CreateInstanceSetupToken(db *gorm.DB, ttl time.Duration, rotate bool) (*models.InstanceSetupToken, string, error) {
	if db == nil {
		return nil, "", fmt.Errorf("database is required")
	}
	if ttl <= 0 {
		ttl = DefaultSetupTokenTTL
	}

	fullToken, tokenHash, err := generateInstanceSetupToken()
	if err != nil {
		return nil, "", err
	}

	var created models.InstanceSetupToken
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", registrationAdvisoryLock).Error; err != nil {
			return err
		}

		var users int64
		if err := tx.Model(&models.User{}).Count(&users).Error; err != nil {
			return err
		}
		if users > 0 {
			return ErrInstanceAlreadyInitialized
		}

		now := time.Now().UTC()
		var active int64
		if err := tx.Model(&models.InstanceSetupToken{}).
			Where("expires_at > ? AND used_at IS NULL AND revoked_at IS NULL", now).
			Count(&active).Error; err != nil {
			return err
		}
		if active > 0 && !rotate {
			return ErrActiveSetupTokenExists
		}
		if rotate {
			if err := tx.Model(&models.InstanceSetupToken{}).
				Where("used_at IS NULL AND revoked_at IS NULL").
				Update("revoked_at", now).Error; err != nil {
				return err
			}
		}

		created = models.InstanceSetupToken{
			TokenHash: tokenHash,
			ExpiresAt: now.Add(ttl),
			CreatedAt: now,
		}
		return tx.Create(&created).Error
	})
	if err != nil {
		return nil, "", err
	}
	return &created, fullToken, nil
}

// ClaimInstanceSetupToken consumes a token and creates the only first user.
// complete runs in the same transaction so device-session creation is atomic
// with ownership claim.
func ClaimInstanceSetupToken(
	db *gorm.DB,
	rawToken string,
	user *models.User,
	complete func(*gorm.DB, *models.User) error,
) error {
	if db == nil || user == nil {
		return fmt.Errorf("database and user are required")
	}
	hashHex, ok := setupTokenHash(rawToken)
	if !ok {
		return ErrInvalidSetupToken
	}

	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", registrationAdvisoryLock).Error; err != nil {
			return err
		}

		var users int64
		if err := tx.Model(&models.User{}).Count(&users).Error; err != nil {
			return err
		}
		if users > 0 {
			return ErrInstanceAlreadyInitialized
		}

		now := time.Now().UTC()
		var setupToken models.InstanceSetupToken
		if err := usableSetupTokens(tx.Clauses(clause.Locking{Strength: "UPDATE"}), hashHex, now).
			First(&setupToken).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrInvalidSetupToken
			}
			return err
		}

		user.Role = string(models.RoleSuperAdmin)
		user.IsVerified = true
		user.IsApproved = true
		user.IsActive = true
		if err := tx.Create(user).Error; err != nil {
			return err
		}
		if err := tx.Model(&setupToken).Update("used_at", now).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.InstanceSetupToken{}).
			Where("id <> ? AND used_at IS NULL AND revoked_at IS NULL", setupToken.ID).
			Update("revoked_at", now).Error; err != nil {
			return err
		}
		if complete != nil {
			return complete(tx, user)
		}
		return nil
	})
}

// VerifyInstanceSetupToken reports whether rawToken could claim the instance
// right now, without consuming it. Setup uses it to reject a mistyped or
// expired token before asking for account details; the claim re-checks the
// token atomically, so this answer is advisory only.
func VerifyInstanceSetupToken(db *gorm.DB, rawToken string, now time.Time) error {
	if db == nil {
		return fmt.Errorf("database is required")
	}
	var users int64
	if err := db.Model(&models.User{}).Count(&users).Error; err != nil {
		return err
	}
	if users > 0 {
		return ErrInstanceAlreadyInitialized
	}
	hashHex, ok := setupTokenHash(rawToken)
	if !ok {
		return ErrInvalidSetupToken
	}
	var matches int64
	if err := usableSetupTokens(db.Model(&models.InstanceSetupToken{}), hashHex, now.UTC()).
		Count(&matches).Error; err != nil {
		return err
	}
	if matches == 0 {
		return ErrInvalidSetupToken
	}
	return nil
}

// setupTokenHash returns the stored form of a raw setup token, or false when
// the value cannot be a setup token at all.
func setupTokenHash(rawToken string) (string, bool) {
	if !strings.HasPrefix(rawToken, SetupTokenPrefix) {
		return "", false
	}
	hash := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(hash[:]), true
}

// usableSetupTokens scopes a query to the unexpired, unused, unrevoked token
// with the given hash.
func usableSetupTokens(db *gorm.DB, hashHex string, now time.Time) *gorm.DB {
	return db.Where("token_hash = ? AND expires_at > ? AND used_at IS NULL AND revoked_at IS NULL", hashHex, now)
}

func generateInstanceSetupToken() (fullToken, tokenHash string, err error) {
	randomBytes := make([]byte, 32)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", "", fmt.Errorf("generate setup token: %w", err)
	}
	fullToken = SetupTokenPrefix + hex.EncodeToString(randomBytes)
	tokenHash, _ = setupTokenHash(fullToken)
	return fullToken, tokenHash, nil
}

func CurrentInstanceSetupStatus() (InstanceSetupStatus, error) {
	return GetInstanceSetupStatus(database.GetDB(), time.Now())
}
