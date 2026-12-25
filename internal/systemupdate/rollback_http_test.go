package systemupdate

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRollbackApprovalIsBoundToTheSuperAdminWhoReviewedIt(t *testing.T) {
	state := t.TempDir()
	if err := os.Mkdir(filepath.Join(state, "plans"), 0700); err != nil {
		t.Fatal(err)
	}
	plan := RollbackPlan{
		ID: strings.Repeat("a", 32), ActorID: "first-admin",
		SourceVersion: "v2.1.0", TargetVersion: "v2.0.0",
		ExpiresAt: time.Now().Add(time.Minute),
	}
	plan.Digest = rollbackPlanDigest(plan)
	body, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "plans", plan.ID+".json"), body, 0600); err != nil {
		t.Fatal(err)
	}
	agent := &Agent{config: AgentConfig{StateDir: state, CurrentVersion: plan.SourceVersion}, status: Status{Supported: true}}
	requestBody, err := json.Marshal(rollbackApplyRequest{
		PlanID: plan.ID, Digest: plan.Digest, ActorID: "second-admin",
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/rollback/apply", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()
	agent.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("another administrator applied the reviewed plan: HTTP %d: %s", response.Code, response.Body.String())
	}
	if agent.status.Active() {
		t.Fatal("unapproved rollback operation was started")
	}
}

func TestRollbackApplyRetryReturnsTheExistingOperation(t *testing.T) {
	state := t.TempDir()
	if err := os.Mkdir(filepath.Join(state, "plans"), 0700); err != nil {
		t.Fatal(err)
	}
	plan := RollbackPlan{
		ID: strings.Repeat("b", 32), ActorID: "admin",
		SourceVersion: "v2.1.0", TargetVersion: "v2.0.0",
		ExpiresAt: time.Now().Add(time.Minute),
	}
	plan.Digest = rollbackPlanDigest(plan)
	body, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "plans", plan.ID+".json"), body, 0600); err != nil {
		t.Fatal(err)
	}
	agent := &Agent{
		config: AgentConfig{StateDir: state, CurrentVersion: plan.SourceVersion},
		status: Status{Supported: true, Phase: PhaseActivating, OperationID: plan.ID, JobID: "first-job"},
	}
	requestBody, err := json.Marshal(rollbackApplyRequest{
		PlanID: plan.ID, Digest: plan.Digest, ActorID: "admin",
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/rollback/apply", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()
	agent.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted || agent.status.JobID != "first-job" {
		t.Fatalf("duplicate request did not return the existing operation: HTTP %d", response.Code)
	}
	agent.status.Phase = PhaseComplete
	plan.ExpiresAt = time.Now().Add(-time.Minute)
	plan.Digest = rollbackPlanDigest(plan)
	body, err = json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "plans", plan.ID+".json"), body, 0600); err != nil {
		t.Fatal(err)
	}
	requestBody, err = json.Marshal(rollbackApplyRequest{PlanID: plan.ID, Digest: plan.Digest, ActorID: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	response = httptest.NewRecorder()
	agent.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/rollback/apply", bytes.NewReader(requestBody)))
	if response.Code != http.StatusOK || agent.status.JobID != "first-job" {
		t.Fatalf("completed operation retry did not return its prior result: HTTP %d", response.Code)
	}
}
