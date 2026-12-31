package services

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

// EntryTranslation is one locale of an entry's translation group in the
// entry detail.
type EntryTranslation struct {
	EntryID           uuid.UUID  `json:"entry_id"`
	Locale            string     `json:"locale"`
	StageKey          string     `json:"stage_key"`
	Slug              string     `json:"slug"`
	PublishedSlug     *string    `json:"published_slug,omitempty"`
	PublishedAt       *time.Time `json:"published_at,omitempty"`
	IsArchived        bool       `json:"is_archived"`
	SharedFieldsStale bool       `json:"shared_fields_stale"`
}

func (s *ContentService) contentTypeIsLocalized(contentTypeID uuid.UUID) (bool, error) {
	var localized bool
	err := s.db.Model(&models.ContentType{}).Select("is_localized").Where("id = ?", contentTypeID).Scan(&localized).Error
	return localized, err
}

func (s *ContentService) resolveCreateLocale(siteID string, contentType models.ContentType, input ContentEntryInput) (string, error) {
	translationOf := strings.TrimSpace(input.TranslationOf)
	if translationOf != "" {
		if !contentType.IsLocalized {
			return "", apperror.WithCode(apperror.KindInvalid, ErrCodeTypeNotLocalized, "this content type is not translatable")
		}
		if strings.TrimSpace(input.Locale) == "" {
			return "", apperror.Invalid("locale is required for a translation")
		}
	}
	return resolveNewEntryLocale(s.db, siteID, contentType, input.Locale)
}

// translationGroupForCreate returns the group a new entry joins. Without a
// translation source it starts a new group. The returned group is nil unless
// the type has shared fields, in which case it is locked for the save.
func (s *ContentService) translationGroupForCreate(tx *gorm.DB, siteID string, contentType models.ContentType, locale string, translationOf string, needGroup bool) (uuid.UUID, *models.ContentTranslationGroup, error) {
	translationOf = strings.TrimSpace(translationOf)
	if translationOf == "" {
		groupID, err := createTranslationGroup(tx, siteID, contentType.ID)
		if err != nil || !needGroup {
			return groupID, nil, err
		}
		return groupID, &models.ContentTranslationGroup{ID: groupID, SiteID: siteID, ContentTypeID: contentType.ID, SharedDocument: models.JSONMap{}}, nil
	}

	source, err := findTranslationSource(tx, siteID, contentType.ID, translationOf)
	if err != nil {
		return uuid.Nil, nil, err
	}
	group, err := lockTranslationGroup(tx, source.TranslationGroupID)
	if err != nil {
		// The source was the group's last entry and was deleted meanwhile.
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return uuid.Nil, nil, errTranslationSourceNotFound
		}
		return uuid.Nil, nil, err
	}
	var exists bool
	if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM content_entries WHERE translation_group_id = ? AND locale_code = ?)", group.ID, locale).
		Scan(&exists).Error; err != nil {
		return uuid.Nil, nil, err
	}
	if exists {
		return uuid.Nil, nil, apperror.WithCode(apperror.KindConflict, ErrCodeTranslationExists, "this content already has a translation in "+locale)
	}
	if !needGroup {
		return group.ID, nil, nil
	}
	return group.ID, group, nil
}

var errTranslationSourceNotFound = apperror.WithCode(apperror.KindInvalid, ErrCodeTranslationNotFound, "the entry to translate was not found in this content type")

func findTranslationSource(db *gorm.DB, siteID string, contentTypeID uuid.UUID, translationOf string) (models.ContentEntry, error) {
	var source models.ContentEntry
	sourceID, err := parseResourceID(translationOf, "translation source")
	if err != nil {
		return source, err
	}
	err = db.Select("id", "translation_group_id", "draft_version_id", "scheduled_version_id", "published_version_id").
		Where("id = ? AND site_id = ? AND content_type_id = ?", sourceID, siteID, contentTypeID).
		First(&source).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return source, errTranslationSourceNotFound
	}
	return source, err
}

// translationSharedValues returns the shared values a new translation starts
// with: the group's, or the source entry's own for a field the group holds no
// value for yet, such as one that was only just marked as shared.
func (s *ContentService) translationSharedValues(siteID string, contentTypeID uuid.UUID, translationOf string, keys []string) (models.JSONMap, error) {
	source, err := findTranslationSource(s.db, siteID, contentTypeID, translationOf)
	if err != nil {
		return nil, err
	}
	var group models.ContentTranslationGroup
	if err := s.db.Select("id", "shared_document").First(&group, "id = ?", source.TranslationGroupID).Error; err != nil {
		return nil, err
	}
	shared := cloneJSONMap(group.SharedDocument)
	headID := entryHeadVersionID(source)
	if headID == nil {
		return shared, nil
	}
	var head models.ContentVersion
	if err := s.db.Select("id", "document").First(&head, "id = ?", *headID).Error; err != nil {
		return nil, err
	}
	for key, value := range extractSharedValues(head.Document, keys) {
		if _, ok := shared[key]; !ok {
			shared[key] = value
		}
	}
	return shared, nil
}

