package services

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

var ErrPublishPermissionRequired = errors.New("content:publish permission is required for this transition")

var (
	ErrContentVersionConflict = errors.New("content_version_conflict")
	ErrRevisionRequired       = errors.New("revision_required")
	ErrUnscheduleRequired     = errors.New("unschedule_required")
	ErrBaseVersionRequired    = errors.New("base_version_id is required")
	ErrContentTypeHasEntries  = errors.New("content type has entries and cannot be deleted")
)

const (
	lifecycleStagePublished = "published"
	lifecycleStageScheduled = "scheduled"
	transitionStartRevision = "start_revision"
	transitionUnschedule    = "unschedule"
)

// ContentVersionConflictError carries details for stale optimistic saves.
type ContentVersionConflictError struct {
	CurrentDraftVersionID string
	CurrentVersionNumber  int
}

func (e *ContentVersionConflictError) Error() string {
	return ErrContentVersionConflict.Error()
}

func (e *ContentVersionConflictError) Is(target error) bool {
	return target == ErrContentVersionConflict
}

// ContentLifecycleError carries the transition a client must run before editing.
type ContentLifecycleError struct {
	Code          string
	TransitionKey string
	Message       string
}

func (e *ContentLifecycleError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

func (e *ContentLifecycleError) Is(target error) bool {
	switch target {
	case ErrRevisionRequired:
		return e.Code == ErrRevisionRequired.Error()
	case ErrUnscheduleRequired:
		return e.Code == ErrUnscheduleRequired.Error()
	default:
		return false
	}
}

// TransitionRequiresPublish reports whether running transition needs the
// content:publish permission: it publishes, schedules, unschedules, or ends
// in a final stage. Starting a revision is an editing step and never does.
func TransitionRequiresPublish(workflow *models.WorkflowDefinition, transition models.WorkflowTransition) bool {
	if transition.Key == transitionStartRevision {
		return false
	}
	if transition.RequiresSchedule ||
		transition.ToStageKey == lifecycleStageScheduled ||
		transition.ToStageKey == lifecycleStagePublished ||
		transition.Key == transitionUnschedule ||
		(transition.FromStageKey == lifecycleStageScheduled && transition.ToStageKey != lifecycleStagePublished) {
		return true
	}
	for _, stage := range workflow.Stages {
		if stage.Key == transition.ToStageKey && stage.IsFinal {
			return true
		}
	}
	return false
}

func (s *ContentService) TransitionContentEntry(siteID string, typeKey string, entryID string, transitionKey string, userID string, userRole string, canPublish bool, baseVersionID string, scheduledAt *time.Time) (*ContentEntryDetail, error) {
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

	workflow, err := s.getWorkflowForContentType(*contentType)
	if err != nil {
		return nil, err
	}

	var transition *models.WorkflowTransition
	for _, item := range workflow.Transitions {
		if item.Key == transitionKey {
			transition = &item
			break
		}
	}
	if transition == nil {
		return nil, apperror.Invalid("transition not found")
	}
	if transition.FromStageKey != entry.CurrentStageKey {
		return nil, apperror.Invalid("transition is not valid from the current stage")
	}
	if !slices.Contains([]string(transition.AllowedRoles), userRole) {
		return nil, apperror.Forbidden("you do not have permission to run this transition")
	}
	if TransitionRequiresPublish(workflow, *transition) && !canPublish {
		return nil, ErrPublishPermissionRequired
	}
	if transition.RequiresSchedule && (scheduledAt == nil || scheduledAt.IsZero()) {
		return nil, apperror.Invalid("scheduled_at is required for this transition")
	}

	isStartRevision := transition.Key == transitionStartRevision

	if !isStartRevision && entry.DraftVersionID == nil {
		return nil, apperror.Invalid("entry has no draft version to transition")
	}
	if isStartRevision && entry.PublishedVersionID == nil {
		return nil, apperror.Invalid("entry has no published version to revise")
	}

	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND site_id = ? AND content_type_id = ?", entryUUID, siteID, contentType.ID).
			First(&entry).Error; err != nil {
			return err
		}
		if err := assertEntryNotArchived(entry); err != nil {
			return err
		}
		if transition.FromStageKey != entry.CurrentStageKey {
			return apperror.Invalid("transition is not valid from the current stage")
		}
		// The transition's rules were checked against workflow before this
		// transaction; fail if the workflow was saved since.
		if err := lockEntryWorkflowRevision(tx, contentType.ID, workflow); err != nil {
			if errors.Is(err, ErrWorkflowChanged) {
				return &ContentLifecycleError{Code: "workflow_changed", TransitionKey: transition.Key, Message: err.Error()}
			}
			return err
		}
		if !isStartRevision {
			if err := assertCurrentDraftVersion(tx, entry, baseVersionID); err != nil {
				return err
			}
		}
		if transition.ToStageKey == lifecycleStageScheduled || transition.ToStageKey == lifecycleStagePublished {
			reserved, err := contentEntrySlugExists(tx, slugScopeOf(entry), entry.Slug)
			if err != nil {
				return err
			}
			if reserved {
				return apperror.Invalid("slug is reserved by another published entry")
			}
		}
		var sourceVersionID uuid.UUID
		if isStartRevision {
			if entry.PublishedVersionID == nil {
				return apperror.Invalid("entry has no published version to revise")
			}
			sourceVersionID = *entry.PublishedVersionID
		} else {
			if entry.DraftVersionID == nil {
				return apperror.Invalid("entry has no draft version to transition")
			}
			sourceVersionID = *entry.DraftVersionID
		}

		// Load the transition source only after locking and re-reading the entry.
		// A concurrent save may have advanced its source-version pointer since the
		// initial validation read, and a zero-valued destination prevents GORM from
		// adding a stale model primary key to this lookup.
		var sourceVersion models.ContentVersion
		if err := tx.First(&sourceVersion, "id = ?", sourceVersionID).Error; err != nil {
			return err
		}
		assignments, err := stringSliceAssignments(sourceVersion.TaxonomySnapshot)
		if err != nil {
			return err
		}
		previousStage := entry.CurrentStageKey

		// A revision or an unschedule returns the entry to editing, so it picks
		// up shared values another translation changed in the meantime.
		document := sourceVersion.Document
		if stageIsEditable(workflow, transition.ToStageKey) {
			if document, err = s.withGroupSharedValues(tx, *contentType, entry, document); err != nil {
				return err
			}
		}

		nextVersion, err := s.createVersion(tx, &entry, *contentType, document, assignments, detailsOf(sourceVersion), userID, transition.Key, transition.ToStageKey)
		if err != nil {
			return err
		}

		now := time.Now()
		entry.CurrentStageKey = transition.ToStageKey
		entry.DraftVersionID = &nextVersion.ID
		entry.UpdatedAt = now
		entry.UpdatedBy = valueconv.OptionalString(userID)

		switch transition.ToStageKey {
		case lifecycleStageScheduled:
			entry.ScheduledVersionID = &nextVersion.ID
			entry.ScheduledAt = scheduledAt
		case lifecycleStagePublished:
			if err := goLive(tx, &entry, *nextVersion, now); err != nil {
				return err
			}
			entry.ReviewedBy = valueconv.OptionalString(userID)
			entry.ReviewedAt = &now
		default:
			if transition.Key == "request_changes" ||
				transition.Key == transitionUnschedule ||
				previousStage == lifecycleStageScheduled {
				entry.ScheduledVersionID = nil
				entry.ScheduledAt = nil
			}
			// start_revision leaves published_version_id and published_at unchanged.
		}

		if err := tx.Save(&entry).Error; err != nil {
			return err
		}
		events := []string{webhooksvc.EventWorkflowStageChange}
		switch transition.ToStageKey {
		case lifecycleStageScheduled:
			events = append(events, webhooksvc.EventContentScheduled)
		case lifecycleStagePublished:
			events = append(events, webhooksvc.EventContentPublished)
		default:
			if previousStage == lifecycleStageScheduled {
				events = append(events, webhooksvc.EventContentUnscheduled)
			}
		}
		return s.recordEntryEvents(tx, entry, *contentType, nextVersion, previousStage, events...)
	})
	if err != nil {
		return nil, err
	}

	return s.GetContentEntry(siteID, typeKey, entryID)
}

