package services

import (
	"errors"
	"fmt"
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

type WorkflowStageInput struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Position  int    `json:"position"`
	Color     string `json:"color"`
	IsInitial bool   `json:"is_initial"`
	IsFinal   bool   `json:"is_final"`
}

type WorkflowTransitionInput struct {
	Key              string   `json:"key"`
	Name             string   `json:"name"`
	FromStageKey     string   `json:"from_stage_key"`
	ToStageKey       string   `json:"to_stage_key"`
	AllowedRoles     []string `json:"allowed_roles"`
	RequiresSchedule bool     `json:"requires_schedule"`
}

type WorkflowDefinitionInput struct {
	Key         string                    `json:"key"`
	Name        string                    `json:"name"`
	Description string                    `json:"description"`
	IsSystem    bool                      `json:"is_system"`
	Stages      []WorkflowStageInput      `json:"stages"`
	Transitions []WorkflowTransitionInput `json:"transitions"`
}

func (s *ContentService) GetWorkflows(siteID string) ([]models.WorkflowDefinition, error) {
	var workflows []models.WorkflowDefinition
	if err := s.db.
		Where("site_id = ?", siteID).
		Preload("Stages", func(db *gorm.DB) *gorm.DB {
			return db.Order("position ASC")
		}).
		Preload("Transitions", func(db *gorm.DB) *gorm.DB {
			return db.Order("key ASC")
		}).
		Order("is_system DESC, name ASC").
		Find(&workflows).Error; err != nil {
		return nil, err
	}

	return workflows, nil
}

func (s *ContentService) UpsertWorkflows(siteID string, inputs []WorkflowDefinitionInput) ([]models.WorkflowDefinition, error) {
	// Saving replaces a workflow's stage and transition rows.
	if err := database.RequireRewritableTables(s.db, &models.WorkflowStage{}, &models.WorkflowTransition{}); err != nil {
		return nil, err
	}
	return s.upsertWorkflows(siteID, inputs, false)
}

func (s *ContentService) upsertWorkflows(siteID string, inputs []WorkflowDefinitionInput, allowSystem bool) ([]models.WorkflowDefinition, error) {
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		for _, input := range inputs {
			if !contentKeyPattern.MatchString(strings.TrimSpace(input.Key)) {
				return apperror.Invalid("workflow key must use lowercase letters, numbers, and underscores")
			}
			if strings.TrimSpace(input.Name) == "" {
				return apperror.Invalid("workflow name is required")
			}
			if err := s.validateWorkflowInput(tx, input); err != nil {
				return err
			}

			// The row lock serializes this save with entry writes that move entries
			// into one of the workflow's stages (see lockEntryWorkflow).
			var workflow models.WorkflowDefinition
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("site_id = ? AND key = ?", siteID, input.Key).
				First(&workflow).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}

			isCreate := errors.Is(err, gorm.ErrRecordNotFound)
			if isCreate {
				workflow = models.WorkflowDefinition{
					SiteID:   siteID,
					Key:      input.Key,
					IsSystem: allowSystem && input.IsSystem,
				}
			}

			workflow.Name = strings.TrimSpace(input.Name)
			workflow.Description = strings.TrimSpace(input.Description)
			workflow.UpdatedAt = time.Now()

			if isCreate {
				if err := tx.Create(&workflow).Error; err != nil {
					return err
				}
			} else {
				keptStages := make([]string, 0, len(input.Stages))
				for _, stage := range input.Stages {
					keptStages = append(keptStages, stage.Key)
				}
				workflowEntries := tx.Model(&models.ContentEntry{}).Where(
					"content_type_id IN (?)",
					tx.Model(&models.ContentType{}).Select("id").Where("workflow_definition_id = ?", workflow.ID),
				)
				if err := assertEntriesStayInStages(workflowEntries, keptStages, "This workflow change removes stages that still hold entries"); err != nil {
					return err
				}
				if err := tx.Save(&workflow).Error; err != nil {
					return err
				}
				if err := tx.Where("workflow_definition_id = ?", workflow.ID).Delete(&models.WorkflowStage{}).Error; err != nil {
					return err
				}
				if err := tx.Where("workflow_definition_id = ?", workflow.ID).Delete(&models.WorkflowTransition{}).Error; err != nil {
					return err
				}
			}

			for _, stage := range input.Stages {
				record := models.WorkflowStage{
					WorkflowDefinitionID: workflow.ID,
					Key:                  stage.Key,
					Name:                 stage.Name,
					Position:             stage.Position,
					Color:                stage.Color,
					IsInitial:            stage.IsInitial,
					IsFinal:              stage.IsFinal,
				}
				if err := tx.Create(&record).Error; err != nil {
					return err
				}
			}

			for _, transition := range input.Transitions {
				record := models.WorkflowTransition{
					WorkflowDefinitionID: workflow.ID,
					Key:                  transition.Key,
					Name:                 transition.Name,
					FromStageKey:         transition.FromStageKey,
					ToStageKey:           transition.ToStageKey,
					AllowedRoles:         transition.AllowedRoles,
					RequiresSchedule:     transition.RequiresSchedule,
				}
				if err := tx.Create(&record).Error; err != nil {
					return err
				}
			}

			if err := s.recordWebhookEvent(tx, webhooksvc.EventWorkflowUpdated, siteID, "workflow", workflow.ID.String(), func() models.JSONMap {
				return models.JSONMap{
					"id": workflow.ID.String(), "key": workflow.Key, "name": workflow.Name,
					"description": workflow.Description, "is_system": workflow.IsSystem,
					"workflow": jsonMapFromValue(input), "updated_at": workflow.UpdatedAt,
				}
			}); err != nil {
				return err
			}
		}

		return nil
	}); err != nil {
		return nil, err
	}

	return s.GetWorkflows(siteID)
}

