package services

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
)

// recordWebhookEvent records one event. data runs only if the site has a
// webhook for it.
func (s *ContentService) recordWebhookEvent(tx *gorm.DB, eventType, siteID, aggregateType, aggregateID string, data func() models.JSONMap) error {
	return s.webhookRecorder.Record(tx, siteID, []string{eventType}, func() ([]webhooksvc.DomainEvent, error) {
		return []webhooksvc.DomainEvent{{
			Type: eventType, AggregateType: aggregateType, AggregateID: aggregateID,
			Data: data(), OccurredAt: time.Now().UTC(),
		}}, nil
	})
}

func (s *ContentService) recordEntryEvents(tx *gorm.DB, entry models.ContentEntry, contentType models.ContentType, version *models.ContentVersion, previousStage string, eventTypes ...string) error {
	return s.webhookRecorder.Record(tx, entry.SiteID, eventTypes, func() ([]webhooksvc.DomainEvent, error) {
		data, err := s.contentWebhookData(tx, entry, contentType, version, previousStage)
		if err != nil {
			return nil, err
		}
		events := make([]webhooksvc.DomainEvent, 0, len(eventTypes))
		for _, eventType := range eventTypes {
			events = append(events, webhooksvc.DomainEvent{
				Type: eventType, AggregateType: "content_entry", AggregateID: entry.ID.String(),
				Data: data, OccurredAt: time.Now().UTC(),
			})
		}
		return events, nil
	})
}

func contentTypeWebhookData(contentType models.ContentType) models.JSONMap {
	return models.JSONMap{
		"id": contentType.ID.String(), "key": contentType.Key, "name": contentType.Name,
		"description": contentType.Description, "schema": cloneJSONMap(contentType.Schema),
		"title_field": contentType.TitleField, "slug_field": contentType.SlugField,
		"is_public": contentType.IsPublic, "is_localized": contentType.IsLocalized,
		"is_single": contentType.IsSingle, "bylines_enabled": contentType.BylinesEnabled,
		"preview_path": contentType.PreviewPath, "workflow_id": contentType.WorkflowDefinitionID,
		"updated_at": contentType.UpdatedAt,
	}
}

func (s *ContentService) contentWebhookData(tx *gorm.DB, entry models.ContentEntry, contentType models.ContentType, version *models.ContentVersion, previousStage string) (models.JSONMap, error) {
	data := models.JSONMap{
		"id": entry.ID.String(), "content_type_id": contentType.ID.String(),
		"content_type_key": contentType.Key, "slug": entry.Slug,
		"locale": entry.LocaleCode, "translation_group_id": entry.TranslationGroupID.String(),
		"display_title": entry.DisplayTitle, "previous_stage_key": previousStage,
		"current_stage_key": entry.CurrentStageKey, "published_at": entry.PublishedAt,
		"last_published_at": entry.LastPublishedAt,
		"scheduled_at":      entry.ScheduledAt, "archived_at": entry.ArchivedAt,
		"author_id":  entry.AuthorID,
		"created_at": entry.CreatedAt, "updated_at": entry.UpdatedAt,
	}
	if version == nil {
		versionID := entry.DraftVersionID
		if entry.PublishedVersionID != nil && entry.CurrentStageKey == "published" {
			versionID = entry.PublishedVersionID
		}
		if versionID != nil {
			var loaded models.ContentVersion
			if err := tx.First(&loaded, "id = ?", *versionID).Error; err != nil {
				return nil, err
			}
			version = &loaded
		}
	}
	if version == nil {
		data["taxonomies"] = models.JSONMap{}
		data["document"] = models.JSONMap{}
		return data, nil
	}
	data["version"] = version.VersionNumber
	data["document"] = cloneJSONMap(version.Document)

	type taxonomyRow struct {
		TaxonomyKey string
		ID          string
		Slug        string
	}
	var rows []taxonomyRow
	if err := tx.Table("content_version_terms cvt").
		Select("td.key AS taxonomy_key, tt.id::text AS id, tt.slug").
		Joins("JOIN taxonomy_terms tt ON tt.id = cvt.taxonomy_term_id").
		Joins("JOIN taxonomy_definitions td ON td.id = cvt.taxonomy_definition_id").
		Where("cvt.content_version_id = ?", version.ID).
		Order("td.key, tt.slug").Scan(&rows).Error; err != nil {
		return nil, err
	}
	taxonomies := models.JSONMap{}
	for _, row := range rows {
		items, _ := taxonomies[row.TaxonomyKey].([]map[string]string)
		items = append(items, map[string]string{"id": row.ID, "slug": row.Slug})
		taxonomies[row.TaxonomyKey] = items
	}
	data["taxonomies"] = taxonomies
	return data, nil
}

func jsonMapFromValue(value any) models.JSONMap {
	encoded, err := json.Marshal(value)
	if err != nil {
		return models.JSONMap{}
	}
	var result models.JSONMap
	if err := json.Unmarshal(encoded, &result); err != nil {
		return models.JSONMap{}
	}
	return result
}