// goLive makes version the one readers see, and keeps the slug the entry is
// leaving so its old links still work. The caller holds the entry's row lock
// and saves the entry.
func goLive(tx *gorm.DB, entry *models.ContentEntry, version models.ContentVersion, now time.Time) error {
	slug := valueconv.OptionalString(entry.Slug)
	if err := retirePublishedSlug(tx, *entry, slug, now); err != nil {
		return err
	}
	if entry.FirstPublishedAt == nil {
		entry.FirstPublishedAt = &now
	}
	entry.PublishedAt = publicDate(*entry, version)
	entry.LastPublishedAt = &now
	entry.CurrentStageKey = lifecycleStagePublished
	entry.DraftVersionID = &version.ID
	entry.PublishedVersionID = &version.ID
	entry.PublishedSlug = slug
	entry.ScheduledVersionID = nil
	entry.ScheduledAt = nil
	entry.UpdatedAt = now
	return nil
}

// publicDate is the date readers see while version is live: the one set on it
// by hand, else when the entry was first published.
func publicDate(entry models.ContentEntry, version models.ContentVersion) *time.Time {
	if version.PublishedAt != nil {
		return version.PublishedAt
	}
	return entry.FirstPublishedAt
}

func (s *ContentService) changeEntryLifecycle(change func(*gorm.DB, *models.ContentEntry) error) error {
	var entry models.ContentEntry
	err := s.db.Transaction(func(tx *gorm.DB) error {
		return change(tx, &entry)
	})
	if err == nil && s.onLifecycleChange != nil {
		s.onLifecycleChange(entry.DisplayTitle, entry.Slug)
	}
	return err
}

