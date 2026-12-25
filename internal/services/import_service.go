package services

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
	securityemail "github.com/walnut-cms/walnutcms/internal/security/email"
	"github.com/walnut-cms/walnutcms/internal/valueconv"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ImportService performs idempotent bulk imports from external platforms
// (WordPress, Ghost) into the content platform. Every imported record is
// tracked in import_refs by its external id, so re-running an import updates
// or skips instead of duplicating.
//
// Entries are written directly (not via TransitionContentEntry) because
// migrated content must keep its historical published_at; the normal publish
// transition stamps time.Now().
type ImportService struct {
	db      *gorm.DB
	content *ContentService
}

func NewImportService(db *gorm.DB) *ImportService {
	return &ImportService{db: db, content: NewContentService(db)}
}

const importTransitionKind = "import"

const (
	ImportActionCreated   = "created"
	ImportActionUpdated   = "updated"
	ImportActionUnchanged = "unchanged"
	ImportActionAdopted   = "adopted" // matched a pre-existing record by slug
	ImportActionFailed    = "failed"
)

type ImportTermInput struct {
	ExternalID       string `json:"external_id"`
	Name             string `json:"name"`
	Slug             string `json:"slug"`
	Description      string `json:"description"`
	ParentExternalID string `json:"parent_external_id,omitempty"`
}

type ImportTermResult struct {
	ExternalID string `json:"external_id"`
	TermID     string `json:"term_id,omitempty"`
	Action     string `json:"action"`
	Error      string `json:"error,omitempty"`
}

type ImportEntryInput struct {
	ExternalID              string              `json:"external_id"`
	Slug                    string              `json:"slug"`
	Title                   string              `json:"title"`
	Document                models.JSONMap      `json:"document"`
	TaxonomyTermExternalIDs map[string][]string `json:"taxonomy_term_external_ids,omitempty"`
	Status                  string              `json:"status"`
	PublishedAt             *time.Time          `json:"published_at,omitempty"`
	ScheduledAt             *time.Time          `json:"scheduled_at,omitempty"`
	AuthorEmail             string              `json:"author_email,omitempty"`
	// FallbackAuthorEmail is tried when AuthorEmail does not resolve to a
	// user with access to the site, before falling back to the import actor.
	FallbackAuthorEmail string `json:"fallback_author_email,omitempty"`
	// Locale is the site locale of a new entry. Empty means the site default.
	// A re-import keeps the locale the entry already has.
	Locale string `json:"locale,omitempty"`
}

type ImportEntryResult struct {
	ExternalID string   `json:"external_id"`
	EntryID    string   `json:"entry_id,omitempty"`
	Slug       string   `json:"slug,omitempty"`
	Action     string   `json:"action"`
	Error      string   `json:"error,omitempty"`
	Warnings   []string `json:"warnings,omitempty"`
}

var ErrImportWorkflowIncompatible = apperror.Invalid("content type workflow is missing the draft, scheduled, or published stages required for import")

func getImportRef(tx *gorm.DB, siteID, source, kind, externalID string) (*models.ImportRef, error) {
	var ref models.ImportRef
	err := tx.Where("site_id = ? AND source = ? AND kind = ? AND external_id = ?", siteID, source, kind, externalID).First(&ref).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ref, nil
}

func putImportRef(tx *gorm.DB, siteID, source, kind, externalID, internalID, checksum string) error {
	ref := models.ImportRef{
		SiteID:     siteID,
		Source:     source,
		Kind:       kind,
		ExternalID: externalID,
		InternalID: internalID,
		Checksum:   checksum,
		UpdatedAt:  time.Now(),
	}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "site_id"}, {Name: "source"}, {Name: "kind"}, {Name: "external_id"},
		},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"internal_id": internalID,
			"checksum":    checksum,
			"updated_at":  time.Now(),
		}),
	}).Create(&ref).Error
}

// LookupImportRef returns the internal id previously recorded for an external
// id, or "" when none exists.
func (s *ImportService) LookupImportRef(siteID, source, kind, externalID string) (internalID string, checksum string, err error) {
	ref, err := getImportRef(s.db, siteID, source, kind, externalID)
	if err != nil || ref == nil {
		return "", "", err
	}
	return ref.InternalID, ref.Checksum, nil
}