func (s *ContentService) getWorkflowByKey(siteID string, workflowKey string) (*models.WorkflowDefinition, error) {
	key := strings.TrimSpace(workflowKey)
	if key == "" {
		key = "editorial_default"
	}

	var workflow models.WorkflowDefinition
	if err := s.db.
		Where("site_id = ? AND key = ?", siteID, key).
		Preload("Stages", func(db *gorm.DB) *gorm.DB {
			return db.Order("position ASC")
		}).
		Preload("Transitions", func(db *gorm.DB) *gorm.DB {
			return db.Order("key ASC")
		}).
		First(&workflow).Error; err != nil {
		return nil, err
	}

	return &workflow, nil
}

func (s *ContentService) getWorkflowForContentType(contentType models.ContentType) (*models.WorkflowDefinition, error) {
	return loadWorkflowForContentType(s.db, contentType)
}

// loadWorkflowForContentType reads a content type's workflow through db. Pass
// the open transaction when calling from inside one, so the lookup reuses its
// connection instead of waiting for a second one from the pool.
func loadWorkflowForContentType(db *gorm.DB, contentType models.ContentType) (*models.WorkflowDefinition, error) {
	if contentType.WorkflowDefinitionID == nil {
		return nil, apperror.Invalid("content type has no workflow")
	}

	var workflow models.WorkflowDefinition
	if err := db.
		Where("id = ? AND site_id = ?", *contentType.WorkflowDefinitionID, contentType.SiteID).
		Preload("Stages", func(db *gorm.DB) *gorm.DB {
			return db.Order("position ASC")
		}).
		Preload("Transitions", func(db *gorm.DB) *gorm.DB {
			return db.Order("key ASC")
		}).
		First(&workflow).Error; err != nil {
		return nil, err
	}

	return &workflow, nil
}

