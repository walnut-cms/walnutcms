package services

import (
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pagination"
)

type TaxonomyInput struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Mode        string `json:"mode"`
	IsSystem    bool   `json:"is_system"`
}

type TaxonomyTermInput struct {
	Name        string  `json:"name"`
	Slug        string  `json:"slug"`
	Description string  `json:"description"`
	ParentID    *string `json:"parent_id"`
}

func (s *ContentService) ListTaxonomies(siteID string) ([]models.TaxonomyDefinition, error) {
	var taxonomies []models.TaxonomyDefinition
	if err := s.db.
		Where("site_id = ?", siteID).
		Order("is_system DESC, name ASC").
		Find(&taxonomies).Error; err != nil {
		return nil, err
	}

	return taxonomies, nil
}

func (s *ContentService) GetTaxonomy(siteID string, taxonomyKey string) (*models.TaxonomyDefinition, error) {
	var taxonomy models.TaxonomyDefinition
	if err := s.db.Where("site_id = ? AND key = ?", siteID, taxonomyKey).First(&taxonomy).Error; err != nil {
		return nil, err
	}
	return &taxonomy, nil
}

func (s *ContentService) CreateOrUpdateTaxonomy(siteID string, input TaxonomyInput) (*models.TaxonomyDefinition, error) {
	return s.createOrUpdateTaxonomy(siteID, input, false)
}

func (s *ContentService) createOrUpdateTaxonomy(siteID string, input TaxonomyInput, allowSystem bool) (*models.TaxonomyDefinition, error) {
	if !contentKeyPattern.MatchString(strings.TrimSpace(input.Key)) {
		return nil, apperror.Invalid("taxonomy key must use lowercase letters, numbers, and underscores")
	}
	if strings.TrimSpace(input.Name) == "" {
		return nil, apperror.Invalid("taxonomy name is required")
	}
	if input.Mode != string(models.TaxonomyModeFlat) && input.Mode != string(models.TaxonomyModeHierarchical) {
		return nil, apperror.Invalid("taxonomy mode must be flat or hierarchical")
	}

	var existingTaxonomies []models.TaxonomyDefinition
	err := s.db.Where("site_id = ? AND key = ?", siteID, input.Key).Limit(1).Find(&existingTaxonomies).Error
	if err != nil {
		return nil, err
	}

	isCreate := len(existingTaxonomies) == 0
	var taxonomy models.TaxonomyDefinition
	if isCreate {
		taxonomy = models.TaxonomyDefinition{
			SiteID:   siteID,
			Key:      input.Key,
			IsSystem: allowSystem && input.IsSystem,
		}
	} else {
		taxonomy = existingTaxonomies[0]
	}

	taxonomy.Name = strings.TrimSpace(input.Name)
	taxonomy.Description = strings.TrimSpace(input.Description)
	taxonomy.Mode = input.Mode
	taxonomy.UpdatedAt = time.Now()

	if isCreate {
		if err := s.db.Create(&taxonomy).Error; err != nil {
			return nil, err
		}
	} else {
		if err := s.db.Save(&taxonomy).Error; err != nil {
			return nil, err
		}
	}

	return &taxonomy, nil
}

func (s *ContentService) DeleteTaxonomy(siteID string, taxonomyKey string) error {
	taxonomy, err := s.GetTaxonomy(siteID, taxonomyKey)
	if err != nil {
		return err
	}
	if taxonomy.IsSystem {
		return apperror.Invalid("system taxonomies cannot be deleted")
	}
	return s.db.Delete(taxonomy).Error
}

// TaxonomyTermFilters selects one page of a taxonomy's terms. IDs limits the
// page to those terms, which is how a caller names terms it only has IDs for.
type TaxonomyTermFilters struct {
	Search string
	IDs    []string
	Limit  int
	Offset int
}

// ListTerms returns every term of a taxonomy. Use ListTermsPage for anything
// that renders them: an imported taxonomy can hold thousands.
func (s *ContentService) ListTerms(siteID string, taxonomyKey string) ([]models.TaxonomyTerm, error) {
	query, err := s.taxonomyTermsQuery(siteID, taxonomyKey)
	if err != nil {
		return nil, err
	}

	var terms []models.TaxonomyTerm
	if err := query.Order("name ASC, id ASC").Find(&terms).Error; err != nil {
		return nil, err
	}
	return terms, nil
}

