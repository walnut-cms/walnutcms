package services

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strconv"
	"time"

	"github.com/google/uuid"
	slugify "github.com/gosimple/slug"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/models"
)

// contentSlugScope identifies the entry a slug is for. TranslationGroupID is
// uuid.Nil for an entry that does not exist yet and is not a translation, and
// EntryID is uuid.Nil for any new entry.
type contentSlugScope struct {
	SiteID             string
	ContentTypeID      uuid.UUID
	LocaleCode         string
	TranslationGroupID uuid.UUID
	EntryID            uuid.UUID
}

func slugScopeOf(entry models.ContentEntry) contentSlugScope {
	return contentSlugScope{
		SiteID: entry.SiteID, ContentTypeID: entry.ContentTypeID, LocaleCode: entry.LocaleCode,
		TranslationGroupID: entry.TranslationGroupID, EntryID: entry.ID,
	}
}

// generateUniqueContentEntrySlug reserves both editable and published slugs.
// A published entry may have a different editable slug while a revision is in
// progress, but its live URL must remain unavailable to every other entry
// until that published version is replaced or deleted.
func generateUniqueContentEntrySlug(db *gorm.DB, title string, scope contentSlugScope) (string, error) {
	baseSlug := SanitizeSlug(title)
	if baseSlug == "" {
		baseSlug = "untitled"
	}

	for counter := 0; counter <= 100; counter++ {
		candidate := baseSlug
		if counter > 0 {
			candidate = slugWithCounter(baseSlug, counter)
		}

		exists, err := contentEntrySlugExists(db, scope, candidate)
		if err != nil {
			return "", err
		}
		if !exists {
			return candidate, nil
		}
	}

	for attempt := 0; ; attempt++ {
		candidate := baseSlug + "-" + generateRandomSuffix()
		if attempt > 0 {
			candidate = slugWithCounter(candidate, attempt)
		}
		exists, err := contentEntrySlugExists(db, scope, candidate)
		if err != nil {
			return "", err
		}
		if !exists {
			return candidate, nil
		}
	}
}

// contentEntrySlugExists reports whether another entry of the type holds slug.
// Only translations of the same content may share one. Two unrelated entries
// never do, even in different locales: a fallback read or a type that is not
// localized looks a slug up across locales, and would find either of them.
func contentEntrySlugExists(db *gorm.DB, scope contentSlugScope, slug string) (bool, error) {
	var exists bool
	err := db.Raw(`SELECT EXISTS (
		SELECT 1 FROM content_entries
		WHERE site_id = ? AND content_type_id = ? AND (slug = ? OR published_slug = ?)
			AND (locale_code = ? OR translation_group_id <> ?) AND id <> ?
	)`, scope.SiteID, scope.ContentTypeID, slug, slug, scope.LocaleCode, scope.TranslationGroupID, scope.EntryID).
		Scan(&exists).Error
	return exists, err
}

// retirePublishedSlug keeps the slug an entry was live under when the entry
// stops using it, so links to the old address still find the entry. next is
// the slug it is live under from now on, or nil when it goes offline.
func retirePublishedSlug(tx *gorm.DB, entry models.ContentEntry, next *string, now time.Time) error {
	previous := entry.PublishedSlug
	if previous != nil && next != nil && *previous == *next {
		return nil
	}
	if next != nil {
		// The entry returned to a slug it once had, so it is not an old one.
		if err := tx.Where("content_type_id = ? AND slug = ? AND content_entry_id = ?", entry.ContentTypeID, *next, entry.ID).
			Delete(&models.ContentSlugHistory{}).Error; err != nil {
			return err
		}
	}
	if previous == nil {
		return nil
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "content_type_id"}, {Name: "slug"}, {Name: "content_entry_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"retired_at"}),
	}).Create(&models.ContentSlugHistory{
		ContentTypeID: entry.ContentTypeID, Slug: *previous, ContentEntryID: entry.ID, RetiredAt: now,
	}).Error
}

func slugWithCounter(base string, counter int) string {
	return base + "-" + strconv.Itoa(counter)
}

func generateRandomSuffix() string {
	bytes := make([]byte, 4) // 4 bytes = 8 hex characters
	if _, err := rand.Read(bytes); err != nil {
		return "fallback"
	}
	return hex.EncodeToString(bytes)
}

func SanitizeSlug(s string) string {
	slug := slugify.Make(s)
	reg := regexp.MustCompile(`[^a-z0-9-]`)
	return reg.ReplaceAllString(slug, "")
}