func (s *ContentService) validateWorkflowInput(tx *gorm.DB, input WorkflowDefinitionInput) error {
	if len(input.Stages) == 0 {
		return apperror.Invalid("workflow must define at least one stage")
	}

	stageKeys := make(map[string]WorkflowStageInput, len(input.Stages))
	initialCount := 0
	finalCount := 0
	var initialKey, finalKey string
	hasScheduledStage := false

	for _, stage := range input.Stages {
		if !contentKeyPattern.MatchString(strings.TrimSpace(stage.Key)) {
			return apperror.Invalid("workflow stage keys must use lowercase letters, numbers, and underscores")
		}
		if strings.TrimSpace(stage.Name) == "" {
			return apperror.Invalid("workflow stage name is required")
		}
		if _, exists := stageKeys[stage.Key]; exists {
			return apperror.Invalidf("duplicate workflow stage %s", stage.Key)
		}
		stageKeys[stage.Key] = stage
		if stage.IsInitial {
			initialCount++
			initialKey = stage.Key
		}
		if stage.IsFinal {
			finalCount++
			finalKey = stage.Key
		}
		if stage.Key == lifecycleStageScheduled {
			hasScheduledStage = true
		}
	}
	if initialCount != 1 {
		return apperror.Invalid("workflow must have exactly one initial stage")
	}
	if finalCount != 1 {
		return apperror.Invalid("workflow must have exactly one final stage")
	}
	if finalKey != lifecycleStagePublished {
		return apperror.Invalid("workflow final stage key must be published")
	}
	// New entries and revisions start in the initial stage holding only a
	// draft version, so it must be a draft stage. Starting in published would
	// mark an entry published with nothing published, and starting in
	// scheduled would leave it without a publish time.
	if initialKey == lifecycleStagePublished || initialKey == lifecycleStageScheduled {
		return apperror.Invalidf("workflow initial stage cannot be %s; new entries start as drafts", initialKey)
	}

	validRoles := map[string]struct{}{}
	var roles []models.Role
	db := tx
	if db == nil {
		db = s.db
	}
	if err := db.Select("key").Find(&roles).Error; err != nil {
		return err
	}
	for _, role := range roles {
		validRoles[role.Key] = struct{}{}
	}
	// Bootstrap may run before roles exist; fall back to built-in catalog keys.
	if len(validRoles) == 0 {
		for _, key := range []string{"super_admin", "admin", "editor", "author", "viewer"} {
			validRoles[key] = struct{}{}
		}
	}

	usesScheduling := false
	hasUnschedule := false
	hasStartRevision := false
	transitionKeys := make(map[string]struct{}, len(input.Transitions))
	for _, transition := range input.Transitions {
		if !contentKeyPattern.MatchString(strings.TrimSpace(transition.Key)) {
			return apperror.Invalid("workflow transition keys must use lowercase letters, numbers, and underscores")
		}
		if strings.TrimSpace(transition.Name) == "" {
			return apperror.Invalid("workflow transition name is required")
		}
		if _, exists := transitionKeys[transition.Key]; exists {
			return apperror.Invalidf("duplicate workflow transition %s", transition.Key)
		}
		transitionKeys[transition.Key] = struct{}{}
		if _, ok := stageKeys[transition.FromStageKey]; !ok {
			return apperror.Invalidf("transition %s references unknown from stage %s", transition.Key, transition.FromStageKey)
		}
		if _, ok := stageKeys[transition.ToStageKey]; !ok {
			return apperror.Invalidf("transition %s references unknown to stage %s", transition.Key, transition.ToStageKey)
		}
		for _, role := range transition.AllowedRoles {
			if _, ok := validRoles[role]; !ok {
				return apperror.Invalidf("transition %s contains invalid role %s", transition.Key, role)
			}
		}

		toStage := stageKeys[transition.ToStageKey]
		if transition.RequiresSchedule {
			usesScheduling = true
			if transition.ToStageKey != lifecycleStageScheduled {
				return apperror.Invalidf("schedule-requiring transition %s must target scheduled", transition.Key)
			}
		}
		if transition.ToStageKey == lifecycleStageScheduled {
			usesScheduling = true
			// The publishing worker only picks up entries with a publish time, so
			// an entry moved into scheduled without one would never publish.
			if !transition.RequiresSchedule {
				return apperror.Invalidf("transition %s targets scheduled and must require a schedule", transition.Key)
			}
		}
		if toStage.IsFinal || transition.ToStageKey == lifecycleStagePublished {
			if transition.ToStageKey != lifecycleStagePublished {
				return apperror.Invalidf("publishing transition %s must target published", transition.Key)
			}
		}
		if transition.FromStageKey == lifecycleStageScheduled && transition.ToStageKey == initialKey {
			hasUnschedule = true
		}
		if transition.Key == transitionStartRevision {
			if transition.FromStageKey != lifecycleStagePublished || transition.ToStageKey != initialKey {
				return apperror.Invalid("start_revision must transition from published to the initial stage")
			}
			hasStartRevision = true
		}
	}

	if usesScheduling {
		if !hasScheduledStage {
			return apperror.Invalid("workflows that use scheduling must define a scheduled stage")
		}
		if !hasUnschedule {
			return apperror.Invalid("workflows that use scheduling must include an unschedule path from scheduled to the initial stage")
		}
	}
	if !hasStartRevision {
		return apperror.Invalid("workflow must include a start_revision path from published to the initial stage")
	}

	return nil
}