// RecordImportRef stores a mapping directly (used by the asset import path,
// where the upload itself happens in the handler).
func (s *ImportService) RecordImportRef(siteID, source, kind, externalID, internalID, checksum string) error {
	return putImportRef(s.db, siteID, source, kind, externalID, internalID, checksum)
}

type ImportRefPage struct {
	Refs       []models.ImportRef `json:"refs"`
	NextCursor string             `json:"next_cursor,omitempty"`
}

// ListImportRefs pages through the ledger ordered by external_id so a sidecar
// can reconcile after losing its local state.
func (s *ImportService) ListImportRefs(siteID, source, kind, cursor string, limit int) (*ImportRefPage, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}

	query := s.db.Where("site_id = ? AND source = ?", siteID, source)
	if kind != "" {
		query = query.Where("kind = ?", kind)
	}
	if cursor != "" {
		query = query.Where("external_id > ?", cursor)
	}

	var refs []models.ImportRef
	if err := query.Order("external_id ASC").Limit(limit + 1).Find(&refs).Error; err != nil {
		return nil, err
	}

	page := &ImportRefPage{Refs: refs}
	if len(refs) > limit {
		page.Refs = refs[:limit]
		page.NextCursor = refs[limit-1].ExternalID
	}
	return page, nil
}

// UpsertTerms imports taxonomy terms idempotently. Parents are wired in a
// second pass so inputs may reference parents in any order. Terms that
// already exist in the taxonomy with the same slug are adopted (mapped to the
// external id) rather than duplicated.
func (s *ImportService) UpsertTerms(siteID, source, taxonomyKey string, inputs []ImportTermInput) ([]ImportTermResult, error) {
	var taxonomy models.TaxonomyDefinition
	if err := s.db.Where("site_id = ? AND key = ?", siteID, taxonomyKey).First(&taxonomy).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperror.Invalidf("taxonomy %s not found", taxonomyKey)
		}
		return nil, err
	}

	results := make([]ImportTermResult, 0, len(inputs))
	resultIndex := make(map[string]int, len(inputs))

	hierarchical := taxonomy.Mode == string(models.TaxonomyModeHierarchical)
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if hierarchical {
			if err := lockTaxonomyTermTree(tx, taxonomy.ID); err != nil {
				return err
			}
		}

		// Pass 1: ensure every term exists, parents left untouched.
		for _, input := range inputs {
			result := ImportTermResult{ExternalID: input.ExternalID}

			if strings.TrimSpace(input.ExternalID) == "" || strings.TrimSpace(input.Name) == "" {
				result.Action = ImportActionFailed
				result.Error = "external_id and name are required"
				resultIndex[input.ExternalID] = len(results)
				results = append(results, result)
				continue
			}

			slug := SanitizeSlug(strings.TrimSpace(input.Slug))
			if slug == "" {
				slug = SanitizeSlug(input.Name)
			}
			if slug == "" {
				slug = "term"
			}

			action, termID, err := s.upsertTerm(tx, &taxonomy, source, input, slug)
			if err != nil {
				result.Action = ImportActionFailed
				result.Error = err.Error()
			} else {
				result.Action = action
				result.TermID = termID
			}

			resultIndex[input.ExternalID] = len(results)
			results = append(results, result)
		}

		// Pass 2: wire parents now that all terms have refs.
		if !hierarchical {
			return nil
		}
		return wireImportedTermParents(tx, &taxonomy, source, inputs, results, resultIndex)
	})
	if err != nil {
		return nil, err
	}

	return results, nil
}

type importedTermParent struct {
	termID    uuid.UUID
	parentID  uuid.UUID
	resultIdx int
	parentRef string
}

