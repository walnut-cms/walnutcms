package models

import (
	"time"

	"github.com/google/uuid"
)

// TaxonomyTermTranslation holds a term's name, slug and description in one
// site locale. The term's own columns are the base values, used when no
// translation in the requested fallback chain exists.
type TaxonomyTermTranslation struct {
	TaxonomyTermID       uuid.UUID `json:"taxonomy_term_id" gorm:"type:uuid;primaryKey"`
	LocaleCode           string    `json:"locale" gorm:"column:locale_code;primaryKey;uniqueIndex:idx_taxonomy_term_translations_slug,priority:2"`
	SiteID               string    `json:"site_id" gorm:"not null;index"`
	TaxonomyDefinitionID uuid.UUID `json:"taxonomy_definition_id" gorm:"type:uuid;not null;uniqueIndex:idx_taxonomy_term_translations_slug,priority:1"`
	Name                 string    `json:"name" gorm:"not null"`
	Slug                 string    `json:"slug" gorm:"not null;uniqueIndex:idx_taxonomy_term_translations_slug,priority:3"`
	Description          string    `json:"description" gorm:"not null;default:''"`
	CreatedAt            time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt            time.Time `json:"updated_at" gorm:"not null"`

	Term   TaxonomyTerm `json:"-" gorm:"foreignKey:TaxonomyTermID;constraint:OnDelete:CASCADE"`
	Locale SiteLocale   `json:"-" gorm:"foreignKey:SiteID,LocaleCode;references:SiteID,Code;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (TaxonomyTermTranslation) TableName() string {
	return "taxonomy_term_translations"
}

// AssetTranslation holds an asset's alt text and caption in one site locale.
// The asset's own columns are the base values.
type AssetTranslation struct {
	AssetID    uuid.UUID `json:"asset_id" gorm:"type:uuid;primaryKey"`
	LocaleCode string    `json:"locale" gorm:"column:locale_code;primaryKey"`
	SiteID     string    `json:"site_id" gorm:"not null;index"`
	AltText    string    `json:"alt_text" gorm:"not null;default:''"`
	Caption    string    `json:"caption" gorm:"not null;default:''"`
	CreatedAt  time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt  time.Time `json:"updated_at" gorm:"not null"`

	Asset  Asset      `json:"-" gorm:"foreignKey:AssetID;constraint:OnDelete:CASCADE"`
	Locale SiteLocale `json:"-" gorm:"foreignKey:SiteID,LocaleCode;references:SiteID,Code;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (AssetTranslation) TableName() string {
	return "asset_translations"
}

// FormTranslation holds a form's visitor-facing text in one site locale:
// {"fields": {"<key>": {"label", "placeholder", "options": {"<value>": "<label>"}}}}.
// The form schema itself holds the base values.
type FormTranslation struct {
	FormID     uuid.UUID `json:"form_id" gorm:"type:uuid;primaryKey"`
	LocaleCode string    `json:"locale" gorm:"column:locale_code;primaryKey"`
	SiteID     string    `json:"site_id" gorm:"not null;index"`
	Content    JSONMap   `json:"content" gorm:"type:jsonb;not null;default:'{}'"`
	CreatedAt  time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt  time.Time `json:"updated_at" gorm:"not null"`

	Form   Form       `json:"-" gorm:"foreignKey:FormID;constraint:OnDelete:CASCADE"`
	Locale SiteLocale `json:"-" gorm:"foreignKey:SiteID,LocaleCode;references:SiteID,Code;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (FormTranslation) TableName() string {
	return "form_translations"
}