// translationDetails returns what a new translation starts with beside its
// text. It is by the source's author. The publish date stays with the source,
// since each translation goes public on its own.
func translationDetails(tx *gorm.DB, siteID string, contentTypeID uuid.UUID, translationOf string) (versionDetails, error) {
	source, err := findTranslationSource(tx, siteID, contentTypeID, translationOf)
	if err != nil {
		return versionDetails{}, err
	}
	headID := entryHeadVersionID(source)
	if headID == nil {
		return versionDetails{ShowAuthor: true}, nil
	}
	details, err := loadVersionDetails(tx, *headID)
	details.PublishedAt = nil
	return details, err
}

func lockTranslationGroup(tx *gorm.DB, groupID uuid.UUID) (*models.ContentTranslationGroup, error) {
	var group models.ContentTranslationGroup
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&group, "id = ?", groupID).Error; err != nil {
		return nil, err
	}
	return &group, nil
}

func lockTranslationGroupOfEntry(tx *gorm.DB, siteID string, contentTypeID uuid.UUID, entryID uuid.UUID) (*models.ContentTranslationGroup, error) {
	var entry models.ContentEntry
	if err := tx.Select("translation_group_id").
		Where("id = ? AND site_id = ? AND content_type_id = ?", entryID, siteID, contentTypeID).
		First(&entry).Error; err != nil {
		return nil, err
	}
	return lockTranslationGroup(tx, entry.TranslationGroupID)
}

// deleteEmptyTranslationGroup removes a group once its last entry is gone.
func deleteEmptyTranslationGroup(tx *gorm.DB, groupID uuid.UUID) error {
	return tx.Exec(`DELETE FROM content_translation_groups g
		WHERE g.id = ? AND NOT EXISTS (SELECT 1 FROM content_entries e WHERE e.translation_group_id = g.id)`, groupID).Error
}

// stageIsEditable reports whether entries in stageKey can be saved without a
// transition first, matching assertEntryEditableForSave.
func stageIsEditable(workflow *models.WorkflowDefinition, stageKey string) bool {
	return assertStageEditable(workflow, stageKey) == nil
}

// syncSharedFields makes the saved entry's shared values the group's
// canonical ones and writes them into every translation that can be edited
// now. The caller holds the group lock. Translations that are published or scheduled keep their versions and
// report stale shared fields until they are revised.
func (s *ContentService) syncSharedFields(tx *gorm.DB, contentType models.ContentType, workflow *models.WorkflowDefinition, saved models.ContentEntry, document models.JSONMap, keys []string, userID string) error {
	shared := extractSharedValues(document, keys)
	now := time.Now()
	if err := tx.Model(&models.ContentTranslationGroup{}).Where("id = ?", saved.TranslationGroupID).
		Updates(map[string]any{"shared_document": shared, "shared_updated_at": now}).Error; err != nil {
		return err
	}

	var siblings []models.ContentEntry
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("translation_group_id = ? AND id <> ? AND is_archived = FALSE", saved.TranslationGroupID, saved.ID).
		Order("id ASC").Find(&siblings).Error; err != nil {
		return err
	}
	for _, sibling := range siblings {
		version, err := s.syncEntrySharedFields(tx, contentType, workflow, &sibling, shared, keys, userID)
		if err != nil {
			return err
		}
		if version == nil {
			continue
		}
		sibling.UpdatedAt = now
		if err := tx.Save(&sibling).Error; err != nil {
			return err
		}
		if err := s.recordEntryEvents(tx, sibling, contentType, version, sibling.CurrentStageKey, webhooksvc.EventContentUpdated); err != nil {
			return err
		}
	}
	return nil
}

// syncEntrySharedFields writes shared values into an entry's draft as a new
// version when it can be edited and holds different ones. It returns nil when
// nothing changed; otherwise the caller saves the entry.
func (s *ContentService) syncEntrySharedFields(tx *gorm.DB, contentType models.ContentType, workflow *models.WorkflowDefinition, entry *models.ContentEntry, shared models.JSONMap, keys []string, userID string) (*models.ContentVersion, error) {
	if entry.DraftVersionID == nil || !stageIsEditable(workflow, entry.CurrentStageKey) {
		return nil, nil
	}
	var draft models.ContentVersion
	if err := tx.Select("id", "document", "taxonomy_snapshot", "author_id", "show_author", "published_at").First(&draft, "id = ?", *entry.DraftVersionID).Error; err != nil {
		return nil, err
	}
	if !sharedValuesDiffer(draft.Document, shared, keys) {
		return nil, nil
	}
	assignments, err := stringSliceAssignments(draft.TaxonomySnapshot)
	if err != nil {
		return nil, err
	}
	version, err := s.createVersion(tx, entry, contentType, applySharedValues(draft.Document, shared, keys), assignments, detailsOf(draft), userID, transitionKindSharedSync, entry.CurrentStageKey)
	if err != nil {
		return nil, err
	}
	entry.DraftVersionID = &version.ID
	entry.UpdatedBy = valueconv.OptionalString(userID)
	return version, nil
}

