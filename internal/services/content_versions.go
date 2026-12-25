package services

import (
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pagination"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

type VersionComparison struct {
	BaseVersion         models.ContentVersion `json:"base_version"`
	TargetVersion       models.ContentVersion `json:"target_version"`
	ChangedFieldKeys    []string              `json:"changed_field_keys"`
	ChangedTaxonomyKeys []string              `json:"changed_taxonomy_keys"`
	// ChangedSettings names what changed beside the content: author,
	// show_author, or published_at.
	ChangedSettings  []string                         `json:"changed_settings"`
	BaseTaxonomies   map[string][]models.TaxonomyTerm `json:"base_taxonomies"`
	TargetTaxonomies map[string][]models.TaxonomyTerm `json:"target_taxonomies"`
}

type ContentVersionSummary struct {
	ID             uuid.UUID `json:"id"`
	VersionNumber  int       `json:"version_number"`
	TransitionKind string    `json:"transition_kind"`
	StageKey       string    `json:"stage_key"`
	CreatedBy      *string   `json:"created_by,omitempty"`
	CreatedVia     string    `json:"created_via,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

func (s *ContentService) ListVersions(siteID, typeKey, entryID string, limit, offset int) ([]ContentVersionSummary, int64, error) {
	var entry models.ContentEntry
	if err := s.db.Select("content_entries.id").Joins("JOIN content_types ON content_types.id = content_entries.content_type_id").
		Where("content_entries.id = ? AND content_entries.site_id = ? AND content_types.key = ?", entryID, siteID, typeKey).
		First(&entry).Error; err != nil {
		return nil, 0, err
	}
	limit, offset = pagination.Normalize(limit, offset, 20, pagination.MaxLimit)
	query := s.db.Model(&models.ContentVersion{}).Where("content_entry_id = ?", entry.ID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	versions := []ContentVersionSummary{}
	err := query.Select("id", "version_number", "transition_kind", "stage_key", "created_by", "created_via", "created_at").
		Order("version_number DESC").Limit(limit).Offset(offset).Scan(&versions).Error
	return versions, total, err
}

func (s *ContentService) CompareVersions(siteID string, typeKey string, entryID string, baseVersionID string, targetVersionID string) (*VersionComparison, error) {
	contentType, err := s.GetContentType(siteID, typeKey)
	if err != nil {
		return nil, err
	}

	entryUUID, err := parseResourceID(entryID, "entry")
	if err != nil {
		return nil, err
	}

	var entry models.ContentEntry
	if err := s.db.Where("id = ? AND site_id = ? AND content_type_id = ?", entryUUID, siteID, contentType.ID).First(&entry).Error; err != nil {
		return nil, err
	}

	baseUUID, err := parseResourceID(baseVersionID, "version")
	if err != nil {
		return nil, err
	}
	targetUUID, err := parseResourceID(targetVersionID, "version")
	if err != nil {
		return nil, err
	}

	ids := []uuid.UUID{baseUUID, targetUUID}
	versions, err := s.getVersionsWithUser(ids)
	if err != nil {
		return nil, err
	}
	baseVersion, baseOK := versions[baseUUID]
	targetVersion, targetOK := versions[targetUUID]
	if !baseOK || !targetOK {
		return nil, gorm.ErrRecordNotFound
	}
	if baseVersion.ContentEntryID != entry.ID || targetVersion.ContentEntryID != entry.ID {
		return nil, apperror.Invalid("versions do not belong to the requested entry")
	}
	terms, err := s.getTaxonomyTermsForVersions(ids)
	if err != nil {
		return nil, err
	}
	baseTaxonomies, targetTaxonomies := terms[baseUUID], terms[targetUUID]
	if baseTaxonomies == nil {
		baseTaxonomies = map[string][]models.TaxonomyTerm{}
	}
	if targetTaxonomies == nil {
		targetTaxonomies = map[string][]models.TaxonomyTerm{}
	}

	return &VersionComparison{
		BaseVersion:         baseVersion,
		TargetVersion:       targetVersion,
		ChangedFieldKeys:    diffJSONKeys(baseVersion.Document, targetVersion.Document),
		ChangedTaxonomyKeys: diffJSONKeys(baseVersion.TaxonomySnapshot, targetVersion.TaxonomySnapshot),
		ChangedSettings:     changedVersionSettings(baseVersion, targetVersion),
		BaseTaxonomies:      baseTaxonomies,
		TargetTaxonomies:    targetTaxonomies,
	}, nil
}

func changedVersionSettings(base, target models.ContentVersion) []string {
	changed := []string{}
	if pointerDiffers(base.AuthorID, target.AuthorID, func(a, b string) bool { return a == b }) {
		changed = append(changed, "author")
	}
	if base.ShowAuthor != target.ShowAuthor {
		changed = append(changed, "show_author")
	}
	if pointerDiffers(base.PublishedAt, target.PublishedAt, time.Time.Equal) {
		changed = append(changed, "published_at")
	}
	return changed
}

func pointerDiffers[T any](a, b *T, equal func(T, T) bool) bool {
	if a == nil || b == nil {
		return a != b
	}
	return !equal(*a, *b)
}

func (s *ContentService) RestoreVersion(siteID string, typeKey string, entryID string, versionID string, userID string) (*ContentEntryDetail, error) {
	contentType, err := s.GetContentType(siteID, typeKey)
	if err != nil {
		return nil, err
	}

	entryUUID, err := parseResourceID(entryID, "entry")
	if err != nil {
		return nil, err
	}
	versionUUID, err := parseResourceID(versionID, "version")
	if err != nil {
		return nil, err
	}

	schema, err := contentType.DecodeSchema()
	if err != nil {
		return nil, err
	}
	sharedKeys := sharedFieldKeys(*contentType, schema)

	var entry models.ContentEntry
	if err := s.db.Where("id = ? AND site_id = ? AND content_type_id = ?", entryUUID, siteID, contentType.ID).First(&entry).Error; err != nil {
		return nil, err
	}

	version, err := s.getVersionWithUser(versionUUID)
	if err != nil {
		return nil, err
	}
	if version.ContentEntryID != entry.ID {
		return nil, apperror.Invalid("version does not belong to the requested entry")
	}

	assignments, err := stringSliceAssignments(version.TaxonomySnapshot)
	if err != nil {
		return nil, err
	}

	err = s.db.Transaction(func(tx *gorm.DB) error {
		// An old version restores this entry's own text only. Shared fields
		// keep the group's current values, so restoring one language never
		// rewinds the others on their next save.
		document := version.Document
		if len(sharedKeys) > 0 {
			group, err := lockTranslationGroup(tx, entry.TranslationGroupID)
			if err != nil {
				return err
			}
			document = applySharedValues(document, group.SharedDocument, sharedKeys)
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND site_id = ? AND content_type_id = ?", entryUUID, siteID, contentType.ID).
			First(&entry).Error; err != nil {
			return err
		}
		workflow, err := loadWorkflowForContentType(tx, *contentType)
		if err != nil {
			return err
		}
		if err := s.assertEntryEditableForSave(entry, workflow); err != nil {
			return err
		}
		previousStage := entry.CurrentStageKey

		nextVersion, err := s.createVersion(tx, &entry, *contentType, document, assignments, detailsOf(*version), userID, "restore", entry.CurrentStageKey)
		if err != nil {
			return err
		}

		now := time.Now()
		entry.DraftVersionID = &nextVersion.ID
		// Keep the list summary in step with the restored document, as a save does.
		// The slug stays as it is so restoring never changes the entry's URL.
		entry.DisplayTitle = extractDisplayTitle(*contentType, document)
		entry.UpdatedAt = now
		entry.UpdatedBy = valueconv.OptionalString(userID)

		if err := tx.Save(&entry).Error; err != nil {
			return err
		}
		return s.recordEntryEvents(tx, entry, *contentType, nextVersion, previousStage, webhooksvc.EventContentUpdated)
	})
	if err != nil {
		return nil, err
	}

	return s.GetContentEntry(siteID, typeKey, entryID)
}

func assertCurrentDraftVersion(tx *gorm.DB, entry models.ContentEntry, baseVersionID string) error {
	baseVersionID = strings.TrimSpace(baseVersionID)
	if baseVersionID == "" {
		return ErrBaseVersionRequired
	}
	baseUUID, err := uuid.Parse(baseVersionID)
	if err != nil {
		return ErrBaseVersionRequired
	}
	if entry.DraftVersionID != nil && *entry.DraftVersionID == baseUUID {
		return nil
	}

	currentNumber := 0
	currentDraftID := ""
	if entry.DraftVersionID != nil {
		currentDraftID = entry.DraftVersionID.String()
		var current models.ContentVersion
		if err := tx.Select("version_number").First(&current, "id = ?", *entry.DraftVersionID).Error; err == nil {
			currentNumber = current.VersionNumber
		}
	}
	return &ContentVersionConflictError{
		CurrentDraftVersionID: currentDraftID,
		CurrentVersionNumber:  currentNumber,
	}
}

func (s *ContentService) allocateVersionNumber(tx *gorm.DB, entry *models.ContentEntry) (int, error) {
	var next int64
	if err := tx.Raw(
		`UPDATE content_entries SET version_sequence = version_sequence + 1 WHERE id = ? RETURNING version_sequence`,
		entry.ID,
	).Scan(&next).Error; err != nil {
		return 0, err
	}
	if next < 1 {
		return 0, errors.New("failed to allocate content version number")
	}
	entry.VersionSequence = next
	return int(next), nil
}

// createVersion stores the next version of an entry and what it links to. The
// entry takes the version's author; the caller saves the entry.
func (s *ContentService) createVersion(tx *gorm.DB, entry *models.ContentEntry, contentType models.ContentType, document models.JSONMap, assignments map[string][]string, details versionDetails, userID string, transitionKind string, stageKey string) (*models.ContentVersion, error) {
	schema, err := contentType.DecodeSchema()
	if err != nil {
		return nil, err
	}
	nextVersionNumber, err := s.allocateVersionNumber(tx, entry)
	if err != nil {
		return nil, err
	}

	assignments, err = liveTaxonomyAssignments(tx, entry.SiteID, assignments)
	if err != nil {
		return nil, err
	}

	documentCopy := cloneJSONMap(document)
	taxonomySnapshot := make(models.JSONMap, len(assignments))
	for taxonomyKey, ids := range assignments {
		copied := append([]string{}, ids...)
		taxonomySnapshot[taxonomyKey] = copied
	}

	version := models.ContentVersion{
		SiteID:           entry.SiteID,
		ContentEntryID:   entry.ID,
		VersionNumber:    nextVersionNumber,
		TransitionKind:   transitionKind,
		StageKey:         stageKey,
		Document:         documentCopy,
		TaxonomySnapshot: taxonomySnapshot,
		AuthorID:         details.AuthorID,
		ShowAuthor:       details.ShowAuthor,
		PublishedAt:      details.PublishedAt,
		CreatedBy:        valueconv.OptionalString(userID),
		CreatedVia:       s.agentClient,
		CreatedAt:        time.Now(),
	}

	if err := tx.Create(&version).Error; err != nil {
		return nil, err
	}
	entry.AuthorID = details.AuthorID
	if err := recordVersionLinks(tx, entry.SiteID, version.ID, collectVersionLinks(schema.Fields, documentCopy)); err != nil {
		return nil, err
	}

	var records []models.ContentVersionTerm
	for _, binding := range contentType.Taxonomies {
		ids := assignments[binding.TaxonomyDefinition.Key]
		for _, rawID := range ids {
			termUUID, err := uuid.Parse(rawID)
			if err != nil {
				return nil, err
			}
			records = append(records, models.ContentVersionTerm{
				ContentVersionID:     version.ID,
				TaxonomyDefinitionID: binding.TaxonomyDefinitionID,
				TaxonomyTermID:       termUUID,
			})
		}
	}
	if len(records) > 0 {
		if err := tx.Create(&records).Error; err != nil {
			return nil, err
		}
	}

	return &version, nil
}

// liveTaxonomyAssignments drops terms that no longer exist. A version copied
// from an older one (a transition, a restore, a shared-field sync) carries
// that version's snapshot, which keeps the ids of terms deleted since. The
// lock keeps the remaining terms until the new version's rows reference them.
func liveTaxonomyAssignments(tx *gorm.DB, siteID string, assignments map[string][]string) (map[string][]string, error) {
	ids := make([]uuid.UUID, 0)
	for _, rawIDs := range assignments {
		for _, rawID := range rawIDs {
			id, err := uuid.Parse(rawID)
			if err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return assignments, nil
	}
	var existing []uuid.UUID
	if err := tx.Model(&models.TaxonomyTerm{}).
		Clauses(clause.Locking{Strength: "KEY SHARE"}).
		Where("site_id = ? AND id IN ?", siteID, ids).
		Pluck("id", &existing).Error; err != nil {
		return nil, err
	}
	live := make(map[uuid.UUID]struct{}, len(existing))
	for _, id := range existing {
		live[id] = struct{}{}
	}
	result := make(map[string][]string, len(assignments))
	for taxonomyKey, rawIDs := range assignments {
		kept := make([]string, 0, len(rawIDs))
		for _, rawID := range rawIDs {
			if _, ok := live[uuid.MustParse(rawID)]; ok {
				kept = append(kept, rawID)
			}
		}
		result[taxonomyKey] = kept
	}
	return result, nil
}

func (s *ContentService) getVersionWithUser(versionID uuid.UUID) (*models.ContentVersion, error) {
	var version models.ContentVersion
	if err := s.db.Preload("User").First(&version, "id = ?", versionID).Error; err != nil {
		return nil, err
	}
	return &version, nil
}

func (s *ContentService) getVersionsWithUser(versionIDs []uuid.UUID) (map[uuid.UUID]models.ContentVersion, error) {
	versionIDs = uniqueVersionIDs(versionIDs)
	result := make(map[uuid.UUID]models.ContentVersion, len(versionIDs))
	if len(versionIDs) == 0 {
		return result, nil
	}

	var versions []models.ContentVersion
	if err := s.db.Preload("User").Preload("Author").Where("id IN ?", versionIDs).Find(&versions).Error; err != nil {
		return nil, err
	}

	for _, version := range versions {
		result[version.ID] = version
	}
	return result, nil
}

func diffJSONKeys(base models.JSONMap, target models.JSONMap) []string {
	keys := make(map[string]struct{})
	for key := range base {
		keys[key] = struct{}{}
	}
	for key := range target {
		keys[key] = struct{}{}
	}

	changed := make([]string, 0, len(keys))
	for key := range keys {
		if !reflect.DeepEqual(base[key], target[key]) {
			changed = append(changed, key)
		}
	}
	sort.Strings(changed)
	return changed
}

func cloneJSONMap(input models.JSONMap) models.JSONMap {
	if input == nil {
		return models.JSONMap{}
	}

	payload, err := json.Marshal(input)
	if err != nil {
		return models.JSONMap{}
	}

	var cloned models.JSONMap
	if err := json.Unmarshal(payload, &cloned); err != nil {
		return models.JSONMap{}
	}
	if cloned == nil {
		return models.JSONMap{}
	}
	return cloned
}
