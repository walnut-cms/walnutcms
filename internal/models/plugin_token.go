package models

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// PluginToken is a machine credential for one sidecar run, scoped to one
// plugin, one site, and the permissions a super admin approved. Scopes come
// from pluginmanifest.TokenScopes. Mirrors SiteAPIKey storage (hash only)
// but lives separately because it grants write access. A token stops working
// as soon as its run ends.
type PluginToken struct {
	ID         string          `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	PluginID   string          `json:"plugin_id" gorm:"not null;index:idx_plugin_tokens_plugin"`
	SiteID     string          `json:"site_id" gorm:"not null;index:idx_plugin_tokens_site"`
	Name       string          `json:"name" gorm:"not null"`
	KeyPrefix  string          `json:"key_prefix" gorm:"not null"`
	KeyHash    string          `json:"-" gorm:"uniqueIndex:idx_plugin_tokens_hash;not null"`
	RunID      *string         `json:"run_id,omitempty" gorm:"type:uuid;index:idx_plugin_tokens_run"`
	Scopes     JSONStringSlice `json:"scopes" gorm:"type:jsonb;not null;default:'[]'"`
	ExpiresAt  *time.Time      `json:"expires_at,omitempty"`
	RevokedAt  *time.Time      `json:"revoked_at,omitempty"`
	LastUsedAt *time.Time      `json:"last_used_at,omitempty"`
	CreatedBy  *string         `json:"created_by,omitempty" gorm:"type:uuid"`
	CreatedAt  time.Time       `json:"created_at" gorm:"not null;default:now()"`

	Plugin  Plugin     `json:"-" gorm:"foreignKey:PluginID;constraint:OnDelete:CASCADE"`
	Site    Site       `json:"-" gorm:"foreignKey:SiteID;constraint:OnDelete:CASCADE"`
	Run     *PluginRun `json:"-" gorm:"foreignKey:RunID;constraint:OnDelete:CASCADE"`
	Creator *User      `json:"-" gorm:"foreignKey:CreatedBy;constraint:OnDelete:SET NULL"`
}

func (PluginToken) TableName() string {
	return "plugin_tokens"
}

func (t *PluginToken) IsExpired() bool {
	if t.ExpiresAt == nil {
		return false
	}
	return time.Now().After(*t.ExpiresAt)
}

func (t *PluginToken) IsRevoked() bool {
	return t.RevokedAt != nil
}

func (t *PluginToken) IsActive() bool {
	return !t.IsExpired() && !t.IsRevoked()
}

func (t *PluginToken) HasScope(scope string) bool {
	for _, s := range t.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

const PluginTokenPrefix = "cmsp_"

func GeneratePluginToken() (fullKey, keyPrefix, keyHash string, err error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", "", "", ErrKeyGeneration
	}

	fullKey = PluginTokenPrefix + hex.EncodeToString(bytes)
	keyPrefix = fullKey[:12]

	hash := sha256.Sum256([]byte(fullKey))
	keyHash = hex.EncodeToString(hash[:])

	return fullKey, keyPrefix, keyHash, nil
}
