package services

import (
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
)

var contentKeyPattern = regexp.MustCompile(`^[a-z0-9_]+$`)

func normalizeContentKey(key string) string {
	return strings.ToLower(strings.TrimSpace(key))
}

type ContentTypeTaxonomyInput struct {
	TaxonomyKey string `json:"taxonomy_key"`
	IsRequired  bool   `json:"is_required"`
	IsMultiple  bool   `json:"is_multiple"`
	Position    int    `json:"position"`
}

type ContentTypeInput struct {
	Key         string                     `json:"key"`
	Name        string                     `json:"name"`
	Description string                     `json:"description"`
	Schema      models.JSONMap             `json:"schema"`
	TitleField  string                     `json:"title_field"`
	SlugField   string                     `json:"slug_field"`
	IsPublic    bool                       `json:"is_public"`
	WorkflowKey string                     `json:"workflow_key"`
	Taxonomies  []ContentTypeTaxonomyInput `json:"taxonomies"`
	// IsLocalized and PreviewPath keep their stored value when nil, so the
	// startup reconcile of system types never resets a site's choice.
	IsLocalized *bool   `json:"is_localized,omitempty"`
	PreviewPath *string `json:"preview_path,omitempty"`
	// IsSingle and BylinesEnabled keep their stored value when nil too.
	IsSingle       *bool `json:"is_single,omitempty"`
	BylinesEnabled *bool `json:"bylines_enabled,omitempty"`
}

func (s *ContentService) ListContentTypes(siteID string) ([]models.ContentType, error) {
	var contentTypes []models.ContentType
	if err := s.db.
		Where("site_id = ?", siteID).
		Preload("Workflow").
		Preload("Taxonomies", func(db *gorm.DB) *gorm.DB {
			return db.Order("position ASC").Preload("TaxonomyDefinition")
		}).
		Order("is_system DESC, name ASC").
		Find(&contentTypes).Error; err != nil {
		return nil, err
	}

	return contentTypes, nil
}

func (s *ContentService) GetContentType(siteID string, typeKey string) (*models.ContentType, error) {
	var contentType models.ContentType
	if err := s.db.
		Where("site_id = ? AND key = ?", siteID, typeKey).
		Preload("Workflow").
		Preload("Taxonomies", func(db *gorm.DB) *gorm.DB {
			return db.Order("position ASC").Preload("TaxonomyDefinition")
		}).
		First(&contentType).Error; err != nil {
		return nil, err
	}

	return &contentType, nil
}

// contentTypeID resolves a content type key with one indexed lookup, for
// callers that need no schema, workflow, or taxonomy metadata.
func (s *ContentService) contentTypeID(siteID string, typeKey string) (uuid.UUID, error) {
	var contentType models.ContentType
	if err := s.db.Select("id").Where("site_id = ? AND key = ?", siteID, typeKey).
		First(&contentType).Error; err != nil {
		return uuid.Nil, err
	}
	return contentType.ID, nil
}

// CreateContentType adds a new content type. Unlike CreateOrUpdateContentType
// it refuses a key the site already uses, so a create never overwrites an
// existing definition.
func (s *ContentService) CreateContentType(siteID string, input ContentTypeInput) (*models.ContentType, error) {
	return s.saveContentType(siteID, input, false, true)
}

// CreateOrUpdateContentType creates the content type, or replaces the one the
// site already has under the same key.
func (s *ContentService) CreateOrUpdateContentType(siteID string, input ContentTypeInput, allowSystem bool) (*models.ContentType, error) {
	return s.saveContentType(siteID, input, allowSystem, false)
}

