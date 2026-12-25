package services

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
)

// maxUsageEntries bounds how many entries a usage report names. The total
// still counts them all.
const maxUsageEntries = 20

// assetURLPattern finds the asset behind a file URL. Originals and renditions
// are both stored under uploads/<asset id>/, whatever serves them, so a link
// keeps its asset when the site moves to another domain or storage provider.
var assetURLPattern = regexp.MustCompile(`uploads/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/`)

type versionLinks struct {
	assets  []uuid.UUID
	entries []uuid.UUID
}

// collectVersionLinks reads the assets and entries a document uses: the ids in
// its media and reference fields, and the asset URLs anywhere in its text.
func collectVersionLinks(fields []models.ContentField, document map[string]interface{}) versionLinks {
	assets := collectPublicFieldIDs("media", fields, document)
	collectAssetURLs(document, assets)
	entries := collectPublicFieldIDs("reference", fields, document)
	return versionLinks{assets: sortedIDs(assets), entries: sortedIDs(entries)}
}

func collectAssetURLs(value any, found map[uuid.UUID]struct{}) {
	switch typed := value.(type) {
	case string:
		if !strings.Contains(typed, "uploads/") {
			return
		}
		for _, match := range assetURLPattern.FindAllStringSubmatch(typed, -1) {
			if id, err := uuid.Parse(match[1]); err == nil {
				found[id] = struct{}{}
			}
		}
	case models.JSONMap:
		for _, item := range typed {
			collectAssetURLs(item, found)
		}
	case map[string]interface{}:
		for _, item := range typed {
			collectAssetURLs(item, found)
		}
	case []interface{}:
		for _, item := range typed {
			collectAssetURLs(item, found)
		}
	}
}

// sortedIDs returns the ids in a fixed order, so concurrent saves lock the
// rows they link to in the same order.
func sortedIDs(set map[uuid.UUID]struct{}) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return ids
}

// recordVersionLinks stores what a version points at. A copied version may
// still name an asset or entry that was deleted since, so only rows that exist
// are linked. The lock keeps them until the link's foreign key does.
func recordVersionLinks(tx *gorm.DB, siteID string, versionID uuid.UUID, links versionLinks) error {
	if len(links.assets) > 0 {
		if err := tx.Exec(`INSERT INTO content_version_assets (content_version_id, asset_id)
			SELECT ?, id FROM assets WHERE site_id = ? AND id IN ? ORDER BY id FOR KEY SHARE`,
			versionID, siteID, links.assets).Error; err != nil {
			return err
		}
	}
	if len(links.entries) > 0 {
		if err := tx.Exec(`INSERT INTO content_version_references (content_version_id, content_entry_id)
			SELECT ?, id FROM content_entries WHERE site_id = ? AND id IN ? ORDER BY id FOR KEY SHARE`,
			versionID, siteID, links.entries).Error; err != nil {
			return err
		}
	}
	return nil
}

type UsageEntry struct {
	ID        uuid.UUID `json:"id"`
	TypeKey   string    `json:"type_key"`
	TypeName  string    `json:"type_name"`
	Title     string    `json:"title"`
	Locale    string    `json:"locale"`
	StageKey  string    `json:"stage_key"`
	UpdatedAt time.Time `json:"updated_at"`
	// IsLive reports that readers see the use now: it is in the published
	// version of an entry that is not archived.
	IsLive     bool `json:"is_live"`
	IsArchived bool `json:"is_archived"`
}

type Usage struct {
	UsedIDs []uuid.UUID `json:"used_ids"`
	Total   int64       `json:"total"`
	// Entries names the most recently changed ones, up to a limit.
	Entries []UsageEntry `json:"entries"`
}

type InUseError struct{ Usage *Usage }

func (e *InUseError) Error() string { return "it is still in use" }

// requireUnused turns a usage report into an InUseError when it found a use.
func requireUnused(usage *Usage, err error) error {
	if err != nil {
		return err
	}
	if len(usage.UsedIDs) > 0 {
		return &InUseError{Usage: usage}
	}
	return nil
}

