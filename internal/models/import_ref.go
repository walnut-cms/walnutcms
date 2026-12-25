package models

import "time"

const (
	ImportRefKindTerm  = "term"
	ImportRefKindEntry = "entry"
	ImportRefKindAsset = "asset"
)

// ImportRef maps an external system's identifier (e.g. WordPress post id) to
// the internal record created for it, making imports idempotent across runs.
// Refs belong to the site, not the importing plugin, so they survive plugin
// uninstall/reinstall.
type ImportRef struct {
	SiteID     string    `json:"site_id" gorm:"primaryKey;not null;index:idx_import_refs_internal,priority:1"`
	Source     string    `json:"source" gorm:"primaryKey;not null"`
	Kind       string    `json:"kind" gorm:"primaryKey;not null;check:chk_import_refs_kind,kind IN ('term', 'entry', 'asset')"`
	ExternalID string    `json:"external_id" gorm:"primaryKey;not null"`
	InternalID string    `json:"internal_id" gorm:"type:uuid;not null;index:idx_import_refs_internal,priority:2"`
	Checksum   string    `json:"checksum" gorm:"not null;default:''"`
	UpdatedAt  time.Time `json:"updated_at" gorm:"not null;default:now()"`

	Site Site `json:"-" gorm:"foreignKey:SiteID;constraint:OnDelete:CASCADE"`
}

func (ImportRef) TableName() string {
	return "import_refs"
}
