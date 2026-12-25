package integration

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

var editorialRoles = []string{"editor", "admin", "super_admin"}

// editorialWorkflowInput is the default editorial workflow, optionally with a
// custom legal review stage between review and publishing.
func editorialWorkflowInput(withLegalReview bool) services.WorkflowDefinitionInput {
	stages := []services.WorkflowStageInput{
		{Key: "draft", Name: "Draft", Position: 0, IsInitial: true},
		{Key: "in_review", Name: "In review", Position: 1},
		{Key: "scheduled", Name: "Scheduled", Position: 3},
		{Key: "published", Name: "Published", Position: 4, IsFinal: true},
	}
	transitions := []services.WorkflowTransitionInput{
		{Key: "submit_for_review", Name: "Submit for review", FromStageKey: "draft", ToStageKey: "in_review", AllowedRoles: []string{"author", "editor", "admin", "super_admin"}},
		{Key: "request_changes", Name: "Request changes", FromStageKey: "in_review", ToStageKey: "draft", AllowedRoles: editorialRoles},
		{Key: "schedule_from_review", Name: "Schedule", FromStageKey: "in_review", ToStageKey: "scheduled", AllowedRoles: editorialRoles, RequiresSchedule: true},
		{Key: "publish_from_review", Name: "Publish", FromStageKey: "in_review", ToStageKey: "published", AllowedRoles: editorialRoles},
		{Key: "unschedule", Name: "Unschedule and edit", FromStageKey: "scheduled", ToStageKey: "draft", AllowedRoles: editorialRoles},
		{Key: "start_revision", Name: "Start revision", FromStageKey: "published", ToStageKey: "draft", AllowedRoles: []string{"author", "editor", "admin", "super_admin"}},
	}
	if withLegalReview {
		stages = append(stages, services.WorkflowStageInput{Key: "legal_review", Name: "Legal review", Position: 2})
		transitions = append(transitions,
			services.WorkflowTransitionInput{Key: "send_to_legal", Name: "Send to legal", FromStageKey: "in_review", ToStageKey: "legal_review", AllowedRoles: editorialRoles},
			services.WorkflowTransitionInput{Key: "publish_from_legal", Name: "Publish", FromStageKey: "legal_review", ToStageKey: "published", AllowedRoles: editorialRoles},
		)
	}
	return services.WorkflowDefinitionInput{
		Key:         "editorial_default",
		Name:        "Editorial workflow",
		Description: "Default editorial workflow",
		Stages:      stages,
		Transitions: transitions,
	}
}

func saveWorkflows(t *testing.T, env *testsupport.TestEnv, actor *models.User, inputs ...services.WorkflowDefinitionInput) int {
	t.Helper()
	response := env.Request(t, http.MethodPut, "/api/admin/site-1/workflows", inputs, actor)
	if response.Code != http.StatusOK && response.Code != http.StatusConflict {
		t.Fatalf("unexpected workflow save response %d: %s", response.Code, response.Body.String())
	}
	return response.Code
}

func workflowStageKeys(t *testing.T, env *testsupport.TestEnv, workflowKey string) []string {
	t.Helper()
	var keys []string
	if err := env.DB.Model(&models.WorkflowStage{}).
		Joins("JOIN workflow_definitions ON workflow_definitions.id = workflow_stages.workflow_definition_id").
		Where("workflow_definitions.site_id = ? AND workflow_definitions.key = ?", "site-1", workflowKey).
		Order("workflow_stages.key ASC").
		Pluck("workflow_stages.key", &keys).Error; err != nil {
		t.Fatalf("load workflow stages: %v", err)
	}
	return keys
}