// ErrWorkflowChanged means an entry write loaded a workflow that a concurrent
// save changed before the write could place the entry in a stage.
var ErrWorkflowChanged = apperror.Conflict("The workflow for this content type changed. Reload and try again.")

type stageOccupancy struct {
	CurrentStageKey string
	Total           int64
}

// assertEntriesStayInStages rejects a workflow change that would leave entries
// in a stage outside keptStages. Such entries have no transition out of their
// stage, so administrators must move them before the stage goes away.
func assertEntriesStayInStages(entries *gorm.DB, keptStages []string, change string) error {
	// NOT IN with an empty list matches nothing in SQL, so no kept stages
	// means every entry counts as stranded.
	if len(keptStages) > 0 {
		entries = entries.Where("current_stage_key NOT IN ?", keptStages)
	}
	var occupied []stageOccupancy
	if err := entries.
		Select("current_stage_key, COUNT(*) AS total").
		Group("current_stage_key").
		Order("current_stage_key ASC").
		Scan(&occupied).Error; err != nil {
		return err
	}
	if len(occupied) == 0 {
		return nil
	}
	stages := make([]string, 0, len(occupied))
	for _, stage := range occupied {
		stages = append(stages, fmt.Sprintf("%s (%d)", stage.CurrentStageKey, stage.Total))
	}
	return apperror.Conflictf("%s: %s. Move those entries to another stage first.", change, strings.Join(stages, ", "))
}

// lockEntryWorkflow runs inside an entry write. Its share locks serialize the
// write with workflow saves and content type workflow switches, which check
// stage occupancy, and it fails when the content type no longer uses
// workflowID. It returns the locked workflow's id and updated_at.
func lockEntryWorkflow(tx *gorm.DB, contentTypeID uuid.UUID, workflowID uuid.UUID) (models.WorkflowDefinition, error) {
	var contentType models.ContentType
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
		Select("id", "workflow_definition_id").
		First(&contentType, "id = ?", contentTypeID).Error; err != nil {
		return models.WorkflowDefinition{}, err
	}
	if contentType.WorkflowDefinitionID == nil || *contentType.WorkflowDefinitionID != workflowID {
		return models.WorkflowDefinition{}, ErrWorkflowChanged
	}

	var workflow models.WorkflowDefinition
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
		Select("id", "updated_at").
		First(&workflow, "id = ?", workflowID).Error; err != nil {
		return models.WorkflowDefinition{}, err
	}
	return workflow, nil
}

// lockEntryStageTarget locks the entry's workflow (see lockEntryWorkflow) for
// a write that places an entry in stageKey, and fails when that stage no
// longer exists.
func lockEntryStageTarget(tx *gorm.DB, contentTypeID uuid.UUID, workflowID uuid.UUID, stageKey string) error {
	if _, err := lockEntryWorkflow(tx, contentTypeID, workflowID); err != nil {
		return err
	}
	var stages int64
	if err := tx.Model(&models.WorkflowStage{}).
		Where("workflow_definition_id = ? AND key = ?", workflowID, stageKey).
		Count(&stages).Error; err != nil {
		return err
	}
	if stages == 0 {
		return ErrWorkflowChanged
	}
	return nil
}

// lockEntryWorkflowRevision locks the entry's workflow (see lockEntryWorkflow)
// for a write whose rules came from loaded, such as a transition's allowed
// roles and destination. Every workflow save sets updated_at, so a changed
// value means the loaded definition may be obsolete and the write fails.
func lockEntryWorkflowRevision(tx *gorm.DB, contentTypeID uuid.UUID, loaded *models.WorkflowDefinition) error {
	locked, err := lockEntryWorkflow(tx, contentTypeID, loaded.ID)
	if err != nil {
		return err
	}
	if !locked.UpdatedAt.Equal(loaded.UpdatedAt) {
		return ErrWorkflowChanged
	}
	return nil
}
