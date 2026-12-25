package services

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
)

const (
	ErrCodeTranslationExists    = "translation_exists"
	ErrCodeLocalizationInUse    = "localization_in_use"
	ErrCodeSingleEntryExists    = "single_entry_exists"
	ErrCodeTooManyForSingle     = "too_many_entries_for_single"
	ErrCodeTypeNotLocalized     = "type_not_localized"
	ErrCodeInvalidPreviewPath   = "invalid_preview_path"
	ErrCodeTranslationNotFound  = "translation_source_not_found"
	transitionKindSharedSync    = "shared_sync"
	maxPreviewPathLength        = 512
	previewPathPlaceholderRegex = `\{[^}]*\}`
)

var previewPathPlaceholder = regexp.MustCompile(previewPathPlaceholderRegex)

// previewPathPlaceholders are the values a preview path template may use.
var previewPathPlaceholders = map[string]struct{}{"{slug}": {}, "{id}": {}, "{locale}": {}, "{type}": {}}

// normalizePreviewPath validates a content type's preview path template. It
// is a path on the frontend, never a URL, so it cannot send a browser to
// another host.
func normalizePreviewPath(raw string) (string, error) {
	path := strings.TrimSpace(raw)
	if path == "" {
		return "", nil
	}
	invalid := func(message string) error {
		return apperror.WithCode(apperror.KindInvalid, ErrCodeInvalidPreviewPath, message)
	}
	if len(path) > maxPreviewPathLength {
		return "", invalid("preview path is too long")
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return "", invalid("preview path must start with a single / and be a path on the site, such as /articles/{slug}")
	}
	if strings.ContainsAny(path, " \\\t\r\n") || strings.Contains(path, "://") {
		return "", invalid("preview path must be a plain path without spaces or a scheme")
	}
	for _, token := range previewPathPlaceholder.FindAllString(path, -1) {
		if _, ok := previewPathPlaceholders[token]; !ok {
			return "", invalid("preview path may only use {slug}, {id}, {locale} and {type}")
		}
	}
	stripped := previewPathPlaceholder.ReplaceAllString(path, "")
	if strings.ContainsAny(stripped, "{}") {
		return "", invalid("preview path has an unclosed placeholder")
	}
	return path, nil
}

// validateSharedFields enforces where the shared flag may appear: only on a
// localized type, only on top-level fields, and never on the title or slug
// field, which differ per locale.
func validateSharedFields(schema models.ContentSchema, localized bool, titleField string, slugField string) error {
	for _, field := range schema.Fields {
		for _, block := range field.Blocks {
			for _, nested := range block.Fields {
				if nested.Shared {
					return apperror.Invalidf("field %s.%s cannot be shared: only top-level fields can be the same in every language", field.Key, nested.Key)
				}
			}
		}
		if !field.Shared {
			continue
		}
		if !localized {
			return apperror.WithCode(apperror.KindInvalid, ErrCodeTypeNotLocalized, "shared fields need a translatable content type")
		}
		if field.Key == titleField || field.Key == slugField {
			return apperror.Invalidf("field %s cannot be shared: the title and slug fields differ per language", field.Key)
		}
	}
	return nil
}

// assertLocalizationCanBeDisabled blocks turning translation off while any
// piece of content has more than one locale.
func assertLocalizationCanBeDisabled(tx *gorm.DB, contentTypeID uuid.UUID) error {
	var translated bool
	if err := tx.Raw(`SELECT EXISTS (
		SELECT 1 FROM content_entries WHERE content_type_id = ?
		GROUP BY translation_group_id HAVING COUNT(*) > 1
	)`, contentTypeID).Scan(&translated).Error; err != nil {
		return err
	}
	if translated {
		return apperror.WithCode(apperror.KindConflict, ErrCodeLocalizationInUse, "entries of this content type have translations; delete them before turning translation off")
	}
	return nil
}

// singleGroupIndex allows a single type one translation group.
const singleGroupIndex = "idx_content_translation_groups_single"