func TestStartupKeepsEditedDefaultWorkflowAndTaxonomies(t *testing.T) {
	env, fixtures := setupSeed(t)

	if code := saveWorkflows(t, env, &fixtures.SuperAdmin, editorialWorkflowInput(true)); code != http.StatusOK {
		t.Fatalf("expected default workflow edit to save, got %d", code)
	}
	renameCategories := env.Request(t, http.MethodPut, "/api/admin/site-1/taxonomies/categories", services.TaxonomyInput{
		Name: "Sections", Description: "Newsroom sections", Mode: string(models.TaxonomyModeHierarchical),
	}, &fixtures.SuperAdmin)
	if renameCategories.Code != http.StatusOK {
		t.Fatalf("expected taxonomy rename to save, got %d: %s", renameCategories.Code, renameCategories.Body.String())
	}

	if err := services.BootstrapAllSites(env.DB); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	if stages := strings.Join(workflowStageKeys(t, env, "editorial_default"), ","); !strings.Contains(stages, "legal_review") {
		t.Fatalf("startup bootstrap reverted the edited default workflow, stages now %s", stages)
	}
	var categories models.TaxonomyDefinition
	if err := env.DB.First(&categories, "site_id = ? AND key = ?", "site-1", "categories").Error; err != nil {
		t.Fatalf("load categories: %v", err)
	}
	if categories.Name != "Sections" || categories.Description != "Newsroom sections" || !categories.IsSystem {
		t.Fatalf("startup bootstrap reverted the edited system taxonomy: %+v", categories)
	}
}