// ListTermsPage returns one page of a taxonomy's terms and how many match.
func (s *ContentService) ListTermsPage(siteID string, taxonomyKey string, filters TaxonomyTermFilters) ([]models.TaxonomyTerm, int64, error) {
	query, err := s.taxonomyTermsQuery(siteID, taxonomyKey)
	if err != nil {
		return nil, 0, err
	}

	if len(filters.IDs) > 0 {
		ids := make([]uuid.UUID, 0, len(filters.IDs))
		for _, rawID := range filters.IDs {
			id, err := parseResourceID(rawID, "term")
			if err != nil {
				return nil, 0, err
			}
			ids = append(ids, id)
		}
		query = query.Where("id IN ?", ids)
	}
	if search := strings.TrimSpace(filters.Search); search != "" {
		like := "%" + search + "%"
		query = query.Where("name ILIKE ? OR slug ILIKE ?", like, like)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	limit, offset := pagination.Normalize(filters.Limit, filters.Offset, pagination.DefaultLimit, pagination.MaxLimit)
	terms := make([]models.TaxonomyTerm, 0, limit)
	// The id breaks ties between equal names, so pages never repeat a term.
	if err := query.Order("name ASC, id ASC").Limit(limit).Offset(offset).Find(&terms).Error; err != nil {
		return nil, 0, err
	}
	return terms, total, nil
}

func (s *ContentService) taxonomyTermsQuery(siteID string, taxonomyKey string) (*gorm.DB, error) {
	taxonomy, err := s.GetTaxonomy(siteID, taxonomyKey)
	if err != nil {
		return nil, err
	}
	return s.db.Model(&models.TaxonomyTerm{}).Where("taxonomy_definition_id = ?", taxonomy.ID), nil
}

func (s *ContentService) CreateTerm(siteID string, taxonomyKey string, input TaxonomyTermInput) (*models.TaxonomyTerm, error) {
	taxonomy, err := s.GetTaxonomy(siteID, taxonomyKey)
	if err != nil {
		return nil, err
	}

	return s.createOrUpdateTerm(taxonomy, "", input)
}

func (s *ContentService) UpdateTerm(siteID string, taxonomyKey string, termID string, input TaxonomyTermInput) (*models.TaxonomyTerm, error) {
	taxonomy, err := s.GetTaxonomy(siteID, taxonomyKey)
	if err != nil {
		return nil, err
	}

	return s.createOrUpdateTerm(taxonomy, termID, input)
}

func (s *ContentService) DeleteTerm(siteID string, taxonomyKey string, termID string) error {
	taxonomy, err := s.GetTaxonomy(siteID, taxonomyKey)
	if err != nil {
		return err
	}

	termUUID, err := parseResourceID(termID, "term")
	if err != nil {
		return err
	}

	return s.db.Where("id = ? AND taxonomy_definition_id = ?", termUUID, taxonomy.ID).Delete(&models.TaxonomyTerm{}).Error
}

// splitSentTaxonomies separates the taxonomies an update sends terms for, an
// empty list included, from the ones it leaves out.
func splitSentTaxonomies(bindings []models.ContentTypeTaxonomy, requested map[string][]string) (sent, unsent []models.ContentTypeTaxonomy) {
	for _, binding := range bindings {
		if _, ok := requested[binding.TaxonomyDefinition.Key]; ok {
			sent = append(sent, binding)
		} else {
			unsent = append(unsent, binding)
		}
	}
	return sent, unsent
}

// keepUnsentTerms copies the draft's terms of each unsent taxonomy into
// assignments. The taxonomy may have become single-choice since, and saving
// other changes must not force a new choice, so several terms are kept.
func keepUnsentTerms(tx *gorm.DB, siteID string, draftVersionID uuid.UUID, unsent []models.ContentTypeTaxonomy, assignments map[string][]string) error {
	if len(unsent) == 0 {
		return nil
	}
	var draft models.ContentVersion
	if err := tx.Select("id", "taxonomy_snapshot").First(&draft, "id = ?", draftVersionID).Error; err != nil {
		return err
	}
	current, err := stringSliceAssignments(draft.TaxonomySnapshot)
	if err != nil {
		return err
	}
	if current, err = liveTaxonomyAssignments(tx, siteID, current); err != nil {
		return err
	}
	for _, binding := range unsent {
		key := binding.TaxonomyDefinition.Key
		if binding.IsRequired && len(current[key]) == 0 {
			return requiredTaxonomyError(key)
		}
		assignments[key] = current[key]
	}
	return nil
}

func requiredTaxonomyError(taxonomyKey string) error {
	return apperror.Invalidf("taxonomy %s requires at least one term", taxonomyKey)
}

func (s *ContentService) normalizeTaxonomyAssignments(siteID string, bindings []models.ContentTypeTaxonomy, requested map[string][]string) (map[string][]string, error) {
	normalized := make(map[string][]string, len(bindings))
	bindingByKey := make(map[string]models.ContentTypeTaxonomy, len(bindings))

	for _, binding := range bindings {
		bindingByKey[binding.TaxonomyDefinition.Key] = binding
		normalized[binding.TaxonomyDefinition.Key] = []string{}
	}

	for taxonomyKey := range requested {
		if _, ok := bindingByKey[taxonomyKey]; !ok {
			return nil, apperror.Invalidf("taxonomy %s is not attached to this content type", taxonomyKey)
		}
	}

	for taxonomyKey, binding := range bindingByKey {
		rawIDs := requested[taxonomyKey]
		seen := make(map[string]struct{}, len(rawIDs))
		filtered := make([]string, 0, len(rawIDs))

		for _, rawID := range rawIDs {
			rawID = strings.TrimSpace(rawID)
			if rawID == "" {
				continue
			}
			if _, ok := seen[rawID]; ok {
				continue
			}
			seen[rawID] = struct{}{}
			filtered = append(filtered, rawID)
		}

		if binding.IsRequired && len(filtered) == 0 {
			return nil, requiredTaxonomyError(taxonomyKey)
		}
		if !binding.IsMultiple && len(filtered) > 1 {
			return nil, apperror.Invalidf("taxonomy %s only accepts one term", taxonomyKey)
		}

		if len(filtered) == 0 {
			normalized[taxonomyKey] = []string{}
			continue
		}

		termUUIDs := make([]uuid.UUID, 0, len(filtered))
		for _, rawID := range filtered {
			termUUID, err := uuid.Parse(rawID)
			if err != nil {
				return nil, apperror.Invalidf("invalid term id for taxonomy %s", taxonomyKey)
			}
			termUUIDs = append(termUUIDs, termUUID)
		}

		var terms []models.TaxonomyTerm
		if err := s.db.
			Where("site_id = ? AND taxonomy_definition_id = ? AND id IN ?", siteID, binding.TaxonomyDefinitionID, termUUIDs).
			Find(&terms).Error; err != nil {
			return nil, err
		}

		if len(terms) != len(termUUIDs) {
			return nil, apperror.Invalidf("one or more taxonomy terms for %s are invalid", taxonomyKey)
		}

		normalized[taxonomyKey] = filtered
	}

	return normalized, nil
}

func (s *ContentService) getTaxonomyByKeyTx(tx *gorm.DB, siteID string, taxonomyKey string) (*models.TaxonomyDefinition, error) {
	var taxonomy models.TaxonomyDefinition
	if err := tx.Where("site_id = ? AND key = ?", siteID, taxonomyKey).First(&taxonomy).Error; err != nil {
		return nil, err
	}
	return &taxonomy, nil
}

func (s *ContentService) createOrUpdateTerm(taxonomy *models.TaxonomyDefinition, termID string, input TaxonomyTermInput) (*models.TaxonomyTerm, error) {
	if strings.TrimSpace(input.Name) == "" {
		return nil, apperror.Invalid("term name is required")
	}
	if taxonomy.Mode == string(models.TaxonomyModeFlat) && input.ParentID != nil {
		return nil, apperror.Invalid("flat taxonomies do not support parent terms")
	}

	slug := SanitizeSlug(strings.TrimSpace(input.Slug))
	if slug == "" {
		slug = SanitizeSlug(input.Name)
	}
	if slug == "" {
		slug = "term"
	}

	var term models.TaxonomyTerm
	isCreate := strings.TrimSpace(termID) == ""
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if !isCreate {
			termUUID, err := parseResourceID(termID, "term")
			if err != nil {
				return err
			}
			if err := tx.Where("id = ? AND taxonomy_definition_id = ?", termUUID, taxonomy.ID).First(&term).Error; err != nil {
				return err
			}
		} else {
			term = models.TaxonomyTerm{
				SiteID:               taxonomy.SiteID,
				TaxonomyDefinitionID: taxonomy.ID,
			}
		}

		var parentUUID *uuid.UUID
		if input.ParentID != nil && strings.TrimSpace(*input.ParentID) != "" {
			parentID, err := uuid.Parse(strings.TrimSpace(*input.ParentID))
			if err != nil {
				return apperror.Invalid("invalid parent_id")
			}

			var parent models.TaxonomyTerm
			if err := tx.Where("id = ? AND taxonomy_definition_id = ?", parentID, taxonomy.ID).First(&parent).Error; err != nil {
				return apperror.Invalid("parent term not found")
			}
			// A new term has no descendants, so only moving an existing term can
			// close a loop.
			if !isCreate {
				if err := assertTermParentKeepsTree(tx, taxonomy.ID, term.ID, parentID); err != nil {
					return err
				}
			}
			parentUUID = &parentID
		}

		var duplicateCount int64
		query := tx.Model(&models.TaxonomyTerm{}).
			Where("taxonomy_definition_id = ? AND slug = ?", taxonomy.ID, slug)
		if !isCreate {
			query = query.Where("id != ?", term.ID)
		}
		if err := query.Count(&duplicateCount).Error; err != nil {
			return err
		}
		if duplicateCount > 0 {
			return apperror.Invalid("term slug already exists")
		}

		term.Name = strings.TrimSpace(input.Name)
		term.Slug = slug
		term.Description = strings.TrimSpace(input.Description)
		term.ParentID = parentUUID
		term.UpdatedAt = time.Now()

		if isCreate {
			term.CreatedAt = time.Now()
			return tx.Create(&term).Error
		}
		return tx.Save(&term).Error
	})
	if err != nil {
		return nil, err
	}

	return &term, nil
}