// wireImportedTermParents applies every requested parent of one import batch
// as a whole. The moves are checked against the tree they produce together,
// not one at a time against the tree before the batch, so a valid batch never
// depends on input order. When moves do close a loop, the move that comes
// last in the input is rejected and that term keeps its current parent.
// The caller holds lockTaxonomyTermTree.
func wireImportedTermParents(tx *gorm.DB, taxonomy *models.TaxonomyDefinition, source string, inputs []ImportTermInput, results []ImportTermResult, resultIndex map[string]int) error {
	proposals := make([]importedTermParent, 0, len(inputs))
	for _, input := range inputs {
		parentExternalID := strings.TrimSpace(input.ParentExternalID)
		if parentExternalID == "" {
			continue
		}
		idx, ok := resultIndex[input.ExternalID]
		if !ok || results[idx].Action == ImportActionFailed {
			continue
		}

		parentRef, err := getImportRef(tx, taxonomy.SiteID, source, models.ImportRefKindTerm, input.ParentExternalID)
		if err != nil {
			return err
		}
		if parentRef == nil {
			results[idx].Error = fmt.Sprintf("parent term %s not imported; left unparented", input.ParentExternalID)
			continue
		}
		termUUID, err := uuid.Parse(results[idx].TermID)
		if err != nil {
			return err
		}
		parentUUID, err := uuid.Parse(parentRef.InternalID)
		if err != nil {
			return err
		}
		proposals = append(proposals, importedTermParent{
			termID: termUUID, parentID: parentUUID, resultIdx: idx, parentRef: input.ParentExternalID,
		})
	}
	if len(proposals) == 0 {
		return nil
	}

	var rows []struct {
		ID       uuid.UUID
		ParentID *uuid.UUID
	}
	if err := tx.Model(&models.TaxonomyTerm{}).
		Select("id", "parent_id").
		Where("taxonomy_definition_id = ?", taxonomy.ID).
		Scan(&rows).Error; err != nil {
		return err
	}
	// uuid.Nil stands for a root term.
	current := make(map[uuid.UUID]uuid.UUID, len(rows))
	for _, row := range rows {
		parent := uuid.Nil
		if row.ParentID != nil {
			parent = *row.ParentID
		}
		current[row.ID] = parent
	}

	proposed := maps.Clone(current)
	// accepted maps a term to the proposal that sets its parent. A term listed
	// twice takes its last proposal.
	accepted := make(map[uuid.UUID]int, len(proposals))
	for index, proposal := range proposals {
		if _, ok := current[proposal.parentID]; !ok {
			results[proposal.resultIdx].Error = fmt.Sprintf("parent term %s is not in this taxonomy; left unparented", proposal.parentRef)
			continue
		}
		proposed[proposal.termID] = proposal.parentID
		accepted[proposal.termID] = index
	}

	// The moved terms in input order, each once.
	starts := make([]uuid.UUID, 0, len(accepted))
	for index, proposal := range proposals {
		if acceptedIndex, ok := accepted[proposal.termID]; ok && acceptedIndex == index {
			starts = append(starts, proposal.termID)
		}
	}
	for {
		cycle := findProposedTermCycle(proposed, starts, accepted)
		if cycle == nil {
			break
		}
		rejected := -1
		for _, termID := range cycle {
			if index, ok := accepted[termID]; ok && index > rejected {
				rejected = index
			}
		}
		proposal := proposals[rejected]
		proposed[proposal.termID] = current[proposal.termID]
		delete(accepted, proposal.termID)
		results[proposal.resultIdx].Error = fmt.Sprintf("parent term %s would create a loop; kept the current parent", proposal.parentRef)
	}

	for _, termID := range starts {
		if _, ok := accepted[termID]; !ok || proposed[termID] == current[termID] {
			continue
		}
		if err := tx.Model(&models.TaxonomyTerm{}).
			Where("id = ? AND taxonomy_definition_id = ?", termID, taxonomy.ID).
			Update("parent_id", proposed[termID]).Error; err != nil {
			return err
		}
	}
	return nil
}