func TestWorkflowChangesCannotStrandEntriesInRemovedStages(t *testing.T) {
	env, fixtures := setupSeed(t)

	lean := services.WorkflowDefinitionInput{
		Key:  "lean",
		Name: "Lean",
		Stages: []services.WorkflowStageInput{
			{Key: "draft", Name: "Draft", Position: 0, IsInitial: true},
			{Key: "published", Name: "Published", Position: 1, IsFinal: true},
		},
		Transitions: []services.WorkflowTransitionInput{
			{Key: "publish", Name: "Publish", FromStageKey: "draft", ToStageKey: "published", AllowedRoles: editorialRoles},
			{Key: "start_revision", Name: "Start revision", FromStageKey: "published", ToStageKey: "draft", AllowedRoles: editorialRoles},
		},
	}
	if code := saveWorkflows(t, env, &fixtures.SuperAdmin, editorialWorkflowInput(true), lean); code != http.StatusOK {
		t.Fatalf("expected workflows to save, got %d", code)
	}

	memoType := services.ContentTypeInput{
		Key: "memo", Name: "Memo", TitleField: "title", SlugField: "title", WorkflowKey: "editorial_default",
		Schema: models.JSONMap{"fields": []interface{}{
			map[string]interface{}{"key": "title", "label": "Title", "type": "text", "required": true},
		}},
	}
	createType := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", memoType, &fixtures.SuperAdmin)
	if createType.Code != http.StatusCreated {
		t.Fatalf("expected memo type creation, got %d: %s", createType.Code, createType.Body.String())
	}

	createEntry := env.Request(t, http.MethodPost, "/api/admin/site-1/content/memo", map[string]interface{}{
		"slug":              "contract-review",
		"document":          map[string]interface{}{"title": "Contract review"},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.SuperAdmin)
	if createEntry.Code != http.StatusCreated {
		t.Fatalf("expected memo entry creation, got %d: %s", createEntry.Code, createEntry.Body.String())
	}
	var entry struct {
		Data struct {
			Entry struct {
				ID string `json:"id"`
			} `json:"entry"`
			DraftVersion struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, createEntry, &entry)
	for _, transition := range []string{"submit_for_review", "send_to_legal"} {
		response := env.Request(t, http.MethodPost, "/api/admin/site-1/content/memo/"+entry.Data.Entry.ID+"/transitions/"+transition, map[string]string{
			"base_version_id": entry.Data.DraftVersion.ID,
		}, &fixtures.SuperAdmin)
		if response.Code != http.StatusOK {
			t.Fatalf("expected %s to succeed, got %d: %s", transition, response.Code, response.Body.String())
		}
		testsupport.DecodeJSON(t, response, &entry)
	}

	removeStage := env.Request(t, http.MethodPut, "/api/admin/site-1/workflows", []services.WorkflowDefinitionInput{editorialWorkflowInput(false)}, &fixtures.SuperAdmin)
	if removeStage.Code != http.StatusConflict || !strings.Contains(removeStage.Body.String(), "legal_review (1)") {
		t.Fatalf("expected removing an occupied stage to be rejected, got %d: %s", removeStage.Code, removeStage.Body.String())
	}
	if stages := strings.Join(workflowStageKeys(t, env, "editorial_default"), ","); !strings.Contains(stages, "legal_review") {
		t.Fatalf("rejected workflow save still removed the stage, stages now %s", stages)
	}

	memoType.WorkflowKey = "lean"
	switchWorkflow := env.Request(t, http.MethodPut, "/api/admin/site-1/content-types/memo", memoType, &fixtures.SuperAdmin)
	if switchWorkflow.Code != http.StatusConflict || !strings.Contains(switchWorkflow.Body.String(), "legal_review (1)") {
		t.Fatalf("expected switching to a workflow without legal_review to be rejected, got %d: %s", switchWorkflow.Code, switchWorkflow.Body.String())
	}

	publish := env.Request(t, http.MethodPost, "/api/admin/site-1/content/memo/"+entry.Data.Entry.ID+"/transitions/publish_from_legal", map[string]string{
		"base_version_id": entry.Data.DraftVersion.ID,
	}, &fixtures.SuperAdmin)
	if publish.Code != http.StatusOK {
		t.Fatalf("expected publish_from_legal to succeed, got %d: %s", publish.Code, publish.Body.String())
	}
	if code := saveWorkflows(t, env, &fixtures.SuperAdmin, editorialWorkflowInput(false)); code != http.StatusOK {
		t.Fatalf("expected removing the now-empty stage to save, got %d", code)
	}
	switchWorkflow = env.Request(t, http.MethodPut, "/api/admin/site-1/content-types/memo", memoType, &fixtures.SuperAdmin)
	if switchWorkflow.Code != http.StatusOK {
		t.Fatalf("expected workflow switch to succeed once entries fit, got %d: %s", switchWorkflow.Code, switchWorkflow.Body.String())
	}
}

func TestTransitionsIntoScheduledMustRequireASchedule(t *testing.T) {
	env, fixtures := setupSeed(t)

	workflow := editorialWorkflowInput(false)
	for index := range workflow.Transitions {
		if workflow.Transitions[index].Key == "schedule_from_review" {
			workflow.Transitions[index].RequiresSchedule = false
		}
	}
	response := env.Request(t, http.MethodPut, "/api/admin/site-1/workflows", []services.WorkflowDefinitionInput{workflow}, &fixtures.SuperAdmin)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "schedule_from_review targets scheduled and must require a schedule") {
		t.Fatalf("expected a scheduled transition without a schedule to be rejected, got %d: %s", response.Code, response.Body.String())
	}
	if code := saveWorkflows(t, env, &fixtures.SuperAdmin, editorialWorkflowInput(false)); code != http.StatusOK {
		t.Fatalf("expected the workflow to save once the transition requires a schedule, got %d", code)
	}
}

// New entries start in the initial stage with only a draft version, so a
// workflow whose initial stage is published would create entries marked
// published with nothing published.
func TestWorkflowInitialStageMustBeADraftStage(t *testing.T) {
	env, fixtures := setupSeed(t)

	publishedOnly := services.WorkflowDefinitionInput{
		Key:  "published_only",
		Name: "Published only",
		Stages: []services.WorkflowStageInput{
			{Key: "published", Name: "Published", Position: 0, IsInitial: true, IsFinal: true},
		},
		Transitions: []services.WorkflowTransitionInput{
			{Key: "start_revision", Name: "Start revision", FromStageKey: "published", ToStageKey: "published", AllowedRoles: editorialRoles},
		},
	}
	response := env.Request(t, http.MethodPut, "/api/admin/site-1/workflows", []services.WorkflowDefinitionInput{editorialWorkflowInput(false), publishedOnly}, &fixtures.SuperAdmin)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "initial stage cannot be published") {
		t.Fatalf("expected a published initial stage to be rejected, got %d: %s", response.Code, response.Body.String())
	}
	if stages := workflowStageKeys(t, env, "published_only"); len(stages) != 0 {
		t.Fatalf("expected the rejected workflow not to be saved, found stages %v", stages)
	}
}

