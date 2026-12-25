package models

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

type SiteAPIKey struct {
	ID         string     `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	SiteID     string     `json:"site_id" gorm:"not null;index:idx_site_api_keys_active,priority:1"`
	Name       string     `json:"name" gorm:"not null"`
	KeyPrefix  string     `json:"key_prefix" gorm:"not null"`
	KeyHash    string     `json:"-" gorm:"uniqueIndex:idx_site_api_keys_hash;not null"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty" gorm:"index:idx_site_api_keys_active,priority:3"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty" gorm:"index:idx_site_api_keys_active,priority:2"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedBy  *string    `json:"created_by,omitempty" gorm:"type:uuid"`
	CreatedAt  time.Time  `json:"created_at" gorm:"not null"`

	Site    Site  `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Creator *User `json:"-" gorm:"foreignKey:CreatedBy;constraint:OnDelete:SET NULL"`
}

func (SiteAPIKey) TableName() string {
	return "site_api_keys"
}

func (k *SiteAPIKey) IsExpired() bool {
	if k.ExpiresAt == nil {
		return false
	}
	return time.Now().After(*k.ExpiresAt)
}

func (k *SiteAPIKey) IsRevoked() bool {
	return k.RevokedAt != nil
}

func (k *SiteAPIKey) IsActive() bool {
	return !k.IsExpired() && !k.IsRevoked()
}

var ErrKeyGeneration = errors.New("failed to generate API key")

const KeyPrefix = "cmsk_"

func GenerateAPIKey() (fullKey, keyPrefix, keyHash string, err error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", "", "", ErrKeyGeneration
	}

	randomPart := hex.EncodeToString(bytes)
	fullKey = KeyPrefix + randomPart
	keyPrefix = fullKey[:12]

	hash := sha256.Sum256([]byte(fullKey))
	keyHash = hex.EncodeToString(hash[:])

	return fullKey, keyPrefix, keyHash, nil
}

func HashAPIKey(key string) string {
	hash := sha256.Sum256([]byte(key))
	return hex.EncodeToString(hash[:])
}
