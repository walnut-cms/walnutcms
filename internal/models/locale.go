package models

import (
	"regexp"
	"time"
)

// LocaleCodePattern is the BCP 47 subset site locales and user interface
// languages accept: a language, an optional script, and an optional region,
// such as "en", "zh-Hant" or "fr-CA". The CHECK constraints below repeat it.
var LocaleCodePattern = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?$`)

// DefaultLocaleCode is the locale a site starts with when none is chosen, and
// the dashboard language every user starts with.
const DefaultLocaleCode = "en"

const DefaultLocaleName = "English"

// SiteLocale is one language a site publishes in. Each site has exactly one
// default locale; the partial unique index allows at most one and the locale
// service keeps one present. FallbackCode names the locale the public API
// tries next when an entry has no published variant in this one.
type SiteLocale struct {
	SiteID       string    `json:"site_id" gorm:"primaryKey;uniqueIndex:idx_site_locales_default,where:is_default"`
	Code         string    `json:"code" gorm:"primaryKey;check:chk_site_locales_code,code ~ '^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?$'"`
	Name         string    `json:"name" gorm:"not null"`
	FallbackCode *string   `json:"fallback_code" gorm:"check:chk_site_locales_fallback_not_self,fallback_code IS NULL OR fallback_code <> code"`
	IsDefault    bool      `json:"is_default" gorm:"not null;default:false"`
	Position     int       `json:"position" gorm:"not null;default:0"`
	CreatedAt    time.Time `json:"created_at" gorm:"not null"`
	UpdatedAt    time.Time `json:"updated_at" gorm:"not null"`

	Site     Site        `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Fallback *SiteLocale `json:"-" gorm:"foreignKey:SiteID,FallbackCode;references:SiteID,Code;constraint:OnUpdate:CASCADE,OnDelete:NO ACTION"`
}

func (SiteLocale) TableName() string {
	return "site_locales"
}