var errSingleEntryExists = apperror.WithCode(apperror.KindConflict, ErrCodeSingleEntryExists,
	"this content type holds a single entry, and it already exists; if it is archived, restore it")

// assertFitsSingle blocks making a type single while it holds more than one
// piece of content. Translations count as one.
func assertFitsSingle(tx *gorm.DB, contentTypeID uuid.UUID) error {
	var groups int64
	if err := tx.Model(&models.ContentTranslationGroup{}).Where("content_type_id = ?", contentTypeID).Count(&groups).Error; err != nil {
		return err
	}
	if groups > 1 {
		return apperror.WithCode(apperror.KindConflict, ErrCodeTooManyForSingle,
			"this content type has more than one entry, archived entries included; delete the others before making it single")
	}
	return nil
}

// ContentTypeSettingsInput changes the site-level settings of a content type,
// including system types whose schema is locked.
type ContentTypeSettingsInput struct {
	IsLocalized *bool   `json:"is_localized"`
	PreviewPath *string `json:"preview_path"`
	// BylinesEnabled lets the public API name an entry's author.
	BylinesEnabled *bool `json:"bylines_enabled"`
}

func (s *ContentService) UpdateContentTypeSettings(siteID string, typeKey string, input ContentTypeSettingsInput) (*models.ContentType, error) {
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var contentType models.ContentType
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("site_id = ? AND key = ?", siteID, typeKey).First(&contentType).Error; err != nil {
			return err
		}
		updates := map[string]any{}
		if input.IsLocalized != nil && *input.IsLocalized != contentType.IsLocalized {
			if !*input.IsLocalized {
				if err := assertLocalizationCanBeDisabled(tx, contentType.ID); err != nil {
					return err
				}
				schema, err := contentType.DecodeSchema()
				if err != nil {
					return err
				}
				if err := validateSharedFields(schema, false, contentType.TitleField, contentType.SlugField); err != nil {
					return err
				}
			}
			updates["is_localized"] = *input.IsLocalized
			contentType.IsLocalized = *input.IsLocalized
		}
		if input.PreviewPath != nil {
			path, err := normalizePreviewPath(*input.PreviewPath)
			if err != nil {
				return err
			}
			updates["preview_path"] = path
			contentType.PreviewPath = path
		}
		if input.BylinesEnabled != nil {
			updates["bylines_enabled"] = *input.BylinesEnabled
			contentType.BylinesEnabled = *input.BylinesEnabled
		}
		if len(updates) == 0 {
			return nil
		}
		contentType.UpdatedAt = time.Now()
		updates["updated_at"] = contentType.UpdatedAt
		if err := tx.Model(&models.ContentType{}).Where("id = ?", contentType.ID).Updates(updates).Error; err != nil {
			return err
		}
		return s.recordWebhookEvent(tx, webhooksvc.EventContentTypeUpdated, siteID, "content_type", contentType.ID.String(), func() models.JSONMap {
			return models.JSONMap{
				"id": contentType.ID.String(), "key": contentType.Key, "name": contentType.Name,
				"is_localized": contentType.IsLocalized, "preview_path": contentType.PreviewPath,
				"bylines_enabled": contentType.BylinesEnabled,
				"created":         false, "updated_at": contentType.UpdatedAt,
			}
		})
	})
	if err != nil {
		return nil, err
	}
	invalidatePublicResponseCaches(siteID)
	return s.GetContentType(siteID, typeKey)
}

func sharedFieldKeys(contentType models.ContentType, schema models.ContentSchema) []string {
	if !contentType.IsLocalized {
		return nil
	}
	keys := []string{}
	for _, field := range schema.Fields {
		if field.Shared {
			keys = append(keys, field.Key)
		}
	}
	return keys
}