// findProposedTermCycle returns a loop in parents that passes through at
// least one accepted move, or nil. Every new loop must pass through a moved
// term, so walking up from each moved term finds all of them. A loop made only
// of existing links predates the import and is left alone. The walk visits
// each term at most once.
func findProposedTermCycle(parents map[uuid.UUID]uuid.UUID, starts []uuid.UUID, accepted map[uuid.UUID]int) []uuid.UUID {
	const (
		unvisited = iota
		onPath
		finished
	)
	state := make(map[uuid.UUID]uint8, len(parents))
	for _, start := range starts {
		var path []uuid.UUID
		node := start
		for node != uuid.Nil && state[node] == unvisited {
			state[node] = onPath
			path = append(path, node)
			next, ok := parents[node]
			if !ok {
				node = uuid.Nil
				break
			}
			node = next
		}
		if node != uuid.Nil && state[node] == onPath {
			cycle := path[slices.Index(path, node):]
			for _, termID := range cycle {
				if _, ok := accepted[termID]; ok {
					return cycle
				}
			}
		}
		for _, termID := range path {
			state[termID] = finished
		}
	}
	return nil
}

func (s *ImportService) upsertTerm(tx *gorm.DB, taxonomy *models.TaxonomyDefinition, source string, input ImportTermInput, slug string) (action string, termID string, err error) {
	ref, err := getImportRef(tx, taxonomy.SiteID, source, models.ImportRefKindTerm, input.ExternalID)
	if err != nil {
		return "", "", err
	}

	name := strings.TrimSpace(input.Name)
	description := strings.TrimSpace(input.Description)

	if ref != nil {
		var term models.TaxonomyTerm
		err := tx.Where("id = ? AND taxonomy_definition_id = ?", ref.InternalID, taxonomy.ID).First(&term).Error
		if err == nil {
			// An empty incoming description never clobbers an existing one
			// (relevant for terms adopted from pre-existing site data).
			descriptionChanged := description != "" && term.Description != description
			if term.Name == name && !descriptionChanged {
				return ImportActionUnchanged, term.ID.String(), nil
			}
			updates := map[string]interface{}{
				"name":       name,
				"updated_at": time.Now(),
			}
			if descriptionChanged {
				updates["description"] = description
			}
			if err := tx.Model(&term).Updates(updates).Error; err != nil {
				return "", "", err
			}
			return ImportActionUpdated, term.ID.String(), nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return "", "", err
		}
		// Ref points at a deleted term; fall through and recreate.
	}

	// Adopt an existing term with the same slug instead of duplicating.
	var existing models.TaxonomyTerm
	err = tx.Where("taxonomy_definition_id = ? AND slug = ?", taxonomy.ID, slug).First(&existing).Error
	if err == nil {
		if err := putImportRef(tx, taxonomy.SiteID, source, models.ImportRefKindTerm, input.ExternalID, existing.ID.String(), ""); err != nil {
			return "", "", err
		}
		return ImportActionAdopted, existing.ID.String(), nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", "", err
	}

	term := models.TaxonomyTerm{
		SiteID:               taxonomy.SiteID,
		TaxonomyDefinitionID: taxonomy.ID,
		Name:                 name,
		Slug:                 slug,
		Description:          description,
		CreatedAt:            time.Now(),
		UpdatedAt:            time.Now(),
	}
	if err := tx.Create(&term).Error; err != nil {
		return "", "", err
	}
	if err := putImportRef(tx, taxonomy.SiteID, source, models.ImportRefKindTerm, input.ExternalID, term.ID.String(), ""); err != nil {
		return "", "", err
	}
	return ImportActionCreated, term.ID.String(), nil
}

// UpsertEntries imports content entries idempotently. actorUserID (the admin
// who paired the sidecar) is the fallback author and the recorded actor on
// versions. Each entry runs in its own transaction so one failure does not
// abort the batch.
func (s *ImportService) UpsertEntries(siteID, typeKey, source, actorUserID string, inputs []ImportEntryInput) ([]ImportEntryResult, error) {
	// created_by columns are UUIDs; an empty actor would produce invalid rows.
	if strings.TrimSpace(actorUserID) == "" {
		return nil, apperror.Invalid("actor user id is required for imports")
	}

	contentType, err := s.content.GetContentType(siteID, typeKey)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperror.Invalidf("content type %s not found", typeKey)
		}
		return nil, err
	}

	workflow, err := s.content.getWorkflowForContentType(*contentType)
	if err != nil {
		return nil, err
	}
	stageKeys := make(map[string]bool, len(workflow.Stages))
	for _, stage := range workflow.Stages {
		stageKeys[stage.Key] = true
	}
	if !stageKeys["draft"] || !stageKeys["scheduled"] || !stageKeys["published"] {
		return nil, ErrImportWorkflowIncompatible
	}

	schema, err := contentType.DecodeSchema()
	if err != nil {
		return nil, err
	}

	results := make([]ImportEntryResult, 0, len(inputs))
	for _, input := range inputs {
		results = append(results, s.upsertEntry(siteID, source, actorUserID, contentType, workflow, schema, input))
	}

	return results, nil
}

