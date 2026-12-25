package models

import (
	"time"

	"github.com/google/uuid"
)

type AssetFolder struct {
	ID        uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	SiteID    string     `gorm:"not null;index:idx_asset_folders_site,priority:1" json:"site_id"`
	Name      string     `gorm:"not null" json:"name"`
	ParentID  *uuid.UUID `gorm:"type:uuid;index:idx_asset_folders_site,priority:2" json:"parent_id"`
	CreatedAt time.Time  `json:"created_at" gorm:"not null"`

	Site   Site         `gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
	Parent *AssetFolder `gorm:"foreignKey:ParentID" json:"-"`
}

func (AssetFolder) TableName() string {
	return "asset_folders"
}