func (s *ContentService) ArchiveContentEntry(siteID string, typeKey string, entryID string) error {
	contentType, err := s.GetContentType(siteID, typeKey)
	if err != nil {
		return err
	}

	entryUUID, err := parseResourceID(entryID, "entry")
	if err != nil {
		return err
	}

	return s.changeEntryLifecycle(func(tx *gorm.DB, entry *models.ContentEntry) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND site_id = ? AND content_type_id = ?", entryUUID, siteID, contentType.ID).First(entry).Error; err != nil {
			return err
		}
		if entry.IsArchived {
			return nil
		}
		now := time.Now()
		entry.IsArchived = true
		entry.ArchivedAt = &now
		entry.UpdatedAt = now
		if err := tx.Save(entry).Error; err != nil {
			return err
		}
		return s.recordEntryEvents(tx, *entry, *contentType, nil, entry.CurrentStageKey, webhooksvc.EventContentArchived)
	})
}

func (s *ContentService) RestoreArchivedContentEntry(siteID string, typeKey string, entryID string, userID string) error {
	contentType, err := s.GetContentType(siteID, typeKey)
	if err != nil {
		return err
	}

	entryUUID, err := parseResourceID(entryID, "entry")
	if err != nil {
		return err
	}

	schema, err := contentType.DecodeSchema()
	if err != nil {
		return err
	}
	sharedKeys := sharedFieldKeys(*contentType, schema)

	return s.changeEntryLifecycle(func(tx *gorm.DB, entry *models.ContentEntry) error {
		var group *models.ContentTranslationGroup
		if len(sharedKeys) > 0 {
			if group, err = lockTranslationGroupOfEntry(tx, siteID, contentType.ID, entryUUID); err != nil {
				return err
			}
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND site_id = ? AND content_type_id = ?", entryUUID, siteID, contentType.ID).First(entry).Error; err != nil {
			return err
		}
		if !entry.IsArchived {
			return nil
		}
		now := time.Now()
		entry.IsArchived = false
		entry.ArchivedAt = nil
		entry.UpdatedAt = now
		// Shared-field edits skip archived translations, so a restored draft
		// catches up here. Otherwise its next save would put the old values
		// back into every other language.
		if group != nil {
			workflow, err := loadWorkflowForContentType(tx, *contentType)
			if err != nil {
				return err
			}
			if _, err := s.syncEntrySharedFields(tx, *contentType, workflow, entry, group.SharedDocument, sharedKeys, userID); err != nil {
				return err
			}
		}
		if err := tx.Save(entry).Error; err != nil {
			return err
		}
		return s.recordEntryEvents(tx, *entry, *contentType, nil, entry.CurrentStageKey, webhooksvc.EventContentRestored)
	})
}