// usageLinks selects the link rows of versions an entry currently shows or
// holds: its draft, its live version, or its scheduled one. Older versions do
// not count as use.
func (s *ContentService) usageLinks(table, column string, siteID string, ids []uuid.UUID) *gorm.DB {
	return s.db.Table(table+" AS link").
		Joins("JOIN content_versions v ON v.id = link.content_version_id").
		Joins("JOIN content_entries e ON e.id = v.content_entry_id AND v.id IN (e.draft_version_id, e.published_version_id, e.scheduled_version_id)").
		Where("e.site_id = ? AND link."+column+" IN ?", siteID, ids)
}

func (s *ContentService) AssetUsage(siteID string, assetIDs []uuid.UUID) (*Usage, error) {
	return s.usage("content_version_assets", "asset_id", siteID, assetIDs, nil)
}

// EntryUsage reports the entries that point at any of the entries. Entries in
// the list itself do not count: they are being removed together. A link names
// one translation but shows each reader the published one in their language,
// so a published entry is also used through links to its other translations.
func (s *ContentService) EntryUsage(siteID string, entryIDs []uuid.UUID) (*Usage, error) {
	var targets []struct{ EntryID, LinkedID uuid.UUID }
	if err := s.db.Table("content_entries AS entry").
		Select("entry.id AS entry_id, linked.id AS linked_id").
		Joins(`JOIN content_entries linked ON linked.translation_group_id = entry.translation_group_id
			AND (linked.id = entry.id OR entry.published_version_id IS NOT NULL)`).
		Where("entry.site_id = ? AND entry.id IN ?", siteID, entryIDs).
		Scan(&targets).Error; err != nil {
		return nil, err
	}
	linked := map[uuid.UUID]struct{}{}
	for _, target := range targets {
		linked[target.LinkedID] = struct{}{}
	}
	usage, err := s.usage("content_version_references", "content_entry_id", siteID, sortedIDs(linked), entryIDs)
	if err != nil {
		return nil, err
	}
	used := map[uuid.UUID]struct{}{}
	for _, target := range targets {
		if slices.Contains(usage.UsedIDs, target.LinkedID) {
			used[target.EntryID] = struct{}{}
		}
	}
	usage.UsedIDs = sortedIDs(used)
	return usage, nil
}

// usage reports the entries that link to any of ids, leaving out skipped ones.
func (s *ContentService) usage(table, column, siteID string, ids, skipped []uuid.UUID) (*Usage, error) {
	result := &Usage{UsedIDs: []uuid.UUID{}, Entries: []UsageEntry{}}
	if len(ids) == 0 {
		return result, nil
	}
	links := func() *gorm.DB {
		query := s.usageLinks(table, column, siteID, ids)
		if len(skipped) > 0 {
			query = query.Where("e.id NOT IN ?", skipped)
		}
		return query
	}
	if err := links().Distinct("link."+column).Pluck("link."+column, &result.UsedIDs).Error; err != nil {
		return nil, err
	}
	if len(result.UsedIDs) == 0 {
		return result, nil
	}
	if err := links().Select("COUNT(DISTINCT e.id)").Scan(&result.Total).Error; err != nil {
		return nil, err
	}
	err := s.db.Table("content_entries AS entry").
		Select(`entry.id, ct.key AS type_key, ct.name AS type_name, entry.display_title AS title, entry.locale_code AS locale,
			entry.current_stage_key AS stage_key, entry.updated_at, entry.is_archived,
			(NOT entry.is_archived AND EXISTS (
				SELECT 1 FROM `+table+` live WHERE live.content_version_id = entry.published_version_id AND live.`+column+` IN ?
			)) AS is_live`, ids).
		Joins("JOIN content_types ct ON ct.id = entry.content_type_id").
		Where("entry.id IN (?)", links().Select("e.id")).
		Order("entry.is_archived, entry.updated_at DESC, entry.id").
		Limit(maxUsageEntries).Scan(&result.Entries).Error
	return result, err
}