// withGroupSharedValues returns document with the entry's group shared values
// applied, for transitions that return an entry to editing.
func (s *ContentService) withGroupSharedValues(tx *gorm.DB, contentType models.ContentType, entry models.ContentEntry, document models.JSONMap) (models.JSONMap, error) {
	schema, err := contentType.DecodeSchema()
	if err != nil {
		return nil, err
	}
	keys := sharedFieldKeys(contentType, schema)
	if len(keys) == 0 {
		return document, nil
	}
	// A plain read: the save path locks the group before entries, so taking
	// a group lock here, after the entry lock, could deadlock with it. A save
	// that commits later re-syncs this entry once it is editable.
	var group models.ContentTranslationGroup
	if err := tx.Select("id", "shared_document").First(&group, "id = ?", entry.TranslationGroupID).Error; err != nil {
		return nil, err
	}
	return applySharedValues(document, group.SharedDocument, keys), nil
}

// populateEntryTranslations fills the detail's translation list and stale
// shared-field flags.
func (s *ContentService) populateEntryTranslations(detail *ContentEntryDetail) error {
	entry := detail.Entry
	var siblings []models.ContentEntry
	if err := s.db.Select("id", "locale_code", "current_stage_key", "slug", "published_slug", "published_at", "is_archived", "draft_version_id", "published_version_id").
		Where("translation_group_id = ?", entry.TranslationGroupID).
		Find(&siblings).Error; err != nil {
		return err
	}

	stale := map[uuid.UUID]bool{}
	schema, err := detail.ContentType.DecodeSchema()
	if err != nil {
		return err
	}
	if keys := sharedFieldKeys(detail.ContentType, schema); len(keys) > 0 {
		var group models.ContentTranslationGroup
		if err := s.db.Select("id", "shared_document").First(&group, "id = ?", entry.TranslationGroupID).Error; err != nil {
			return err
		}
		versionIDs := []uuid.UUID{}
		for _, sibling := range siblings {
			for _, id := range []*uuid.UUID{sibling.DraftVersionID, sibling.PublishedVersionID} {
				if id != nil {
					versionIDs = append(versionIDs, *id)
				}
			}
		}
		documents := map[uuid.UUID]models.JSONMap{}
		if len(versionIDs) > 0 {
			var versions []models.ContentVersion
			if err := s.db.Select("id", "document").Where("id IN ?", versionIDs).Find(&versions).Error; err != nil {
				return err
			}
			for _, version := range versions {
				documents[version.ID] = version.Document
			}
		}
		for _, sibling := range siblings {
			for _, id := range []*uuid.UUID{sibling.DraftVersionID, sibling.PublishedVersionID} {
				if id != nil && sharedValuesDiffer(documents[*id], group.SharedDocument, keys) {
					stale[sibling.ID] = true
				}
			}
		}
	}

	order := map[string]int{}
	if set, err := LoadSiteLocaleSet(s.db, entry.SiteID); err == nil {
		for index, locale := range set.Locales {
			order[locale.Code] = index
		}
	} else {
		return err
	}
	slices.SortFunc(siblings, func(a, b models.ContentEntry) int {
		if order[a.LocaleCode] != order[b.LocaleCode] {
			return order[a.LocaleCode] - order[b.LocaleCode]
		}
		return strings.Compare(a.LocaleCode, b.LocaleCode)
	})

	detail.Translations = make([]EntryTranslation, 0, len(siblings))
	for _, sibling := range siblings {
		detail.Translations = append(detail.Translations, EntryTranslation{
			EntryID: sibling.ID, Locale: sibling.LocaleCode, StageKey: sibling.CurrentStageKey,
			Slug: sibling.Slug, PublishedSlug: sibling.PublishedSlug, PublishedAt: sibling.PublishedAt,
			IsArchived: sibling.IsArchived, SharedFieldsStale: stale[sibling.ID],
		})
	}
	detail.SharedFieldsStale = stale[entry.ID]
	return nil
}

