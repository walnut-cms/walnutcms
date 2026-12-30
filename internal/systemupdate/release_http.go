package systemupdate

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type RecoveryChoice struct {
	OperationID   string    `json:"operation_id"`
	SourceVersion string    `json:"source_version"`
	TimelineID    string    `json:"timeline_id"`
	CreatedAt     time.Time `json:"created_at"`
	VerifiedAt    time.Time `json:"verified_at"`
	OffHost       bool      `json:"off_host"`
}

type ReleaseOptions struct {
	Activations    []ActivationChoice `json:"activations"`
	RecoveryPoints []RecoveryChoice   `json:"recovery_points"`
}

func (a *Agent) handleReleaseOptions(w http.ResponseWriter, r *http.Request) {
	choices, err := a.activationChoices(r.Context())
	if err != nil {
		writeAgentError(w, 503, "release_options_unavailable", err.Error())
		return
	}
	options := ReleaseOptions{Activations: choices, RecoveryPoints: []RecoveryChoice{}}
	entries, err := os.ReadDir(filepath.Join(a.config.StateDir, "recovery"))
	if err != nil && !os.IsNotExist(err) {
		writeAgentError(w, 503, "release_options_unavailable", err.Error())
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !validOperationID(entry.Name()) {
			continue
		}
		body, err := os.ReadFile(filepath.Join(a.config.StateDir, "recovery", entry.Name(), "point.json"))
		if err != nil {
			continue
		}
		var point RecoveryPoint
		if json.Unmarshal(body, &point) != nil || point.OperationID != entry.Name() || point.VerifiedAt.IsZero() || point.OffhostReference == "" {
			continue
		}
		options.RecoveryPoints = append(options.RecoveryPoints, RecoveryChoice{OperationID: point.OperationID, SourceVersion: point.SourceVersion, TimelineID: point.TimelineID, CreatedAt: point.CreatedAt, VerifiedAt: point.VerifiedAt, OffHost: point.StoredOffHost()})
	}
	sort.Slice(options.RecoveryPoints, func(i, j int) bool {
		return options.RecoveryPoints[i].CreatedAt.After(options.RecoveryPoints[j].CreatedAt)
	})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(options)
}