// A transition checks its rules against the workflow it loaded before its
// transaction. A workflow save that lands in between must fail the
// transition, even when the destination stage still exists.
func TestTransitionFailsWhenWorkflowChangesBeforeItCommits(t *testing.T) {
	env, fixtures := setupSeed(t)

	createType := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", services.ContentTypeInput{
		Key: "memo", Name: "Memo", TitleField: "title", SlugField: "title", WorkflowKey: "editorial_default",
		Schema: models.JSONMap{"fields": []interface{}{
			map[string]interface{}{"key": "title", "label": "Title", "type": "text", "required": true},
		}},
	}, &fixtures.SuperAdmin)
	if createType.Code != http.StatusCreated {
		t.Fatalf("expected memo type creation, got %d: %s", createType.Code, createType.Body.String())
	}
	createEntry := env.Request(t, http.MethodPost, "/api/admin/site-1/content/memo", map[string]interface{}{
		"slug":              "budget",
		"document":          map[string]interface{}{"title": "Budget"},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if createEntry.Code != http.StatusCreated {
		t.Fatalf("expected memo entry creation, got %d: %s", createEntry.Code, createEntry.Body.String())
	}
	var entry struct {
		Data struct {
			Entry struct {
				ID string `json:"id"`
			} `json:"entry"`
			DraftVersion struct {
				ID string `json:"id"`
			} `json:"draft_version"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, createEntry, &entry)

	// Holding the entry row stalls the transition after it has loaded and
	// checked the workflow, before its transaction locks the workflow.
	holder := env.DB.Begin()
	defer holder.Rollback()
	if err := holder.Exec("SELECT id FROM content_entries WHERE id = ? FOR UPDATE", entry.Data.Entry.ID).Error; err != nil {
		t.Fatalf("lock entry: %v", err)
	}

	transitioned := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		transitioned <- env.Request(t, http.MethodPost, "/api/admin/site-1/content/memo/"+entry.Data.Entry.ID+"/transitions/submit_for_review", map[string]string{
			"base_version_id": entry.Data.DraftVersion.ID,
		}, &fixtures.Author)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting int64
		if err := env.DB.Raw(`SELECT COUNT(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND query ILIKE '%content_entries%'`).Scan(&waiting).Error; err != nil {
			t.Fatalf("inspect lock waits: %v", err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("transition did not wait on the held entry row")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Authors may no longer submit; the in_review stage stays.
	workflow := editorialWorkflowInput(false)
	for index := range workflow.Transitions {
		if workflow.Transitions[index].Key == "submit_for_review" {
			workflow.Transitions[index].AllowedRoles = editorialRoles
		}
	}
	if code := saveWorkflows(t, env, &fixtures.SuperAdmin, workflow); code != http.StatusOK {
		t.Fatalf("expected workflow save, got %d", code)
	}
	holder.Rollback()

	var response *httptest.ResponseRecorder
	select {
	case response = <-transitioned:
	case <-time.After(5 * time.Second):
		t.Fatal("transition did not finish after the entry row was released")
	}
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "workflow_changed") {
		t.Fatalf("expected the transition to fail with workflow_changed, got %d: %s", response.Code, response.Body.String())
	}
	var stored models.ContentEntry
	if err := env.DB.First(&stored, "id = ?", entry.Data.Entry.ID).Error; err != nil {
		t.Fatalf("load entry: %v", err)
	}
	if stored.CurrentStageKey != "draft" {
		t.Fatalf("expected the entry to stay in draft, got %s", stored.CurrentStageKey)
	}
}
