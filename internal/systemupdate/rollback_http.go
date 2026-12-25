package systemupdate

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/releaseversion"
)

type rollbackPlanRequest struct {
	RecoveryPointID string `json:"recovery_point_id,omitempty"`
	Feature         string `json:"feature,omitempty"`
	TargetVersion   string `json:"target_version"`
	ActorID         string `json:"actor_id"`
}

type rollbackApplyRequest struct {
	PlanID  string `json:"plan_id"`
	Digest  string `json:"digest"`
	ActorID string `json:"actor_id"`
}

type rollbackTargetsEnvelope struct {
	Targets *RollbackTargets `json:"targets,omitempty"`
	Error   *agentError      `json:"error,omitempty"`
}

type rollbackPlanEnvelope struct {
	Plan  *RollbackPlan `json:"plan,omitempty"`
	Error *agentError   `json:"error,omitempty"`
}

func (a *Agent) handleRollbackTargets(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	supported := a.status.Supported
	a.mu.Unlock()
	if !supported {
		writeAgentError(w, http.StatusUnprocessableEntity, "rollback_unsupported", "A configured release controller is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	targets, err := a.rollbackTargets(ctx)
	if err != nil {
		writeAgentError(w, http.StatusServiceUnavailable, "rollback_preflight_failed", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rollbackTargetsEnvelope{Targets: &targets})
}

// handleEarlierReleases lists published releases older than the installed one,
// including releases this database has never run.
func (a *Agent) handleEarlierReleases(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	published, err := a.fetcher.PublishedReleases(ctx)
	if err != nil {
		writeAgentError(w, http.StatusBadGateway, "release_list_unavailable", err.Error())
		return
	}
	a.mu.Lock()
	current := a.config.CurrentVersion
	a.mu.Unlock()
	index := ReleaseIndex{Releases: []PublishedRelease{}}
	for _, release := range published {
		if comparison, err := releaseversion.Compare(release.Version, current); err == nil && comparison < 0 {
			index.Releases = append(index.Releases, release)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(index)
}

func (a *Agent) handleRollbackPlan(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	if !a.status.Supported || a.status.Active() || a.status.Phase == PhaseRestoreReview {
		a.mu.Unlock()
		writeAgentError(w, http.StatusConflict, "rollback_unavailable", "The release controller is unavailable or already busy")
		return
	}
	a.mu.Unlock()
	var request rollbackPlanRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxAgentRequestBody)).Decode(&request); err != nil {
		writeAgentError(w, http.StatusBadRequest, "invalid_request", "A rollback target is required")
		return
	}
	selections := 0
	for _, value := range []string{request.TargetVersion, request.Feature, request.RecoveryPointID} {
		if value != "" {
			selections++
		}
	}
	if selections != 1 || request.ActorID == "" {
		writeAgentError(w, 400, "invalid_request", "Select exactly one release operation and authenticated actor")
		return
	}
	if _, err := releaseversion.Parse(request.TargetVersion); request.Feature == "" && request.RecoveryPointID == "" && err != nil {
		writeAgentError(w, http.StatusBadRequest, "invalid_request", "The rollback target version is invalid")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	var plan RollbackPlan
	var err error
	if request.RecoveryPointID != "" {
		plan, err = a.prepareRestorePlan(ctx, request.RecoveryPointID, request.ActorID)
	} else if request.Feature != "" {
		plan, err = a.prepareActivationPlan(ctx, request.Feature, request.ActorID)
	} else {
		plan, err = a.prepareRollbackPlan(ctx, request.TargetVersion, request.ActorID)
	}
	if err != nil {
		writeAgentError(w, http.StatusUnprocessableEntity, "rollback_blocked", err.Error())
		return
	}
	path := filepath.Join(a.config.StateDir, "plans", plan.ID+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		writeAgentError(w, http.StatusInternalServerError, "rollback_unavailable", err.Error())
		return
	}
	body, err := json.Marshal(plan)
	if err == nil {
		err = writePrivateState(path, body)
	}
	if err != nil {
		writeAgentError(w, http.StatusInternalServerError, "rollback_unavailable", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rollbackPlanEnvelope{Plan: &plan})
}

func (a *Agent) loadRollbackPlan(id string) (RollbackPlan, error) {
	if !validOperationID(id) {
		return RollbackPlan{}, errors.New("rollback plan ID is invalid")
	}
	body, err := os.ReadFile(filepath.Join(a.config.StateDir, "plans", id+".json"))
	if err != nil {
		return RollbackPlan{}, err
	}
	var plan RollbackPlan
	if err := json.Unmarshal(body, &plan); err != nil {
		return RollbackPlan{}, err
	}
	if plan.ID != id || plan.Digest != rollbackPlanDigest(plan) {
		return RollbackPlan{}, errors.New("rollback plan changed")
	}
	return plan, nil
}

func validOperationID(id string) bool {
	decoded, err := hex.DecodeString(id)
	return err == nil && len(decoded) == 16 && strings.ToLower(id) == id
}

func (a *Agent) handleRollbackApply(w http.ResponseWriter, r *http.Request) {
	var request rollbackApplyRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxAgentRequestBody)).Decode(&request); err != nil {
		writeAgentError(w, http.StatusBadRequest, "invalid_request", "A confirmed rollback plan is required")
		return
	}
	plan, err := a.loadRollbackPlan(request.PlanID)
	if err != nil || request.Digest != plan.Digest || request.ActorID == "" || request.ActorID != plan.ActorID {
		writeAgentError(w, http.StatusConflict, "rollback_plan_changed", "The rollback plan expired or changed; review it again")
		return
	}
	if record, err := a.loadTransition(plan.ID); err == nil {
		if record.Phase == "complete" {
			writeAgentStatus(w, http.StatusOK, Status{Supported: true, InstallationMode: a.deploymentMode(), Action: plan.Action, CurrentVersion: plan.TargetVersion, OperationID: plan.ID, Phase: PhaseComplete})
			return
		}
		status := a.CurrentStatus()
		if status.OperationID == plan.ID && status.Active() {
			writeAgentStatus(w, http.StatusAccepted, status)
			return
		}
		writeAgentError(w, http.StatusConflict, "operation_resume_required", "Resume the existing operation; its checkpoint cannot be reset by applying the plan again")
		return
	} else if !errors.Is(err, os.ErrNotExist) {
		writeAgentError(w, http.StatusConflict, "operation_unavailable", "Existing operation history needs repair; it cannot be overwritten")
		return
	}
	jobID, err := randomID()
	if err != nil {
		writeAgentError(w, http.StatusInternalServerError, "rollback_unavailable", "Could not create the rollback operation")
		return
	}
	now := time.Now().UTC()
	progressURL, err := a.progressURL(plan.ID)
	if err != nil {
		writeAgentError(w, http.StatusInternalServerError, "rollback_unavailable", err.Error())
		return
	}
	a.mu.Lock()
	if a.status.OperationID == plan.ID && (a.status.Active() || a.status.Phase == PhaseComplete) {
		status := a.status
		a.mu.Unlock()
		code := http.StatusAccepted
		if status.Phase == PhaseComplete {
			code = http.StatusOK
		}
		writeAgentStatus(w, code, status)
		return
	}
	if now.After(plan.ExpiresAt) {
		a.mu.Unlock()
		writeAgentError(w, http.StatusConflict, "rollback_plan_changed", "The rollback plan expired; review it again")
		return
	}
	if !a.status.Supported || a.status.Active() || a.status.Phase == PhaseChecking || a.status.Phase == PhaseRestoreReview {
		a.mu.Unlock()
		writeAgentError(w, http.StatusConflict, "update_in_progress", "Another release operation is in progress")
		return
	}
	if a.config.CurrentVersion != plan.SourceVersion {
		a.mu.Unlock()
		writeAgentError(w, http.StatusConflict, "rollback_plan_changed", "The installed application version changed")
		return
	}
	previous := a.status
	a.status = Status{
		Supported: true, InstallationMode: a.deploymentMode(), Action: plan.Action,
		CurrentVersion: plan.SourceVersion, LatestVersion: plan.TargetVersion,
		Phase: PhaseStaging, JobID: jobID, OperationID: plan.ID,
		ProgressURL: progressURL,
		Message:     "Downloading and checking the signed release", StartedAt: &now,
		DatabaseBackupRequired: true,
	}
	status := a.status
	if err := a.persistLocked(); err != nil {
		a.status = previous
		a.mu.Unlock()
		writeAgentError(w, http.StatusInternalServerError, "rollback_unavailable", fmt.Sprintf("persist rollback operation: %v", err))
		return
	}
	a.mu.Unlock()
	if err := a.createTransition(TransitionRecord{Plan: plan}); err != nil {
		a.fail(jobID, err)
		writeAgentError(w, http.StatusInternalServerError, "rollback_unavailable", "Could not persist the approved operation")
		return
	}
	go a.runTransition(plan, jobID)
	writeAgentStatus(w, http.StatusAccepted, status)
}
