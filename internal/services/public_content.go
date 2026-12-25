package services

import (
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
)

// getPublicVersions loads versions by id. documentKeys narrows each document
// to those top-level keys inside the database; nil loads whole documents.
func (s *ContentService) getPublicVersions(ids []uuid.UUID, documentKeys []string) (map[uuid.UUID]models.ContentVersion, error) {
	result := make(map[uuid.UUID]models.ContentVersion, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	query := s.db.Select("id", "document", "created_at", "author_id", "show_author")
	if documentKeys != nil {
		query = s.db.Select(`id, created_at, author_id, show_author, (
			SELECT COALESCE(jsonb_object_agg(field.key, field.value), '{}'::jsonb)
			FROM jsonb_each(document) field WHERE field.key IN ?
		) AS document`, documentKeys)
	}
	var versions []models.ContentVersion
	if err := query.Where("id IN ?", ids).Find(&versions).Error; err != nil {
		return nil, err
	}
	for _, version := range versions {
		result[version.ID] = version
	}
	return result, nil
}

func (s *ContentService) getPublicVersion(id uuid.UUID, documentKeys []string) (*models.ContentVersion, error) {
	versions, err := s.getPublicVersions([]uuid.UUID{id}, documentKeys)
	if err != nil {
		return nil, err
	}
	version, ok := versions[id]
	if !ok {
		return nil, gorm.ErrRecordNotFound
	}
	return &version, nil
}

// loadPublicReferences resolves referenced entry ids to the published entry
// a reader of this request should see: for a localized target type, the
// group's translation earliest in chain; otherwise the referenced entry. The
// result is keyed by the id stored in the document.
func (s *ContentService) loadPublicReferences(siteID string, fields []models.ContentField, chain []string, documents ...map[string]interface{}) (map[string]models.JSONMap, error) {
	ids := collectPublicFieldIDs("reference", fields, documents...)
	result := make(map[string]models.JSONMap, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	keys := make([]uuid.UUID, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	if len(chain) == 0 {
		chain = []string{""}
	}
	now := time.Now()
	// Chunk to bound bind parameters even for large repeated blocks.
	for start := 0; start < len(keys); start += 500 {
		end := min(start+500, len(keys))
		type pick struct {
			RefID   uuid.UUID
			EntryID uuid.UUID
		}
		var picks []pick
		if err := s.db.Table("content_entries AS r").
			Select("DISTINCT ON (r.id) r.id AS ref_id, e.id AS entry_id").
			Joins("JOIN content_types ct ON ct.id = r.content_type_id AND ct.site_id = ? AND ct.is_public = TRUE", siteID).
			Joins("JOIN content_entries e ON e.translation_group_id = r.translation_group_id").
			Where("r.id IN ? AND r.site_id = ?", keys[start:end], siteID).
			Where("e.site_id = ? AND e.is_archived = FALSE AND e.published_version_id IS NOT NULL AND e.published_at IS NOT NULL AND e.published_at <= ?", siteID, now).
			Where("(ct.is_localized AND e.locale_code IN ?) OR (NOT ct.is_localized AND e.id = r.id)", chain).
			Order(localeRankOrder("r.id", "e.locale_code", chain)).
			Scan(&picks).Error; err != nil {
			return nil, err
		}
		if len(picks) == 0 {
			continue
		}
		entryIDs := make([]uuid.UUID, 0, len(picks))
		for _, item := range picks {
			entryIDs = append(entryIDs, item.EntryID)
		}
		var entries []models.ContentEntry
		if err := s.db.Select("id", "content_type_id", "published_version_id", "published_slug", "slug", "published_at", "locale_code").
			Preload("ContentType", func(db *gorm.DB) *gorm.DB {
				return db.Select("id", "key", "name", "title_field", "slug_field", "is_single")
			}).
			Preload("PublishedVersion", func(db *gorm.DB) *gorm.DB { return db.Select("id", "document") }).
			Scopes(publicContentEligibility(siteID, now)).
			Where("id IN ?", entryIDs).
			Find(&entries).Error; err != nil {
			return nil, err
		}
		byID := make(map[uuid.UUID]models.ContentEntry, len(entries))
		for _, entry := range entries {
			byID[entry.ID] = entry
		}
		for _, item := range picks {
			entry, ok := byID[item.EntryID]
			if !ok || entry.PublishedVersion == nil {
				continue
			}
			result[item.RefID.String()] = models.JSONMap{
				"id": entry.ID.String(), "type_key": entry.ContentType.Key, "locale": entry.LocaleCode,
				"slug": publicContentSlug(entry), "display_title": extractDisplayTitle(entry.ContentType, entry.PublishedVersion.Document),
				"published_at": entry.PublishedAt,
			}
		}
	}
	return result, nil
}

func (s *ContentService) getPublicContentType(siteID, typeKey string) (*models.ContentType, error) {
	var contentType models.ContentType
	err := s.db.Select("id", "key", "name", "schema", "title_field", "slug_field", "is_public", "is_localized",
		"is_single", "bylines_enabled").
		Where("site_id = ? AND key = ?", siteID, typeKey).First(&contentType).Error
	return &contentType, err
}

// clonePublicDocument copies JSON already decoded by the database scanner.
// Write-side normalization remains separate because callers can supply typed Go values.
func clonePublicDocument(input models.JSONMap) models.JSONMap {
	result := make(models.JSONMap, len(input))
	for key, value := range input {
		result[key] = clonePublicValue(value)
	}
	return result
}

func clonePublicValue(value any) any {
	switch v := value.(type) {
	case models.JSONMap:
		return clonePublicDocument(v)
	case map[string]any:
		result := make(map[string]any, len(v))
		for key, item := range v {
			result[key] = clonePublicValue(item)
		}
		return result
	case []any:
		result := make([]any, len(v))
		for i, item := range v {
			result[i] = clonePublicValue(item)
		}
		return result
	case []string:
		return append([]string(nil), v...)
	default:
		return value
	}
}

// Only include expansion mutates database-scanned documents.
// maxSelectedFields bounds a public read's field selection.
const maxSelectedFields = 100

// selectedDocumentKeys returns the document keys a field selection needs: the
// selected fields, plus the ones a display title is built from. A nil
// selection means every field and returns nil.
func selectedDocumentKeys(contentType models.ContentType, selected []string) ([]string, error) {
	if selected == nil {
		return nil, nil
	}
	if len(selected) > maxSelectedFields {
		return nil, apperror.Invalidf("fields accepts at most %d names", maxSelectedFields)
	}
	for _, key := range selected {
		if !contentKeyPattern.MatchString(key) {
			return nil, apperror.Invalid("invalid field selection")
		}
	}
	return append(slices.Clone(selected), contentType.TitleField, contentType.SlugField), nil
}

// selectDocumentFields keeps only the selected fields of a document; a nil
// selection keeps them all.
func selectDocumentFields(document models.JSONMap, selected []string) models.JSONMap {
	if selected == nil {
		return document
	}
	result := make(models.JSONMap, len(selected))
	for _, key := range selected {
		if value, ok := document[key]; ok {
			result[key] = value
		}
	}
	return result
}

func publicDocumentForIncludes(document models.JSONMap, include []string) models.JSONMap {
	for _, item := range include {
		if key := strings.TrimSpace(item); key == "media" || key == "references" {
			return clonePublicDocument(document)
		}
	}
	return document
}

func uniqueVersionIDs(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(ids))
	result := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			result = append(result, id)
		}
	}
	return result
}

// publicEntryEligibility is the visibility boundary for one entry, for callers
// that already loaded its content type and checked that it is public. The
// predicates match the partial idx_content_entries_published index, so a
// public list count is an index-only scan. The published version needs no
// existence check: its foreign key sets the column to NULL on delete.
func publicEntryEligibility(siteID string, now time.Time) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		return db.Where("content_entries.site_id = ? AND content_entries.is_archived = FALSE", siteID).
			Where("content_entries.published_version_id IS NOT NULL").
			Where("content_entries.published_at IS NOT NULL AND content_entries.published_at <= ?", now)
	}
}

// publicContentEligibility adds the content-type check for queries that span
// types, such as reference expansion.
func publicContentEligibility(siteID string, now time.Time) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		return db.Scopes(publicEntryEligibility(siteID, now)).
			Where("EXISTS (SELECT 1 FROM content_types ct WHERE ct.id = content_entries.content_type_id AND ct.site_id = ? AND ct.is_public = TRUE)", siteID)
	}
}