func (a *Agent) handleResume(w http.ResponseWriter, r *http.Request) {
	var input struct {
		OperationID string `json:"operation_id"`
		ActorID     string `json:"actor_id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxAgentRequestBody)).Decode(&input) != nil || input.ActorID == "" {
		writeAgentError(w, 400, "invalid_request", "An operation and authenticated actor are required")
		return
	}
	record, err := a.loadTransition(input.OperationID)
	if err != nil {
		writeAgentError(w, 404, "operation_unavailable", err.Error())
		return
	}
	if record.Phase == "complete" || record.Phase == "canceled" {
		writeAgentError(w, 409, "operation_closed", "This operation has already finished")
		return
	}
	a.mu.Lock()
	if a.status.Active() || (a.status.Phase == PhaseRestoreReview && a.status.OperationID != record.Plan.ID) {
		a.mu.Unlock()
		writeAgentError(w, 409, "update_in_progress", "A release operation is running")
		return
	}
	jobID, err := randomID()
	if err != nil {
		a.mu.Unlock()
		writeAgentError(w, 500, "operation_unavailable", err.Error())
		return
	}
	progressURL, err := a.progressURL(record.Plan.ID)
	if err != nil {
		a.mu.Unlock()
		writeAgentError(w, 500, "operation_unavailable", err.Error())
		return
	}
	a.status = Status{Supported: true, InstallationMode: a.deploymentMode(), CurrentVersion: a.config.CurrentVersion, LatestVersion: record.Plan.TargetVersion, Action: record.Plan.Action, JobID: jobID,
		OperationID: record.Plan.ID, Phase: PhaseStaging, ProgressURL: progressURL, Message: "Resuming the reviewed operation"}
	err = a.persistLocked()
	status := a.status
	a.mu.Unlock()
	if err != nil {
		writeAgentError(w, 500, "operation_unavailable", err.Error())
		return
	}
	go a.runTransition(record.Plan, jobID)
	writeAgentStatus(w, http.StatusAccepted, status)
}

func (a *Agent) handleRestoreConfirm(w http.ResponseWriter, r *http.Request) {
	var input struct {
		OperationID string `json:"operation_id"`
		Digest      string `json:"digest"`
		ActorID     string `json:"actor_id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxAgentRequestBody)).Decode(&input) != nil {
		writeAgentError(w, 400, "invalid_request", "A reviewed restore is required")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.status.Active() || a.status.OperationID != input.OperationID {
		writeAgentError(w, 409, "update_in_progress", "This restore is not the pending operation")
		return
	}
	if err := a.confirmRestore(input.OperationID, input.Digest, input.ActorID); err != nil {
		writeAgentError(w, 409, "restore_review_changed", err.Error())
		return
	}
	// The restore confirmation is durable before execution resumes.
	record, err := a.loadTransition(input.OperationID)
	if err != nil {
		writeAgentError(w, 503, "operation_unavailable", err.Error())
		return
	}
	jobID, err := randomID()
	if err != nil {
		writeAgentError(w, 503, "operation_unavailable", err.Error())
		return
	}
	a.status.JobID = jobID
	a.status.Phase = PhaseFencing
	a.status.Action = "restore"
	a.status.OperationID = input.OperationID
	a.status.Message = "Protecting the current timeline before switching to the confirmed recovery point"
	err = a.persistLocked()
	status := a.status
	if err != nil {
		writeAgentError(w, 503, "operation_unavailable", err.Error())
		return
	}
	go a.runTransition(record.Plan, jobID)
	writeAgentStatus(w, http.StatusAccepted, status)
}

func (c Client) ConfirmRestore(ctx context.Context, id, digest, actor string) (Status, error) {
	body, _ := json.Marshal(map[string]string{"operation_id": id, "digest": digest, "actor_id": actor})
	return c.request(ctx, http.MethodPost, "/v1/recovery/confirm", body)
}

func (c Client) ReleaseOptions(ctx context.Context) (ReleaseOptions, error) {
	code, body, err := c.requestRaw(ctx, http.MethodGet, "/v1/release/options", nil)
	if err != nil {
		return ReleaseOptions{}, err
	}
	if code != http.StatusOK {
		var envelope agentEnvelope
		_ = json.Unmarshal(body, &envelope)
		return ReleaseOptions{}, envelopeClientError(code, envelope.Error)
	}
	var options ReleaseOptions
	err = json.Unmarshal(body, &options)
	return options, err
}

func (c Client) PlanRelease(ctx context.Context, target, feature, recovery, actor string) (RollbackPlan, error) {
	request, _ := json.Marshal(rollbackPlanRequest{TargetVersion: target, Feature: feature, RecoveryPointID: recovery, ActorID: actor})
	code, body, err := c.requestRaw(ctx, http.MethodPost, "/v1/rollback/plan", request)
	if err != nil {
		return RollbackPlan{}, err
	}
	var envelope rollbackPlanEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return RollbackPlan{}, err
	}
	if code != http.StatusOK {
		return RollbackPlan{}, envelopeClientError(code, envelope.Error)
	}
	if envelope.Plan == nil {
		return RollbackPlan{}, envelopeClientError(502, nil)
	}
	return *envelope.Plan, nil
}

func (c Client) ResumeRelease(ctx context.Context, id, actor string) (Status, error) {
	body, _ := json.Marshal(map[string]string{"operation_id": id, "actor_id": actor})
	return c.request(ctx, http.MethodPost, "/v1/release/resume", body)
}

func (a *Agent) handleRestoreCancel(w http.ResponseWriter, r *http.Request) {
	var input struct {
		OperationID string `json:"operation_id"`
		ActorID     string `json:"actor_id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxAgentRequestBody)).Decode(&input) != nil || input.ActorID == "" {
		writeAgentError(w, 400, "invalid_request", "An authenticated actor is required")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.status.Active() || a.status.OperationID != input.OperationID {
		writeAgentError(w, 409, "update_in_progress", "This restore is not awaiting review")
		return
	}
	record, err := a.loadTransition(input.OperationID)
	if err != nil || record.Phase != "restore_review" || record.Restore == nil || record.Restore.ConfirmedAt != nil {
		writeAgentError(w, 409, "restore_review_changed", "Only an unconfirmed isolated restore can be canceled")
		return
	}
	record.LastError = ""
	record.CanceledBy = input.ActorID
	if err := a.saveTransition(&record, "canceled"); err != nil {
		writeAgentError(w, 503, "operation_unavailable", err.Error())
		return
	}
	a.status = Status{Supported: true, InstallationMode: a.deploymentMode(), CurrentVersion: a.config.CurrentVersion, Phase: PhaseIdle, Message: "Current timeline retained. The isolated restore remains available to the operator."}
	if err := a.persistLocked(); err != nil {
		writeAgentError(w, 503, "operation_unavailable", err.Error())
		return
	}
	writeAgentStatus(w, http.StatusOK, a.status)
}

func (c Client) CancelRestore(ctx context.Context, id, actor string) (Status, error) {
	body, _ := json.Marshal(map[string]string{"operation_id": id, "actor_id": actor})
	return c.request(ctx, http.MethodPost, "/v1/recovery/cancel", body)
}