// DeleteContentEntry permanently deletes an archived entry. Without
// allowInUse it returns an InUseError when other entries point at it.
func (s *ContentService) DeleteContentEntry(siteID string, typeKey string, entryID string, allowInUse bool) error {
	contentType, err := s.GetContentType(siteID, typeKey)
	if err != nil {
		return err
	}

	entryUUID, err := parseResourceID(entryID, "entry")
	if err != nil {
		return err
	}

	return s.changeEntryLifecycle(func(tx *gorm.DB, entry *models.ContentEntry) error {
		// Holding the group stops a translation from joining it between the
		// emptiness check below and the commit; deleting the group would
		// cascade to that new entry.
		if _, err := lockTranslationGroupOfEntry(tx, siteID, contentType.ID, entryUUID); err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND site_id = ? AND content_type_id = ?", entryUUID, siteID, contentType.ID).First(entry).Error; err != nil {
			return err
		}
		if !entry.IsArchived {
			return apperror.Invalid("only archived entries can be permanently deleted")
		}
		// A save that links to this entry holds a lock on it until it commits,
		// so under the entry's own lock no new use can be missed.
		if !allowInUse {
			if err := requireUnused(NewContentService(tx).EntryUsage(siteID, []uuid.UUID{entryUUID})); err != nil {
				return err
			}
		}
		// The event describes the entry, so it is recorded while it exists.
		if err := s.recordEntryEvents(tx, *entry, *contentType, nil, entry.CurrentStageKey, webhooksvc.EventContentDeleted); err != nil {
			return err
		}
		if err := tx.Delete(entry).Error; err != nil {
			return err
		}
		return deleteEmptyTranslationGroup(tx, entry.TranslationGroupID)
	})
}

func (s *ContentService) ListArchivedEntries(siteID string, typeKey string, filters ContentEntryListFilters) ([]models.ContentEntry, int64, error) {
	query := s.db.Model(&models.ContentEntry{}).Where("site_id = ? AND is_archived = TRUE", siteID)

	// Optionally scope to a single content type so the content list's Archived
	// tab can paginate one type's archive instead of filtering a single page
	// of the site-wide archive client-side.
	if typeKey != "" {
		query = query.Where(
			"content_type_id IN (?)",
			s.db.Model(&models.ContentType{}).Select("id").Where("site_id = ? AND key = ?", siteID, typeKey),
		)
	}

	return s.listContentPage(query.Preload("ContentType"), filters)
}