// lockTaxonomyTermTree serializes parent changes within one taxonomy. Take it
// before inserting terms in the same transaction: an insert holds KEY SHARE
// on the taxonomy row through the foreign key, and upgrading that to FOR
// UPDATE afterwards can deadlock two concurrent writers.
func lockTaxonomyTermTree(tx *gorm.DB, taxonomyID uuid.UUID) error {
	var locked models.TaxonomyDefinition
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&locked, "id = ?", taxonomyID).Error
}

// ErrTermParentCycle rejects a parent that is the term itself or one of its
// descendants, which would turn the hierarchy into a loop.
var ErrTermParentCycle = apperror.Invalid("a term cannot be its own parent or be moved under one of its descendants")

// assertTermParentKeepsTree checks that making parentID the parent of termID
// keeps the taxonomy a tree. It locks the taxonomy first so two concurrent
// moves cannot each pass the check and together form a loop; the ancestry is
// read after the lock, so it sees whatever the previous holder committed.
func assertTermParentKeepsTree(tx *gorm.DB, taxonomyID uuid.UUID, termID uuid.UUID, parentID uuid.UUID) error {
	if termID == parentID {
		return ErrTermParentCycle
	}
	if err := lockTaxonomyTermTree(tx, taxonomyID); err != nil {
		return err
	}
	// UNION (not UNION ALL) stops the walk even if older data already loops.
	var hits int64
	if err := tx.Raw(`
		WITH RECURSIVE ancestors(id, parent_id) AS (
			SELECT id, parent_id FROM taxonomy_terms WHERE id = ?
			UNION
			SELECT t.id, t.parent_id FROM taxonomy_terms t JOIN ancestors a ON t.id = a.parent_id
		)
		SELECT COUNT(*) FROM ancestors WHERE id = ?`, parentID, termID).Scan(&hits).Error; err != nil {
		return err
	}
	if hits > 0 {
		return ErrTermParentCycle
	}
	return nil
}