func (s *ContentService) saveContentType(siteID string, input ContentTypeInput, allowSystem bool, createOnly bool) (*models.ContentType, error) {
	normalizedKey := normalizeContentKey(input.Key)
	if !contentKeyPattern.MatchString(normalizedKey) {
		return nil, apperror.Invalid("content type key must use lowercase letters, numbers, and underscores")
	}
	input.Key = normalizedKey
	if strings.TrimSpace(input.Name) == "" {
		return nil, apperror.Invalid("content type name is required")
	}
	if input.TitleField == "" {
		input.TitleField = "title"
	}
	if input.SlugField == "" {
		input.SlugField = input.TitleField
	}

	schema, err := decodeSchema(input.Schema)
	if err != nil {
		return nil, apperror.Invalidf("invalid schema: %w", err)
	}
	if err := validateSchema(schema); err != nil {
		return nil, err
	}

	workflow, err := s.getWorkflowByKey(siteID, input.WorkflowKey)
	if err != nil {
		return nil, err
	}

	var existingContentTypes []models.ContentType
	var contentType models.ContentType
	created := false
	err = s.db.Transaction(func(tx *gorm.DB) error {
		// The row lock serializes a workflow switch with entry writes, which take
		// a share lock on the content type (see lockEntryStageTarget).
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("site_id = ? AND key = ?", siteID, input.Key).Limit(1).
			Find(&existingContentTypes).Error; err != nil {
			return err
		}

		isCreate := len(existingContentTypes) == 0
		if !isCreate && createOnly {
			return apperror.Conflictf("a content type with the key %s already exists", input.Key)
		}
		created = isCreate
		if isCreate {
			contentType = models.ContentType{
				SiteID:    siteID,
				Key:       input.Key,
				IsSystem:  allowSystem,
				IsPublic:  input.IsPublic,
				CreatedAt: time.Now(),
			}
		} else {
			contentType = existingContentTypes[0]
			if err := requireRecognizedContentType(tx, contentType); err != nil {
				return err
			}
		}
		if !isCreate && contentType.IsSystem && !allowSystem {
			return apperror.Invalid("system content types cannot be modified here")
		}
		if !isCreate && (contentType.WorkflowDefinitionID == nil || *contentType.WorkflowDefinitionID != workflow.ID) {
			if err := assertEntriesFitWorkflow(tx, contentType.ID, workflow.ID); err != nil {
				return err
			}
		}

		if input.IsLocalized != nil {
			if contentType.IsLocalized && !*input.IsLocalized && !isCreate {
				if err := assertLocalizationCanBeDisabled(tx, contentType.ID); err != nil {
					return err
				}
			}
			contentType.IsLocalized = *input.IsLocalized
		}
		if err := validateSharedFields(schema, contentType.IsLocalized, input.TitleField, input.SlugField); err != nil {
			return err
		}
		if input.PreviewPath != nil {
			previewPath, err := normalizePreviewPath(*input.PreviewPath)
			if err != nil {
				return err
			}
			contentType.PreviewPath = previewPath
		}
		if input.IsSingle != nil && *input.IsSingle != contentType.IsSingle {
			if *input.IsSingle && !isCreate {
				if err := assertFitsSingle(tx, contentType.ID); err != nil {
					return err
				}
			}
			contentType.IsSingle = *input.IsSingle
		}
		if input.BylinesEnabled != nil {
			contentType.BylinesEnabled = *input.BylinesEnabled
		}

		if !isCreate {
			if err := dropStaleSharedValues(tx, contentType, schema); err != nil {
				return err
			}
		}

		contentType.Name = strings.TrimSpace(input.Name)
		contentType.Description = strings.TrimSpace(input.Description)
		contentType.Schema = input.Schema
		contentType.TitleField = input.TitleField
		contentType.SlugField = input.SlugField
		contentType.IsPublic = input.IsPublic
		contentType.WorkflowDefinitionID = &workflow.ID
		contentType.UpdatedAt = time.Now()

		if isCreate {
			if err := tx.Create(&contentType).Error; err != nil {
				return err
			}
		} else {
			if err := tx.Save(&contentType).Error; err != nil {
				return err
			}
			if err := tx.Where("content_type_id = ?", contentType.ID).Delete(&models.ContentTypeTaxonomy{}).Error; err != nil {
				return err
			}
		}

		if err := s.upsertContentTypeTaxonomies(tx, siteID, contentType.ID, input.Taxonomies); err != nil {
			return err
		}

		eventType := webhooksvc.EventContentTypeUpdated
		if isCreate {
			eventType = webhooksvc.EventContentTypeCreated
		}
		return s.recordWebhookEvent(tx, eventType, siteID, "content_type", contentType.ID.String(), func() models.JSONMap {
			data := contentTypeWebhookData(contentType)
			data["created"] = created
			return data
		})
	})
	if err != nil {
		return nil, err
	}

	return s.GetContentType(siteID, normalizedKey)
}