func (s *ContentService) PublishScheduledEntries() error {
	now := time.Now()

	var publishErrors []error
	var cursorID uuid.UUID
	var cursorTime time.Time
	for {
		if err := s.db.Statement.Context.Err(); err != nil {
			return errors.Join(append(publishErrors, err)...)
		}
		var due []struct {
			ID          uuid.UUID
			ScheduledAt time.Time
		}
		query := s.db.Model(&models.ContentEntry{}).
			Where("current_stage_key = ? AND scheduled_version_id IS NOT NULL AND scheduled_at IS NOT NULL AND scheduled_at <= ? AND is_archived = FALSE", "scheduled", now)
		if cursorID != uuid.Nil {
			query = query.Where("(scheduled_at, id) > (?, ?)", cursorTime, cursorID)
		}
		if err := query.Select("id", "scheduled_at").Order("scheduled_at ASC, id ASC").Limit(100).Scan(&due).Error; err != nil {
			return errors.Join(append(publishErrors, err)...)
		}
		for _, item := range due {
			entryID := item.ID

			if err := s.db.Statement.Context.Err(); err != nil {
				return errors.Join(append(publishErrors, err)...)
			}
			var publishedSiteID string
			if err := s.db.Transaction(func(tx *gorm.DB) error {
				var scheduledEntry models.ContentEntry
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
					Where("id = ? AND current_stage_key = ? AND scheduled_version_id IS NOT NULL AND scheduled_at IS NOT NULL AND scheduled_at <= ? AND is_archived = FALSE", entryID, "scheduled", now).
					First(&scheduledEntry).Error; err != nil {
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return nil
					}
					return err
				}

				var version models.ContentVersion
				if err := tx.First(&version, "id = ?", *scheduledEntry.ScheduledVersionID).Error; err != nil {
					return err
				}
				if err := goLive(tx, &scheduledEntry, version, now); err != nil {
					return err
				}
				if err := tx.Save(&scheduledEntry).Error; err != nil {
					return err
				}
				publishedSiteID = scheduledEntry.SiteID
				var contentType models.ContentType
				if err := tx.First(&contentType, "id = ?", scheduledEntry.ContentTypeID).Error; err != nil {
					return err
				}
				if err := s.recordEntryEvents(tx, scheduledEntry, contentType, &version, lifecycleStageScheduled, webhooksvc.EventWorkflowStageChange, webhooksvc.EventContentPublished); err != nil {
					return err
				}
				return announcePublicChange(tx, scheduledEntry.SiteID)
			}); err != nil {
				publishErrors = append(publishErrors, fmt.Errorf("publish scheduled entry %s: %w", entryID, err))
			} else if publishedSiteID != "" {
				invalidateLocalPublicResponses(publishedSiteID)
			}
		}

		if len(due) < 100 {
			return errors.Join(publishErrors...)
		}
		cursorID, cursorTime = due[len(due)-1].ID, due[len(due)-1].ScheduledAt
	}
}

func (s *ContentService) assertEntryEditableForSave(entry models.ContentEntry, workflow *models.WorkflowDefinition) error {
	if err := assertEntryNotArchived(entry); err != nil {
		return err
	}
	return assertStageEditable(workflow, entry.CurrentStageKey)
}

// assertEntryNotArchived rejects changes to an archived entry. It is out of
// use until it is restored, and saving it would write its old shared fields
// into translations that are still live.
func assertEntryNotArchived(entry models.ContentEntry) error {
	if entry.IsArchived {
		return apperror.WithCode(apperror.KindConflict, ErrCodeEntryArchived, "this entry is archived; restore it before changing it")
	}
	return nil
}

// assertStageEditable explains which transition an entry in stageKey needs
// before it can be saved, or returns nil when it can be saved as it is.
func assertStageEditable(workflow *models.WorkflowDefinition, stageKey string) error {
	if stageKey == lifecycleStagePublished {
		return &ContentLifecycleError{
			Code:          ErrRevisionRequired.Error(),
			TransitionKey: transitionStartRevision,
			Message:       "Published content requires an explicit start_revision transition before editing",
		}
	}
	if stageKey == lifecycleStageScheduled {
		unscheduleKey := findUnscheduleTransitionKey(workflow)
		return &ContentLifecycleError{
			Code:          ErrUnscheduleRequired.Error(),
			TransitionKey: unscheduleKey,
			Message:       "Scheduled content must be unscheduled before it can be edited",
		}
	}
	for _, stage := range workflow.Stages {
		if stage.Key != stageKey {
			continue
		}
		if stage.IsFinal {
			return &ContentLifecycleError{
				Code:          ErrRevisionRequired.Error(),
				TransitionKey: transitionStartRevision,
				Message:       "Final-stage content requires an explicit revision transition before editing",
			}
		}
		return nil
	}
	return nil
}

func findUnscheduleTransitionKey(workflow *models.WorkflowDefinition) string {
	if workflow == nil {
		return transitionUnschedule
	}
	initial := ""
	for _, stage := range workflow.Stages {
		if stage.IsInitial {
			initial = stage.Key
			break
		}
	}
	for _, transition := range workflow.Transitions {
		if transition.FromStageKey == lifecycleStageScheduled && transition.ToStageKey == initial {
			return transition.Key
		}
	}
	return transitionUnschedule
}