func (s *ContentService) getTaxonomyTermsForVersion(versionID uuid.UUID) (map[string][]models.TaxonomyTerm, error) {
	var links []models.ContentVersionTerm
	if err := s.db.
		Where("content_version_id = ?", versionID).
		Preload("TaxonomyDefinition").
		Preload("TaxonomyTerm").
		Find(&links).Error; err != nil {
		return nil, err
	}

	result := make(map[string][]models.TaxonomyTerm)
	for _, link := range links {
		key := link.TaxonomyDefinition.Key
		result[key] = append(result[key], link.TaxonomyTerm)
	}

	for key := range result {
		sort.Slice(result[key], func(i, j int) bool {
			return strings.ToLower(result[key][i].Name) < strings.ToLower(result[key][j].Name)
		})
	}

	return result, nil
}

func (s *ContentService) getTaxonomyTermsForVersions(versionIDs []uuid.UUID) (map[uuid.UUID]map[string][]models.TaxonomyTerm, error) {
	versionIDs = uniqueVersionIDs(versionIDs)
	result := make(map[uuid.UUID]map[string][]models.TaxonomyTerm, len(versionIDs))
	if len(versionIDs) == 0 {
		return result, nil
	}

	var links []models.ContentVersionTerm
	if err := s.db.
		Where("content_version_id IN ?", versionIDs).
		Preload("TaxonomyDefinition").
		Preload("TaxonomyTerm").
		Find(&links).Error; err != nil {
		return nil, err
	}

	for _, link := range links {
		if _, ok := result[link.ContentVersionID]; !ok {
			result[link.ContentVersionID] = map[string][]models.TaxonomyTerm{}
		}
		key := link.TaxonomyDefinition.Key
		result[link.ContentVersionID][key] = append(result[link.ContentVersionID][key], link.TaxonomyTerm)
	}

	for versionID := range result {
		for key := range result[versionID] {
			sort.Slice(result[versionID][key], func(i, j int) bool {
				return strings.ToLower(result[versionID][key][i].Name) < strings.ToLower(result[versionID][key][j].Name)
			})
		}
	}

	return result, nil
}

func stringSliceAssignments(snapshot models.JSONMap) (map[string][]string, error) {
	assignments := make(map[string][]string, len(snapshot))
	for key, value := range snapshot {
		values, err := interfaceArrayToStrings(value)
		if err != nil {
			return nil, err
		}
		assignments[key] = values
	}
	return assignments, nil
}