func (s *ImportService) upsertEntry(siteID, source, actorUserID string, contentType *models.ContentType, workflow *models.WorkflowDefinition, schema models.ContentSchema, input ImportEntryInput) ImportEntryResult {
	result := ImportEntryResult{ExternalID: input.ExternalID}
	fail := func(err error) ImportEntryResult {
		result.Action = ImportActionFailed
		result.Error = err.Error()
		return result
	}

	if strings.TrimSpace(input.ExternalID) == "" {
		return fail(apperror.Invalid("external_id is required"))
	}

	switch input.Status {
	case "draft", "published":
	case "scheduled":
		if input.ScheduledAt == nil {
			return fail(apperror.Invalid("scheduled_at is required for scheduled entries"))
		}
	default:
		return fail(apperror.Invalidf("invalid status %q (want draft, scheduled, or published)", input.Status))
	}

	if err := s.content.validateDocument(siteID, schema, input.Document); err != nil {
		return fail(err)
	}

	locale, err := resolveNewEntryLocale(s.db, siteID, *contentType, input.Locale)
	if err != nil {
		return fail(err)
	}

	// Resolve external taxonomy term ids to internal ids. Missing terms are
	// warnings, not failures: content beats taxonomy completeness.
	requested := make(map[string][]string, len(input.TaxonomyTermExternalIDs))
	for taxonomyKey, externalIDs := range input.TaxonomyTermExternalIDs {
		ids := make([]string, 0, len(externalIDs))
		for _, externalID := range externalIDs {
			ref, err := getImportRef(s.db, siteID, source, models.ImportRefKindTerm, externalID)
			if err != nil {
				return fail(err)
			}
			if ref == nil {
				result.Warnings = append(result.Warnings, fmt.Sprintf("term %s not imported; skipped", externalID))
				continue
			}
			ids = append(ids, ref.InternalID)
		}
		requested[taxonomyKey] = ids
	}

	assignments, err := s.content.normalizeTaxonomyAssignments(siteID, contentType.Taxonomies, requested)
	if err != nil {
		return fail(err)
	}

	authorID, authorResolved, authorWarnings := s.resolveImportAuthor(siteID, actorUserID, input)
	result.Warnings = append(result.Warnings, authorWarnings...)

	checksum := entryChecksum(input, assignments)
	sharedKeys := sharedFieldKeys(*contentType, schema)

	ref, err := getImportRef(s.db, siteID, source, models.ImportRefKindEntry, input.ExternalID)
	if err != nil {
		return fail(err)
	}

	if ref != nil && ref.Checksum == checksum {
		var exists int64
		if err := s.db.Model(&models.ContentEntry{}).Where("id = ? AND site_id = ?", ref.InternalID, siteID).Count(&exists).Error; err != nil {
			return fail(err)
		}
		if exists > 0 {
			result.Action = ImportActionUnchanged
			result.EntryID = ref.InternalID
			return result
		}
		ref = nil // entry was deleted; recreate
	}

	err = s.db.Transaction(func(tx *gorm.DB) error {
		// The workflow was checked once before the batch. Recheck the target
		// stage under the workflow lock, since an edit between entries may have
		// removed it.
		if err := lockEntryStageTarget(tx, contentType.ID, workflow.ID, input.Status); err != nil {
			return err
		}
		now := time.Now()
		var entry models.ContentEntry
		isCreate := true

		if ref != nil {
			err := tx.Where("id = ? AND site_id = ? AND content_type_id = ?", ref.InternalID, siteID, contentType.ID).First(&entry).Error
			if err == nil {
				isCreate = false
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}

		scope := contentSlugScope{SiteID: siteID, ContentTypeID: contentType.ID, LocaleCode: locale}
		if !isCreate {
			scope = slugScopeOf(entry)
			// Saves lock the group before its entries; an import that writes
			// shared fields does the same.
			if len(sharedKeys) > 0 {
				if _, err := lockTranslationGroup(tx, entry.TranslationGroupID); err != nil {
					return err
				}
			}
		}
		slug, err := s.resolveImportSlug(tx, scope, input)
		if err != nil {
			return err
		}

		if isCreate {
			createdAt := now
			if input.PublishedAt != nil {
				createdAt = *input.PublishedAt
			}
			groupID, err := createTranslationGroup(tx, siteID, contentType.ID)
			if err != nil {
				return err
			}
			entry = models.ContentEntry{
				SiteID:             siteID,
				ContentTypeID:      contentType.ID,
				LocaleCode:         locale,
				TranslationGroupID: groupID,
				Slug:               slug,
				DisplayTitle:       strings.TrimSpace(input.Title),
				CurrentStageKey:    "draft",
				CreatedBy:          valueconv.OptionalString(actorUserID),
				UpdatedBy:          valueconv.OptionalString(actorUserID),
				CreatedAt:          createdAt,
				UpdatedAt:          now,
			}
			if err := tx.Create(&entry).Error; err != nil {
				return err
			}
		}

		details := versionDetails{AuthorID: valueconv.OptionalString(authorID), ShowAuthor: true}
		if !isCreate {
			// A re-import with a corrected author mapping fixes the author of an
			// entry it already created. Only an author named by the source (or
			// its fallback) replaces it; the import actor never overwrites one.
			if !authorResolved {
				details.AuthorID = entry.AuthorID
			}
			if entry.DraftVersionID != nil {
				previous, err := loadVersionDetails(tx, *entry.DraftVersionID)
				if err != nil {
					return err
				}
				details.ShowAuthor = previous.ShowAuthor
			}
		}
		if input.Status == "published" {
			details.PublishedAt = input.PublishedAt // historical date, not now
		}
		version, err := s.content.createVersion(tx, &entry, *contentType, input.Document, assignments, details, actorUserID, importTransitionKind, input.Status)
		if err != nil {
			return err
		}

		entry.Slug = slug
		entry.DisplayTitle = strings.TrimSpace(input.Title)
		if entry.DisplayTitle == "" {
			entry.DisplayTitle = extractDisplayTitle(*contentType, input.Document)
		}
		entry.CurrentStageKey = input.Status
		entry.DraftVersionID = &version.ID
		entry.UpdatedBy = valueconv.OptionalString(actorUserID)
		entry.UpdatedAt = now

		if input.Status == "published" {
			if err := goLive(tx, &entry, *version, now); err != nil {
				return err
			}
		} else {
			if err := retirePublishedSlug(tx, entry, nil, now); err != nil {
				return err
			}
			entry.PublishedVersionID = nil
			entry.PublishedSlug = nil
			entry.PublishedAt = nil
			entry.LastPublishedAt = nil
			entry.ScheduledVersionID = nil
			entry.ScheduledAt = nil
			if input.Status == "scheduled" {
				entry.ScheduledVersionID = &version.ID
				entry.ScheduledAt = input.ScheduledAt
			}
		}

		if err := tx.Save(&entry).Error; err != nil {
			return err
		}
		// Like a save in the editor, the imported shared fields become every
		// translation's. An archived entry's do not reach live translations.
		if len(sharedKeys) > 0 && !entry.IsArchived {
			if err := s.content.syncSharedFields(tx, *contentType, workflow, entry, input.Document, sharedKeys, actorUserID); err != nil {
				return err
			}
		}

		if err := putImportRef(tx, siteID, source, models.ImportRefKindEntry, input.ExternalID, entry.ID.String(), checksum); err != nil {
			return err
		}

		result.EntryID = entry.ID.String()
		result.Slug = slug
		if isCreate {
			result.Action = ImportActionCreated
		} else {
			result.Action = ImportActionUpdated
		}
		return nil
	})
	if err != nil {
		return fail(err)
	}

	return result
}

// resolveImportSlug sanitizes the requested slug (falling back to the title)
// and suffixes it when it collides with another entry of the same type.
func (s *ImportService) resolveImportSlug(tx *gorm.DB, scope contentSlugScope, input ImportEntryInput) (string, error) {
	slug := SanitizeSlug(strings.TrimSpace(input.Slug))
	if slug == "" {
		slug = SanitizeSlug(input.Title)
	}
	if slug == "" {
		slug = "entry"
	}

	base := slug
	for attempt := 0; attempt < 100; attempt++ {
		if attempt > 0 {
			slug = fmt.Sprintf("%s-%d", base, attempt+1)
		}

		exists, err := contentEntrySlugExists(tx, scope, slug)
		if err != nil {
			return "", err
		}
		if !exists {
			return slug, nil
		}
	}

	for {
		slug = fmt.Sprintf("%s-%s", base, uuid.New().String()[:8])
		exists, err := contentEntrySlugExists(tx, scope, slug)
		if err != nil {
			return "", err
		}
		if !exists {
			return slug, nil
		}
	}
}

// resolveImportAuthor picks the entry author: the source author's email, then
// the fallback email, then the import actor. resolved reports whether an
// email (rather than the actor) supplied the author.
func (s *ImportService) resolveImportAuthor(siteID, actorUserID string, input ImportEntryInput) (authorID string, resolved bool, warnings []string) {
	primary := strings.TrimSpace(input.AuthorEmail)
	fallback := strings.TrimSpace(input.FallbackAuthorEmail)
	if primary != "" {
		if id := s.resolveAuthor(siteID, primary); id != "" {
			return id, true, nil
		}
	}
	if fallback != "" && !strings.EqualFold(fallback, primary) {
		if id := s.resolveAuthor(siteID, fallback); id != "" {
			if primary != "" {
				warnings = append(warnings, fmt.Sprintf("author %s is not an active user with access to this site; used default author %s", primary, fallback))
			}
			return id, true, warnings
		}
		warnings = append(warnings, fmt.Sprintf("default author %s is not an active user with access to this site", fallback))
	}
	if primary != "" {
		warnings = append(warnings, fmt.Sprintf("author %s is not an active user with access to this site; credited to the importing admin", primary))
	}
	return actorUserID, false, warnings
}

// resolveAuthor maps an email to the id of a user who may be an author on the
// site, by the rule the editor uses.
func (s *ImportService) resolveAuthor(siteID, email string) string {
	normalized, err := securityemail.Normalize(email)
	if err != nil {
		return ""
	}
	var user models.User
	if err := s.db.Select("id").Scopes(assignableAuthors(siteID)).
		Where("email = ?", normalized).First(&user).Error; err != nil {
		return ""
	}
	return user.ID
}

// entryChecksum produces a deterministic content hash so re-runs can detect
// unchanged entries without comparing documents field by field.
func entryChecksum(input ImportEntryInput, assignments map[string][]string) string {
	taxonomyKeys := make([]string, 0, len(assignments))
	for key := range assignments {
		taxonomyKeys = append(taxonomyKeys, key)
	}
	sort.Strings(taxonomyKeys)

	canonical := struct {
		Slug        string              `json:"slug"`
		Title       string              `json:"title"`
		Document    models.JSONMap      `json:"document"`
		Status      string              `json:"status"`
		PublishedAt *time.Time          `json:"published_at"`
		ScheduledAt *time.Time          `json:"scheduled_at"`
		AuthorEmail string              `json:"author_email"`
		Fallback    string              `json:"fallback_author_email"`
		Taxonomies  map[string][]string `json:"taxonomies"`
	}{
		Slug:        input.Slug,
		Title:       input.Title,
		Document:    input.Document,
		Status:      input.Status,
		PublishedAt: input.PublishedAt,
		ScheduledAt: input.ScheduledAt,
		AuthorEmail: input.AuthorEmail,
		Fallback:    input.FallbackAuthorEmail,
		Taxonomies:  assignments,
	}

	payload, err := json.Marshal(canonical)
	if err != nil {
		return ""
	}
	hash := sha256.Sum256(payload)
	return hex.EncodeToString(hash[:])
}