// dropStaleSharedValues removes the stored shared values a schema save makes
// obsolete: those of fields that stop being shared, are removed, or change
// type. Sharing such a field again later then starts from the entries' own
// values instead of bringing back the old one.
func dropStaleSharedValues(tx *gorm.DB, previous models.ContentType, next models.ContentSchema) error {
	schema, err := previous.DecodeSchema()
	if err != nil {
		return err
	}
	stillShared := map[string]string{}
	for _, field := range next.Fields {
		if field.Shared {
			stillShared[field.Key] = field.Type
		}
	}
	for _, field := range schema.Fields {
		if !field.Shared || stillShared[field.Key] == field.Type {
			continue
		}
		if err := tx.Exec(`UPDATE content_translation_groups SET shared_document = shared_document - ?::text
			WHERE content_type_id = ? AND jsonb_exists(shared_document, ?::text)`, field.Key, previous.ID, field.Key).Error; err != nil {
			return err
		}
	}
	return nil
}

// extractSharedValues copies the shared fields out of a document. A shared
// field missing from the document is recorded as absent (nil value removed)
// so every locale ends up without it.
func extractSharedValues(document models.JSONMap, keys []string) models.JSONMap {
	shared := models.JSONMap{}
	for _, key := range keys {
		if value, ok := document[key]; ok {
			shared[key] = value
		} else {
			shared[key] = nil
		}
	}
	return shared
}

// applySharedValues returns a copy of document with the group's shared values
// in place. Keys the group has no canonical value for are left alone.
func applySharedValues(document models.JSONMap, shared models.JSONMap, keys []string) models.JSONMap {
	result := cloneJSONMap(document)
	if result == nil {
		result = models.JSONMap{}
	}
	for _, key := range keys {
		value, ok := shared[key]
		if !ok {
			continue
		}
		if value == nil {
			delete(result, key)
			continue
		}
		result[key] = value
	}
	return result
}

// sharedValuesDiffer reports whether document disagrees with the group's
// shared values on any key the group has a canonical value for.
func sharedValuesDiffer(document models.JSONMap, shared models.JSONMap, keys []string) bool {
	for _, key := range keys {
		canonical, ok := shared[key]
		if !ok {
			continue
		}
		current, present := document[key]
		if canonical == nil {
			if present && current != nil {
				return true
			}
			continue
		}
		if !jsonEqual(current, canonical) {
			return true
		}
	}
	return false
}

// jsonEqual compares two decoded JSON values by their encoding, so numbers
// decoded as float64 and int compare equal when they encode the same.
func jsonEqual(a any, b any) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	left, errLeft := json.Marshal(a)
	right, errRight := json.Marshal(b)
	return errLeft == nil && errRight == nil && string(left) == string(right)
}

// resolveNewEntryLocale picks the locale of a new entry: the requested one,
// else the site default. Entries of a type that is not localized always use
// the site default.
func resolveNewEntryLocale(db *gorm.DB, siteID string, contentType models.ContentType, requested string) (string, error) {
	set, err := LoadSiteLocaleSet(db, siteID)
	if err != nil {
		return "", err
	}
	locale, err := set.Resolve(requested)
	if err != nil {
		return "", err
	}
	if !contentType.IsLocalized && locale != set.Default {
		return "", apperror.WithCode(apperror.KindInvalid, ErrCodeTypeNotLocalized, "this content type is not translatable, so its entries use the site's default locale")
	}
	return locale, nil
}

// createTranslationGroup starts a new group for an entry that is not a
// translation of another.
func createTranslationGroup(tx *gorm.DB, siteID string, contentTypeID uuid.UUID) (uuid.UUID, error) {
	// Read under the caller's lock on the content type, which may have become
	// a single type since the caller loaded it.
	var isSingle bool
	if err := tx.Model(&models.ContentType{}).Select("is_single").Where("id = ?", contentTypeID).Scan(&isSingle).Error; err != nil {
		return uuid.Nil, err
	}
	group := models.ContentTranslationGroup{SiteID: siteID, ContentTypeID: contentTypeID, IsSingle: isSingle, SharedDocument: models.JSONMap{}, CreatedAt: time.Now()}
	if err := tx.Create(&group).Error; err != nil {
		if database.UniqueViolationConstraint(err) == singleGroupIndex {
			return uuid.Nil, errSingleEntryExists
		}
		return uuid.Nil, err
	}
	return group.ID, nil
}