// populateTranslationSummaries attaches each list row's translation group
// with one query for the page.
func (s *ContentService) populateTranslationSummaries(entries []models.ContentEntry) error {
	if len(entries) == 0 {
		return nil
	}
	groupIDs := make([]uuid.UUID, 0, len(entries))
	for _, entry := range entries {
		groupIDs = append(groupIDs, entry.TranslationGroupID)
	}
	var rows []models.ContentEntry
	if err := s.db.Select("id", "translation_group_id", "locale_code", "current_stage_key", "is_archived").
		Where("translation_group_id IN ?", groupIDs).
		Order("locale_code ASC").Find(&rows).Error; err != nil {
		return err
	}
	byGroup := map[uuid.UUID][]models.EntryTranslationSummary{}
	for _, row := range rows {
		byGroup[row.TranslationGroupID] = append(byGroup[row.TranslationGroupID], models.EntryTranslationSummary{
			EntryID: row.ID, Locale: row.LocaleCode, StageKey: row.CurrentStageKey, IsArchived: row.IsArchived,
		})
	}
	for i := range entries {
		entries[i].Translations = byGroup[entries[i].TranslationGroupID]
	}
	return nil
}

// entryHeadVersionID is the newest version of an entry: its draft, else its
// scheduled version, else its live one.
func entryHeadVersionID(entry models.ContentEntry) *uuid.UUID {
	switch {
	case entry.DraftVersionID != nil:
		return entry.DraftVersionID
	case entry.ScheduledVersionID != nil:
		return entry.ScheduledVersionID
	default:
		return entry.PublishedVersionID
	}
}

// TranslationSeed is what a new translation starts from: the source entry's
// newest version, slug and taxonomy assignments.
type TranslationSeed struct {
	SourceID        string
	Slug            string
	Document        models.JSONMap
	TaxonomyTermIDs map[string][]string
	// SharedFields are the type's fields that hold one value for the whole
	// translation group. A new translation always takes them from the group,
	// whatever values a caller passes.
	SharedFields []string
}

func (s *ContentService) LoadTranslationSeed(siteID string, typeKey string, sourceID string) (*models.ContentType, *TranslationSeed, error) {
	contentType, err := s.GetContentType(siteID, typeKey)
	if err != nil {
		return nil, nil, err
	}
	if !contentType.IsLocalized {
		return nil, nil, apperror.WithCode(apperror.KindInvalid, ErrCodeTypeNotLocalized, "this content type is not translatable")
	}
	sourceUUID, err := parseResourceID(sourceID, "entry")
	if err != nil {
		return nil, nil, err
	}
	var source models.ContentEntry
	if err := s.db.Where("id = ? AND site_id = ? AND content_type_id = ?", sourceUUID, siteID, contentType.ID).First(&source).Error; err != nil {
		return nil, nil, err
	}
	headID := entryHeadVersionID(source)
	if headID == nil {
		return nil, nil, apperror.Invalid("the entry to translate has no saved version")
	}
	var version models.ContentVersion
	if err := s.db.Select("id", "document").First(&version, "id = ?", *headID).Error; err != nil {
		return nil, nil, err
	}
	terms, err := s.getTaxonomyTermsForVersion(version.ID)
	if err != nil {
		return nil, nil, err
	}
	termIDs := make(map[string][]string, len(terms))
	for key, list := range terms {
		for _, term := range list {
			termIDs[key] = append(termIDs[key], term.ID.String())
		}
	}
	document := make(models.JSONMap, len(version.Document))
	for key, value := range version.Document {
		document[key] = value
	}
	schema, err := contentType.DecodeSchema()
	if err != nil {
		return nil, nil, err
	}
	return contentType, &TranslationSeed{
		SourceID: source.ID.String(), Slug: source.Slug, Document: document, TaxonomyTermIDs: termIDs,
		SharedFields: sharedFieldKeys(*contentType, schema),
	}, nil
}

// CreateTranslation starts a translation of an entry in another locale. The
// new entry copies the source's newest version, slug and taxonomy
// assignments, so it is valid from the start and the editor (or Translate
// with AI) replaces the text afterwards.
func (s *ContentService) CreateTranslation(siteID string, typeKey string, sourceID string, userID string, locale string) (*ContentEntryDetail, error) {
	if strings.TrimSpace(locale) == "" {
		return nil, apperror.Invalid("locale is required for a translation")
	}
	_, seed, err := s.LoadTranslationSeed(siteID, typeKey, sourceID)
	if err != nil {
		return nil, err
	}
	return s.CreateContentEntry(siteID, typeKey, userID, ContentEntryInput{
		Slug:            &seed.Slug,
		Document:        seed.Document,
		TaxonomyTermIDs: seed.TaxonomyTermIDs,
		Locale:          locale,
		TranslationOf:   seed.SourceID,
	})
}
