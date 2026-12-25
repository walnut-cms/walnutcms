package webhooks

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/walnut-cms/walnutcms/internal/models"
)

func testEvent() *models.WebhookOutboxEvent {
	actorID := uuid.NewString()
	return &models.WebhookOutboxEvent{
		ID: uuid.New(), SiteID: "site-1", EventType: EventContentPublished,
		APIVersion: models.WebhookAPIVersion, AggregateType: "content_entry",
		AggregateID: uuid.NewString(), ActorType: "user", ActorID: &actorID,
		Source: "admin_api", CorrelationID: "request-1", OccurredAt: time.Now().UTC(),
		Data: models.JSONMap{
			"id": "entry-1", "content_type_key": "article", "version": 4,
			"previous_stage_key": "draft", "current_stage_key": "published",
			"document": models.JSONMap{"title": "Hello", "private": "not special"},
		},
	}
}

func TestPreparedPayloadSizeLimit(t *testing.T) {
	_, err := marshalPreparedPayload(models.JSONMap{"value": strings.Repeat("x", (2<<20)+1)})
	if err == nil {
		t.Fatal("payload larger than 2 MiB was accepted")
	}
}

func TestMatchesFilters(t *testing.T) {
	event := testEvent()
	if !MatchesFilters(event, Filters{
		ContentTypeKeys: []string{"page", "article"},
		ToStageKeys:     []string{"published"},
		ActorTypes:      []string{"system", "user"},
		Sources:         []string{"admin_api"},
	}) {
		t.Fatal("OR-within and AND-between filter should match")
	}
	if MatchesFilters(event, Filters{AssetMIMETypes: []string{"image/png"}}) {
		t.Fatal("event missing a configured property should not match")
	}
	if MatchesFilters(event, Filters{
		ContentTypeKeys: []string{"article"}, Sources: []string{"scheduler"},
	}) {
		t.Fatal("configured dimensions must combine with AND")
	}
}

func TestBuildPayloadModes(t *testing.T) {
	event := testEvent()
	full, err := BuildPayload(event, &models.WebhookEndpoint{PayloadMode: models.WebhookPayloadFull})
	if err != nil {
		t.Fatal(err)
	}
	if full["id"] == "" || full["type"] != EventContentPublished {
		t.Fatal("stable envelope fields missing")
	}
	fullData := full["data"].(models.JSONMap)
	if _, ok := fullData["document"]; !ok {
		t.Fatal("full payload omitted document")
	}

	minimal, err := BuildPayload(event, &models.WebhookEndpoint{PayloadMode: models.WebhookPayloadMinimal})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := minimal["data"].(models.JSONMap)["document"]; ok {
		t.Fatal("minimal payload included document")
	}

	customEndpoint := &models.WebhookEndpoint{
		PayloadMode: models.WebhookPayloadCustom,
		PayloadMappings: mappingsToMap([]PayloadMapping{
			{TargetPath: "content.title", Kind: "source", SourcePath: "/data/document/title"},
			{TargetPath: "deployment.environment", Kind: "literal", Literal: "production"},
			{TargetPath: "missing", Kind: "source", SourcePath: "/data/document/absent"},
		}),
	}
	custom, err := BuildPayload(event, customEndpoint)
	if err != nil {
		t.Fatal(err)
	}
	data := custom["data"].(models.JSONMap)
	if _, ok := data["missing"]; ok {
		t.Fatal("missing source value should be omitted")
	}
	content, ok := data["content"].(models.JSONMap)
	if !ok || content["title"] != "Hello" {
		t.Fatal("source mapping failed")
	}
}