func (s *ContentService) DeleteContentType(siteID string, typeKey string) error {
	contentType, err := s.GetContentType(siteID, typeKey)
	if err != nil {
		return err
	}
	if contentType.IsSystem {
		return apperror.Invalid("system content types cannot be deleted")
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		// Entry inserts take a key-share lock on their content type for the
		// foreign-key check, which conflicts with this lock. Every entry is
		// therefore either visible to the check below or blocked until the type
		// is gone, when the NO ACTION foreign key rejects it.
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id").First(&models.ContentType{}, "id = ?", contentType.ID).Error; err != nil {
			return err
		}
		var hasEntries bool
		if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM content_entries WHERE content_type_id = ?)", contentType.ID).
			Scan(&hasEntries).Error; err != nil {
			return err
		}
		if hasEntries {
			return ErrContentTypeHasEntries
		}

		if err := tx.Delete(contentType).Error; err != nil {
			return err
		}
		return s.recordWebhookEvent(tx, webhooksvc.EventContentTypeDeleted, siteID, "content_type", contentType.ID.String(), func() models.JSONMap {
			data := contentTypeWebhookData(*contentType)
			data["created_at"] = contentType.CreatedAt
			return data
		})
	})
}

func (s *ContentService) upsertContentTypeTaxonomies(tx *gorm.DB, siteID string, contentTypeID uuid.UUID, inputs []ContentTypeTaxonomyInput) error {
	seen := make(map[string]struct{}, len(inputs))

	for index, input := range inputs {
		taxonomyKey := strings.TrimSpace(input.TaxonomyKey)
		if !contentKeyPattern.MatchString(taxonomyKey) {
			return apperror.Invalid("taxonomy bindings must use lowercase taxonomy keys")
		}
		if _, ok := seen[taxonomyKey]; ok {
			return apperror.Invalidf("duplicate taxonomy binding for %s", taxonomyKey)
		}
		seen[taxonomyKey] = struct{}{}

		taxonomy, err := s.getTaxonomyByKeyTx(tx, siteID, taxonomyKey)
		if err != nil {
			return err
		}

		record := models.ContentTypeTaxonomy{
			ContentTypeID:        contentTypeID,
			TaxonomyDefinitionID: taxonomy.ID,
			IsRequired:           input.IsRequired,
			IsMultiple:           input.IsMultiple,
			Position:             index,
		}
		if input.Position > 0 {
			record.Position = input.Position
		}

		if err := tx.Create(&record).Error; err != nil {
			return err
		}
	}

	return nil
}

// assertEntriesFitWorkflow rejects switching a content type to a workflow that
// lacks a stage its entries are in. The share lock keeps the target workflow's
// stages fixed until the switch commits.
func assertEntriesFitWorkflow(tx *gorm.DB, contentTypeID uuid.UUID, workflowID uuid.UUID) error {
	var workflow models.WorkflowDefinition
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
		Select("id").
		First(&workflow, "id = ?", workflowID).Error; err != nil {
		return err
	}
	var stageKeys []string
	if err := tx.Model(&models.WorkflowStage{}).
		Where("workflow_definition_id = ?", workflowID).
		Pluck("key", &stageKeys).Error; err != nil {
		return err
	}
	entries := tx.Model(&models.ContentEntry{}).Where("content_type_id = ?", contentTypeID)
	return assertEntriesStayInStages(entries, stageKeys, "The selected workflow does not define stages that entries of this content type are in")
}
