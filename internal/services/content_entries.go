package services

import (
	"maps"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pagination"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

type ContentEntryInput struct {
	// Slug is generated from the document when it is empty. Left out, an update
	// keeps the current one.
	Slug     *string        `json:"slug,omitempty"`
	Document models.JSONMap `json:"document"`
	// TaxonomyTermIDs holds term ids by taxonomy key. An update keeps the terms
	// of a taxonomy that is left out or null; an empty list removes them.
	TaxonomyTermIDs map[string][]string `json:"taxonomy_term_ids"`
	// BaseVersionID is required on updates: the draft version the client loaded.
	BaseVersionID string `json:"base_version_id,omitempty"`
	// Locale is the site locale of a new entry; empty means the site default.
	// Updates keep the entry's locale.
	Locale string `json:"locale,omitempty"`
	// TranslationOf makes a new entry a translation of that entry: it joins
	// the entry's translation group and takes the group's shared values.
	TranslationOf string `json:"translation_of,omitempty"`
	// AuthorID is the user the content is by. Left out, a new entry is by its
	// creator, a translation by the source's author, and an update keeps the
	// current author. Null removes it.
	AuthorID valueconv.Optional[string] `json:"author_id,omitzero"`
	// ShowAuthor lets readers see the author when the type uses bylines. Nil
	// keeps the current choice, which starts as true.
	ShowAuthor *bool `json:"show_author,omitempty"`
	// PublishedAt sets the public date by hand. It applies at the next publish.
	// Left out, the current value stays; null returns to the date of the first
	// publish.
	PublishedAt valueconv.Optional[time.Time] `json:"published_at,omitzero"`
}

type ContentEntryListFilters struct {
	// Locale filters to one locale. Empty means the site default on a
	// localized type, and "all" lists every locale.
	Locale   string
	Stage    string
	Search   string
	Author   string
	Sort     string
	Archived bool
	Limit    int
	Offset   int
}

type ContentEntryDetail struct {
	Entry models.ContentEntry `json:"entry"`
	// Author is who the entry's draft is by. It is set even for an author who
	// may no longer be picked, such as one who left the site.
	Author              *AuthorOption                    `json:"author,omitempty"`
	ContentType         models.ContentType               `json:"content_type"`
	DraftVersion        *models.ContentVersion           `json:"draft_version,omitempty"`
	PublishedVersion    *models.ContentVersion           `json:"published_version,omitempty"`
	ScheduledVersion    *models.ContentVersion           `json:"scheduled_version,omitempty"`
	DraftTaxonomies     map[string][]models.TaxonomyTerm `json:"draft_taxonomies,omitempty"`
	PublishedTaxonomies map[string][]models.TaxonomyTerm `json:"published_taxonomies,omitempty"`
	ScheduledTaxonomies map[string][]models.TaxonomyTerm `json:"scheduled_taxonomies,omitempty"`
	TaxonomyBindings    []models.ContentTypeTaxonomy     `json:"taxonomy_bindings"`
	// Translations lists every entry of the translation group, this one
	// included, ordered by the site's locale order.
	Translations []EntryTranslation `json:"translations"`
	// SharedFieldsStale reports that this entry's draft or live version holds
	// shared values that differ from the group's current ones.
	SharedFieldsStale bool `json:"shared_fields_stale"`
	// Preview says whether the Preview button works. Only the admin entry
	// read fills it.
	Preview *PreviewAvailability `json:"preview,omitempty"`
}

// applyAdminLocaleFilter narrows an admin entry query to one locale. On a
// localized type an empty locale means the site default and "all" keeps
// every locale; a non-localized type ignores the filter, though a named
// locale must still exist on the site.
func (s *ContentService) applyAdminLocaleFilter(query *gorm.DB, siteID string, contentTypeID uuid.UUID, requested string) (*gorm.DB, error) {
	locale := strings.TrimSpace(requested)
	if locale == localeFilterAll {
		return query, nil
	}
	localized, err := s.contentTypeIsLocalized(contentTypeID)
	if err != nil {
		return nil, err
	}
	if !localized && locale == "" {
		return query, nil
	}
	set, err := LoadSiteLocaleSet(s.db, siteID)
	if err != nil {
		return nil, err
	}
	resolved, err := set.Resolve(locale)
	if err != nil {
		return nil, err
	}
	if localized {
		query = query.Where("locale_code = ?", resolved)
	}
	return query, nil
}

func (s *ContentService) ListContentEntries(siteID string, typeKey string, filters ContentEntryListFilters) ([]models.ContentEntry, int64, error) {
	contentTypeID, err := s.contentTypeID(siteID, typeKey)
	if err != nil {
		return nil, 0, err
	}

	query := s.db.Model(&models.ContentEntry{}).
		Where("site_id = ? AND content_type_id = ?", siteID, contentTypeID).
		Where("is_archived = ?", filters.Archived)

	if query, err = s.applyAdminLocaleFilter(query, siteID, contentTypeID, filters.Locale); err != nil {
		return nil, 0, err
	}

	if filters.Stage != "" {
		query = query.Where("current_stage_key = ?", filters.Stage)
	}
	return s.listContentPage(query, filters)
}

func (s *ContentService) listContentPage(query *gorm.DB, filters ContentEntryListFilters) ([]models.ContentEntry, int64, error) {
	limit, offset := pagination.Normalize(filters.Limit, filters.Offset, 20, pagination.MaxLimit)
	if filters.Author != "" {
		authorID, err := parseResourceID(filters.Author, "author")
		if err != nil {
			return nil, 0, err
		}
		query = query.Where("author_id = ?", authorID)
	}
	if filters.Search != "" {
		like := "%" + strings.TrimSpace(filters.Search) + "%"
		query = query.Where("display_title ILIKE ? OR slug ILIKE ?", like, like)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// Only fixed expressions reach ORDER BY. The id breaks ties across pages.
	field := strings.TrimPrefix(filters.Sort, "-")
	column, ok := map[string]string{
		"title":   "LOWER(content_entries.display_title)",
		"status":  "content_entries.current_stage_key",
		"author":  "LOWER(entry_author.name)",
		"updated": "content_entries.updated_at",
	}[field]
	if !ok {
		column = "content_entries.updated_at"
	}
	direction := " ASC"
	if !ok || strings.HasPrefix(filters.Sort, "-") {
		direction = " DESC"
	}
	order := column + direction
	if field == "author" {
		query = query.Joins("LEFT JOIN users entry_author ON entry_author.id = content_entries.author_id")
		order += " NULLS LAST"
	}
	var entries []models.ContentEntry
	if err := query.Order(order + ", content_entries.id" + direction).Limit(limit).Offset(offset).Find(&entries).Error; err != nil {
		return nil, 0, err
	}

	s.populateAuthorNames(entries)
	if err := s.populateTranslationSummaries(entries); err != nil {
		return nil, 0, err
	}

	return entries, total, nil
}

// populateAuthorNames resolves each entry's AuthorID to a display name in a
// single batched query and assigns it to the non-persisted AuthorName field.
// Entries without an author are left blank.
func (s *ContentService) populateAuthorNames(entries []models.ContentEntry) {
	if len(entries) == 0 {
		return
	}

	idSet := make(map[string]struct{})
	for _, entry := range entries {
		if entry.AuthorID != nil && *entry.AuthorID != "" {
			idSet[*entry.AuthorID] = struct{}{}
		}
	}
	if len(idSet) == 0 {
		return
	}

	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}

	var users []models.User
	if err := s.db.Model(&models.User{}).
		Select("id", "name").
		Where("id IN ?", ids).
		Find(&users).Error; err != nil {
		// Author name is best-effort metadata; never fail the listing for it.
		return
	}

	names := make(map[string]string, len(users))
	for _, user := range users {
		names[user.ID] = user.Name
	}

	for i := range entries {
		if entries[i].AuthorID != nil {
			entries[i].AuthorName = names[*entries[i].AuthorID]
		}
	}
}

func (s *ContentService) GetContentEntry(siteID string, typeKey string, entryID string) (*ContentEntryDetail, error) {
	contentType, err := s.GetContentType(siteID, typeKey)
	if err != nil {
		return nil, err
	}

	entryUUID, err := parseResourceID(entryID, "entry")
	if err != nil {
		return nil, err
	}

	var entry models.ContentEntry
	if err := s.db.
		Where("id = ? AND site_id = ? AND content_type_id = ?", entryUUID, siteID, contentType.ID).
		First(&entry).Error; err != nil {
		return nil, err
	}

	detail := &ContentEntryDetail{
		Entry:            entry,
		ContentType:      *contentType,
		TaxonomyBindings: contentType.Taxonomies,
	}
	if err := s.populateEntryTranslations(detail); err != nil {
		return nil, err
	}

	ids := make([]uuid.UUID, 0, 3)
	for _, id := range []*uuid.UUID{entry.DraftVersionID, entry.PublishedVersionID, entry.ScheduledVersionID} {
		if id != nil {
			ids = append(ids, *id)
		}
	}
	versions, err := s.getVersionsWithUser(ids)
	if err != nil {
		return nil, err
	}
	terms, err := s.getTaxonomyTermsForVersions(ids)
	if err != nil {
		return nil, err
	}
	for _, slot := range []struct {
		id         *uuid.UUID
		version    **models.ContentVersion
		taxonomies *map[string][]models.TaxonomyTerm
	}{
		{entry.DraftVersionID, &detail.DraftVersion, &detail.DraftTaxonomies},
		{entry.PublishedVersionID, &detail.PublishedVersion, &detail.PublishedTaxonomies},
		{entry.ScheduledVersionID, &detail.ScheduledVersion, &detail.ScheduledTaxonomies},
	} {
		if slot.id == nil {
			continue
		}
		version, ok := versions[*slot.id]
		if !ok {
			return nil, gorm.ErrRecordNotFound
		}
		*slot.version = &version
		*slot.taxonomies = terms[*slot.id]
		if *slot.taxonomies == nil {
			*slot.taxonomies = map[string][]models.TaxonomyTerm{}
		}
	}
	if detail.DraftVersion != nil && detail.DraftVersion.Author != nil {
		author := detail.DraftVersion.Author
		detail.Author = &AuthorOption{ID: author.ID, Name: author.Name, AvatarURL: author.AvatarURL}
	}

	return detail, nil
}

func (s *ContentService) CreateContentEntry(siteID string, typeKey string, userID string, input ContentEntryInput) (*ContentEntryDetail, error) {
	return s.saveContentEntry(siteID, typeKey, "", userID, input)
}

func (s *ContentService) UpdateContentEntry(siteID string, typeKey string, entryID string, userID string, input ContentEntryInput) (*ContentEntryDetail, error) {
	return s.saveContentEntry(siteID, typeKey, entryID, userID, input)
}

func (s *ContentService) saveContentEntry(siteID string, typeKey string, entryID string, userID string, input ContentEntryInput) (*ContentEntryDetail, error) {
	contentType, err := s.GetContentType(siteID, typeKey)
	if err != nil {
		return nil, err
	}

	schema, err := contentType.DecodeSchema()
	if err != nil {
		return nil, err
	}

	// After a rollback, existing entries can hold fields written by a newer
	// release. They are carried forward below instead of being validated as
	// input from this release.
	retainNewerFields := false
	if strings.TrimSpace(entryID) != "" {
		if retainNewerFields, err = database.DatabaseAheadOfRuntime(s.db); err != nil {
			return nil, err
		}
	}
	// A new entry takes each field's default for keys the caller left out.
	// Updates never do: a missing key there means the value was removed.
	sharedKeys := sharedFieldKeys(*contentType, schema)
	if strings.TrimSpace(entryID) == "" {
		input.Document = applyFieldDefaults(schema.Fields, input.Document)
		// A translation takes the shared values before validation, so a caller
		// may leave a required shared field out. They are applied again below
		// under the group lock.
		if strings.TrimSpace(input.TranslationOf) != "" && len(sharedKeys) > 0 {
			shared, err := s.translationSharedValues(siteID, contentType.ID, input.TranslationOf, sharedKeys)
			if err != nil {
				return nil, err
			}
			input.Document = applySharedValues(input.Document, shared, sharedKeys)
		}
	}
	validationDocument := input.Document
	if retainNewerFields {
		validationDocument = recognizedDocumentFields(input.Document, schema)
	}
	if err := s.validateDocument(siteID, schema, validationDocument); err != nil {
		return nil, err
	}

	requestedTerms := maps.Clone(input.TaxonomyTermIDs)
	maps.DeleteFunc(requestedTerms, func(_ string, ids []string) bool { return ids == nil })
	bindings := contentType.Taxonomies
	var unsent []models.ContentTypeTaxonomy
	if strings.TrimSpace(entryID) != "" {
		bindings, unsent = splitSentTaxonomies(bindings, requestedTerms)
	}
	assignments, err := s.normalizeTaxonomyAssignments(siteID, bindings, requestedTerms)
	if err != nil {
		return nil, err
	}

	locale := ""
	if strings.TrimSpace(entryID) == "" {
		if locale, err = s.resolveCreateLocale(siteID, *contentType, input); err != nil {
			return nil, err
		}
	}

	slug, err := s.resolveEntrySlug(siteID, *contentType, locale, entryID, input)
	if err != nil {
		return nil, err
	}

	workflow, err := s.getWorkflowForContentType(*contentType)
	if err != nil {
		return nil, err
	}

	initialStage := "draft"
	for _, stage := range workflow.Stages {
		if stage.IsInitial {
			initialStage = stage.Key
			break
		}
	}

	var entry models.ContentEntry
	err = s.db.Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		isCreate := strings.TrimSpace(entryID) == ""
		previousStage := ""
		// What the new version starts from: its creator as the author, and for
		// an update or a translation the details of the version it follows.
		details := versionDetails{AuthorID: valueconv.OptionalString(userID), ShowAuthor: true}

		var group *models.ContentTranslationGroup
		if isCreate {
			// Content type before translation group, the order a schema save
			// takes its locks in.
			if err := lockEntryStageTarget(tx, contentType.ID, workflow.ID, initialStage); err != nil {
				return err
			}
			groupID, joined, err := s.translationGroupForCreate(tx, siteID, *contentType, locale, input.TranslationOf, len(sharedKeys) > 0)
			if err != nil {
				return err
			}
			group = joined
			if group != nil {
				input.Document = applySharedValues(input.Document, group.SharedDocument, sharedKeys)
			}
			if strings.TrimSpace(input.TranslationOf) != "" {
				if details, err = translationDetails(tx, siteID, contentType.ID, input.TranslationOf); err != nil {
					return err
				}
			}
			if details, err = applyInputDetails(tx, siteID, details, input); err != nil {
				return err
			}
			entry = models.ContentEntry{
				SiteID:             siteID,
				ContentTypeID:      contentType.ID,
				LocaleCode:         locale,
				TranslationGroupID: groupID,
				Slug:               slug,
				DisplayTitle:       extractDisplayTitle(*contentType, input.Document),
				CurrentStageKey:    initialStage,
				AuthorID:           details.AuthorID,
				CreatedBy:          valueconv.OptionalString(userID),
				UpdatedBy:          valueconv.OptionalString(userID),
				CreatedAt:          now,
				UpdatedAt:          now,
			}

			if err := tx.Create(&entry).Error; err != nil {
				return contentEntryConflict(err, locale)
			}
		} else {
			entryUUID, parseErr := parseResourceID(entryID, "entry")
			if parseErr != nil {
				return parseErr
			}
			if len(sharedKeys) > 0 {
				// The group lock comes before the entry lock on every save, so
				// concurrent saves of two translations queue instead of
				// deadlocking on each other's rows during the shared sync.
				locked, err := lockTranslationGroupOfEntry(tx, siteID, contentType.ID, entryUUID)
				if err != nil {
					return err
				}
				group = locked
			}

			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("id = ? AND site_id = ? AND content_type_id = ?", entryUUID, siteID, contentType.ID).
				First(&entry).Error; err != nil {
				return err
			}
			previousStage = entry.CurrentStageKey

			if err := s.assertEntryEditableForSave(entry, workflow); err != nil {
				return err
			}

			if err := assertCurrentDraftVersion(tx, entry, input.BaseVersionID); err != nil {
				return err
			}
			details.AuthorID = entry.AuthorID
			if entry.DraftVersionID != nil {
				if details, err = loadVersionDetails(tx, *entry.DraftVersionID); err != nil {
					return err
				}
				if err := keepUnsentTerms(tx, siteID, *entry.DraftVersionID, unsent, assignments); err != nil {
					return err
				}
			}
			if details, err = applyInputDetails(tx, siteID, details, input); err != nil {
				return err
			}
			if retainNewerFields && entry.DraftVersionID != nil {
				var previous models.ContentVersion
				if err := tx.First(&previous, "id = ?", *entry.DraftVersionID).Error; err != nil {
					return err
				}
				input.Document, err = preserveUnrecognizedDocumentFields(previous.Document, input.Document, schema)
				if err != nil {
					return err
				}
			}

			entry.Slug = slug
			entry.DisplayTitle = extractDisplayTitle(*contentType, input.Document)
			entry.UpdatedBy = valueconv.OptionalString(userID)
			entry.UpdatedAt = now
		}

		version, err := s.createVersion(tx, &entry, *contentType, input.Document, assignments, details, userID, "save", entry.CurrentStageKey)
		if err != nil {
			return err
		}

		entry.DraftVersionID = &version.ID
		entry.DisplayTitle = extractDisplayTitle(*contentType, input.Document)
		entry.UpdatedBy = valueconv.OptionalString(userID)
		entry.UpdatedAt = now

		if err := tx.Save(&entry).Error; err != nil {
			return contentEntryConflict(err, entry.LocaleCode)
		}

		if group != nil {
			if err := s.syncSharedFields(tx, *contentType, workflow, entry, input.Document, sharedKeys, userID); err != nil {
				return err
			}
		}

		eventType := webhooksvc.EventContentUpdated
		if isCreate {
			eventType = webhooksvc.EventContentCreated
		}
		return s.recordEntryEvents(tx, entry, *contentType, version, previousStage, eventType)
	})
	if err != nil {
		return nil, err
	}

	return s.GetContentEntry(siteID, typeKey, entry.ID.String())
}

