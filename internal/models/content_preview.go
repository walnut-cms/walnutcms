package models

import (
	"time"

	"github.com/google/uuid"
)

// PreviewTokenPrefix starts every preview token so secret scanners can spot
// a leaked one, as KeyPrefix does for API keys.
const PreviewTokenPrefix = "cmsp_"

// ContentPreviewToken lets a frontend that also holds the site's API key read
// one entry's unpublished head version until ExpiresAt. Only the SHA-256 of
// the token is stored.
type ContentPreviewToken struct {
	ID             uuid.UUID  `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	SiteID         string     `json:"site_id" gorm:"not null;index"`
	ContentEntryID uuid.UUID  `json:"content_entry_id" gorm:"type:uuid;not null;index"`
	TokenHash      string     `json:"-" gorm:"not null;uniqueIndex"`
	CreatedBy      string     `json:"created_by" gorm:"type:uuid;not null;index"`
	ExpiresAt      time.Time  `json:"expires_at" gorm:"not null;index"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at" gorm:"not null"`

	Site  Site         `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Entry ContentEntry `json:"-" gorm:"foreignKey:ContentEntryID;constraint:OnDelete:CASCADE"`
	User  User         `json:"-" gorm:"foreignKey:CreatedBy;constraint:OnDelete:CASCADE"`
}

func (ContentPreviewToken) TableName() string {
	return "content_preview_tokens"
}
