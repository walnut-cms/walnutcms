package webhooks

import "sort"

const (
	EventContentCreated      = "content.entry.created"
	EventContentUpdated      = "content.entry.updated"
	EventContentDeleted      = "content.entry.deleted"
	EventContentArchived     = "content.entry.archived"
	EventContentRestored     = "content.entry.restored"
	EventContentScheduled    = "content.entry.scheduled"
	EventContentUnscheduled  = "content.entry.unscheduled"
	EventContentPublished    = "content.entry.published"
	EventWorkflowStageChange = "workflow.stage.changed"
	EventAssetCreated        = "asset.created"
	EventAssetUpdated        = "asset.updated"
	EventAssetMoved          = "asset.moved"
	EventAssetDeleted        = "asset.deleted"
	EventContentTypeCreated  = "content_type.created"
	EventContentTypeUpdated  = "content_type.updated"
	EventContentTypeDeleted  = "content_type.deleted"
	EventWorkflowUpdated     = "workflow.definition.updated"
)

type EventDefinition struct {
	Type        string   `json:"type"`
	Label       string   `json:"label"`
	Group       string   `json:"group"`
	HighVolume  bool     `json:"high_volume,omitempty"`
	FilterKeys  []string `json:"filter_keys"`
	SourcePaths []string `json:"source_paths"`
}

var eventDefinitions = map[string]EventDefinition{
	EventContentCreated:      contentEvent(EventContentCreated, "Entry created", false),
	EventContentUpdated:      contentEvent(EventContentUpdated, "Entry updated", true),
	EventContentDeleted:      contentEvent(EventContentDeleted, "Entry deleted", false),
	EventContentArchived:     contentEvent(EventContentArchived, "Entry archived", false),
	EventContentRestored:     contentEvent(EventContentRestored, "Entry restored", false),
	EventContentScheduled:    contentEvent(EventContentScheduled, "Entry scheduled", false),
	EventContentUnscheduled:  contentEvent(EventContentUnscheduled, "Entry unscheduled", false),
	EventContentPublished:    contentEvent(EventContentPublished, "Entry published", false),
	EventWorkflowStageChange: contentEvent(EventWorkflowStageChange, "Workflow stage changed", false),
	EventAssetCreated:        assetEvent(EventAssetCreated, "Asset created"),
	EventAssetUpdated:        assetEvent(EventAssetUpdated, "Asset updated"),
	EventAssetMoved:          assetEvent(EventAssetMoved, "Asset moved"),
	EventAssetDeleted:        assetEvent(EventAssetDeleted, "Asset deleted"),
	EventContentTypeCreated:  schemaEvent(EventContentTypeCreated, "Content type created", "Content schema"),
	EventContentTypeUpdated:  schemaEvent(EventContentTypeUpdated, "Content type updated", "Content schema"),
	EventContentTypeDeleted:  schemaEvent(EventContentTypeDeleted, "Content type deleted", "Content schema"),
	EventWorkflowUpdated:     schemaEvent(EventWorkflowUpdated, "Workflow definition updated", "Workflows"),
}

func contentEvent(eventType, label string, highVolume bool) EventDefinition {
	return EventDefinition{
		Type:       eventType,
		Label:      label,
		Group:      "Content",
		HighVolume: highVolume,
		FilterKeys: []string{"content_type_keys", "from_stage_keys", "to_stage_keys", "actor_types", "actor_ids", "sources"},
		SourcePaths: []string{
			"/data/id", "/data/content_type_id", "/data/content_type_key",
			"/data/slug", "/data/display_title", "/data/version",
			"/data/previous_stage_key", "/data/current_stage_key",
			"/data/published_at", "/data/last_published_at", "/data/scheduled_at", "/data/archived_at",
			"/data/author_id",
			"/data/created_at", "/data/updated_at", "/data/document", "/data/taxonomies",
		},
	}
}

func assetEvent(eventType, label string) EventDefinition {
	return EventDefinition{
		Type:       eventType,
		Label:      label,
		Group:      "Assets",
		FilterKeys: []string{"asset_mime_types", "actor_types", "actor_ids", "sources"},
		SourcePaths: []string{
			"/data/id", "/data/filename", "/data/url", "/data/mime_type",
			"/data/size_bytes", "/data/width", "/data/height", "/data/alt_text",
			"/data/caption", "/data/folder_id", "/data/created_at",
		},
	}
}

func schemaEvent(eventType, label, group string) EventDefinition {
	return EventDefinition{
		Type:        eventType,
		Label:       label,
		Group:       group,
		FilterKeys:  []string{"actor_types", "actor_ids", "sources"},
		SourcePaths: []string{"/data/id", "/data/key", "/data/name", "/data/description", "/data/schema", "/data/workflow"},
	}
}

func IsKnownEventType(value string) bool {
	_, ok := eventDefinitions[value]
	return ok
}

func EventDefinitions() []EventDefinition {
	result := make([]EventDefinition, 0, len(eventDefinitions))
	for _, definition := range eventDefinitions {
		result = append(result, definition)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Group == result[j].Group {
			return result[i].Type < result[j].Type
		}
		return result[i].Group < result[j].Group
	})
	return result
}

func EventDefinitionFor(eventType string) (EventDefinition, bool) {
	definition, ok := eventDefinitions[eventType]
	return definition, ok
}