// contentEntryConflict turns a unique violation from a concurrent save into
// the conflict it stands for, and returns any other error unchanged.
func contentEntryConflict(err error, locale string) error {
	switch database.UniqueViolationConstraint(err) {
	case "":
		return err
	case "idx_content_entries_group_locale":
		return apperror.WithCode(apperror.KindConflict, ErrCodeTranslationExists, "this content already has a translation in "+locale)
	default:
		return apperror.Conflictf("another entry just took this slug; save again")
	}
}

func (s *ContentService) resolveEntrySlug(siteID string, contentType models.ContentType, locale string, entryID string, input ContentEntryInput) (string, error) {
	scope := contentSlugScope{SiteID: siteID, ContentTypeID: contentType.ID, LocaleCode: locale}
	switch {
	case strings.TrimSpace(entryID) != "":
		entryUUID, err := parseResourceID(entryID, "entry")
		if err != nil {
			return "", err
		}
		var entry models.ContentEntry
		if err := s.db.Select("id", "site_id", "content_type_id", "locale_code", "translation_group_id", "slug").
			Where("id = ? AND site_id = ? AND content_type_id = ?", entryUUID, siteID, contentType.ID).
			First(&entry).Error; err != nil {
			return "", err
		}
		if input.Slug == nil {
			return entry.Slug, nil
		}
		scope = slugScopeOf(entry)
	case strings.TrimSpace(input.TranslationOf) != "":
		source, err := findTranslationSource(s.db, siteID, contentType.ID, input.TranslationOf)
		if err != nil {
			return "", err
		}
		scope.TranslationGroupID = source.TranslationGroupID
	}

	slug := ""
	if input.Slug != nil {
		slug = SanitizeSlug(strings.TrimSpace(*input.Slug))
	}
	if slug == "" {
		rawValue, ok := input.Document[contentType.SlugField]
		if !ok {
			rawValue = input.Document[contentType.TitleField]
		}

		if rawString, ok := rawValue.(string); ok && strings.TrimSpace(rawString) != "" {
			slug = SanitizeSlug(rawString)
		}
	}
	if slug == "" {
		slug = SanitizeSlug(contentType.Name)
	}
	return generateUniqueContentEntrySlug(s.db, slug, scope)
}

func extractDisplayTitle(contentType models.ContentType, document models.JSONMap) string {
	// A single type holds one entry, so the type's own name says what it is.
	if contentType.IsSingle {
		return contentType.Name
	}
	candidates := []string{contentType.TitleField, contentType.SlugField}
	for _, key := range candidates {
		rawValue, ok := document[key]
		if !ok {
			continue
		}
		if title, ok := rawValue.(string); ok && strings.TrimSpace(title) != "" {
			return strings.TrimSpace(title)
		}
	}

	return "Untitled"
}
