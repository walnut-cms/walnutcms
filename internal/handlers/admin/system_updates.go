package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/systemupdate"
)

const updateRequestTimeout = 30 * time.Second

func (h *Handler) GetSystemUpdate(w http.ResponseWriter, r *http.Request) {
	client := systemupdate.ApplicationClient()
	ctx, cancel := context.WithTimeout(r.Context(), updateRequestTimeout)
	defer cancel()
	status, err := client.Status(ctx)
	if err != nil {
		unavailable := client.UnavailableStatus("The privileged host updater is not installed or unavailable. Run the official installer repair command on the host.")
		if unavailable.InstallationMode == "native" {
			w.Header().Set("Retry-After", "2")
			response.Error(w, http.StatusServiceUnavailable, "update_agent_unavailable", "The privileged host updater is temporarily unavailable. Retrying automatically.")
			return
		}
		response.JSON(w, http.StatusOK, unavailable)
		return
	}
	response.JSON(w, http.StatusOK, status)
}

func (h *Handler) CheckSystemUpdate(w http.ResponseWriter, r *http.Request) {
	client := systemupdate.ApplicationClient()
	ctx, cancel := context.WithTimeout(r.Context(), updateRequestTimeout)
	defer cancel()
	status, err := client.Check(ctx)
	if err != nil {
		writeSystemUpdateError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, status)
}

func (h *Handler) ApplySystemUpdate(w http.ResponseWriter, r *http.Request) {
	request, err := systemupdate.DecodeApplyRequest(r.Body)
	if err != nil {
		response.Error(w, http.StatusBadRequest, "invalid_request", "A confirmed update version is required")
		return
	}
	client := systemupdate.ApplicationClient()
	ctx, cancel := context.WithTimeout(r.Context(), updateRequestTimeout)
	defer cancel()
	status, err := client.Apply(ctx, request.ExpectedVersion)
	if err != nil {
		writeSystemUpdateError(w, err)
		return
	}
	auditLog(r, "apply_update", "system_update", status.JobID, "", nil, map[string]interface{}{
		"from_version": status.CurrentVersion,
		"to_version":   status.LatestVersion,
		"job_id":       status.JobID,
	})
	response.JSON(w, http.StatusAccepted, status)
}

func (h *Handler) GetRollbackTargets(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	targets, err := systemupdate.ApplicationClient().RollbackTargets(ctx)
	if err != nil {
		writeSystemUpdateError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, targets)
}

func (h *Handler) GetEarlierReleases(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	index, err := systemupdate.ApplicationClient().EarlierReleases(ctx)
	if err != nil {
		writeSystemUpdateError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, index.Releases)
}

func (h *Handler) CreateRollbackPlan(w http.ResponseWriter, r *http.Request) {
	actor := middleware.GetUser(r.Context())
	if actor == nil {
		response.Error(w, http.StatusUnauthorized, "authentication_required", "Super admin authentication is required")
		return
	}
	var input struct {
		TargetVersion   string `json:"target_version"`
		Feature         string `json:"feature"`
		RecoveryPointID string `json:"recovery_point_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || (input.TargetVersion == "" && input.Feature == "" && input.RecoveryPointID == "") {
		response.Error(w, http.StatusBadRequest, "invalid_request", "A rollback target is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	plan, err := systemupdate.ApplicationClient().PlanRelease(ctx, input.TargetVersion, input.Feature, input.RecoveryPointID, actor.ID)
	if err != nil {
		writeSystemUpdateError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, plan)
}

func (h *Handler) GetReleaseOptions(w http.ResponseWriter, r *http.Request) {
	options, err := systemupdate.ApplicationClient().ReleaseOptions(r.Context())
	if err != nil {
		writeSystemUpdateError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, options)
}

func (h *Handler) ConfirmRecoveryRestore(w http.ResponseWriter, r *http.Request) {
	actor := middleware.GetUser(r.Context())
	if actor == nil {
		response.Error(w, 401, "authentication_required", "Super admin authentication is required")
		return
	}
	var input struct {
		OperationID string `json:"operation_id"`
		Digest      string `json:"digest"`
	}
	if json.NewDecoder(r.Body).Decode(&input) != nil {
		response.Error(w, 400, "invalid_request", "A reviewed recovery candidate is required")
		return
	}
	status, err := systemupdate.ApplicationClient().ConfirmRestore(r.Context(), input.OperationID, input.Digest, actor.ID)
	if err != nil {
		writeSystemUpdateError(w, err)
		return
	}
	auditLog(r, "confirm_recovery_restore", "system_update", input.OperationID, "", nil, nil)
	response.JSON(w, http.StatusAccepted, status)
}

func (h *Handler) ResumeReleaseOperation(w http.ResponseWriter, r *http.Request) {
	actor := middleware.GetUser(r.Context())
	if actor == nil {
		response.Error(w, http.StatusUnauthorized, "authentication_required", "Super admin authentication is required")
		return
	}
	var input struct {
		OperationID string `json:"operation_id"`
	}
	if json.NewDecoder(r.Body).Decode(&input) != nil || input.OperationID == "" {
		response.Error(w, 400, "invalid_request", "An operation ID is required")
		return
	}
	status, err := systemupdate.ApplicationClient().ResumeRelease(r.Context(), input.OperationID, actor.ID)
	if err != nil {
		writeSystemUpdateError(w, err)
		return
	}
	auditLog(r, "resume_release", "system_update", input.OperationID, "", nil, nil)
	response.JSON(w, http.StatusAccepted, status)
}

func (h *Handler) ApplySystemRollback(w http.ResponseWriter, r *http.Request) {
	actor := middleware.GetUser(r.Context())
	if actor == nil {
		response.Error(w, http.StatusUnauthorized, "authentication_required", "Super admin authentication is required")
		return
	}
	var input struct {
		PlanID string `json:"plan_id"`
		Digest string `json:"digest"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.PlanID == "" || input.Digest == "" {
		response.Error(w, http.StatusBadRequest, "invalid_request", "A confirmed rollback plan is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), updateRequestTimeout)
	defer cancel()
	status, err := systemupdate.ApplicationClient().ApplyRollback(ctx, input.PlanID, input.Digest, actor.ID)
	if err != nil {
		writeSystemUpdateError(w, err)
		return
	}
	auditLog(r, "apply_rollback", "system_update", status.OperationID, "", nil, map[string]interface{}{
		"from_version": status.CurrentVersion,
		"to_version":   status.LatestVersion,
		"operation_id": status.OperationID,
	})
	response.JSON(w, http.StatusAccepted, status)
}

func writeSystemUpdateError(w http.ResponseWriter, err error) {
	var clientErr *systemupdate.ClientError
	if errors.As(err, &clientErr) {
		switch clientErr.Code {
		case "no_update_available", "update_in_progress", "update_version_changed", "rollback_plan_changed", "rollback_unavailable", "operation_resume_required", "restore_review_changed", "release_plan_required", "operation_closed":
			response.Error(w, http.StatusConflict, clientErr.Code, clientErr.Message)
		case "updates_unsupported", "rollback_unsupported", "rollback_blocked", "plugin_services_unsupported":
			response.Error(w, http.StatusUnprocessableEntity, clientErr.Code, clientErr.Message)
		default:
			response.Error(w, http.StatusBadGateway, clientErr.Code, clientErr.Message)
		}
		return
	}
	response.Error(w, http.StatusServiceUnavailable, "updater_unavailable", "The privileged host updater is unavailable")
}

func (h *Handler) CancelRecoveryRestore(w http.ResponseWriter, r *http.Request) {
	actor := middleware.GetUser(r.Context())
	if actor == nil {
		response.Error(w, 401, "authentication_required", "Super admin authentication is required")
		return
	}
	var input struct {
		OperationID string `json:"operation_id"`
	}
	if json.NewDecoder(r.Body).Decode(&input) != nil {
		response.Error(w, 400, "invalid_request", "An operation is required")
		return
	}
	status, err := systemupdate.ApplicationClient().CancelRestore(r.Context(), input.OperationID, actor.ID)
	if err != nil {
		writeSystemUpdateError(w, err)
		return
	}
	auditLog(r, "cancel_recovery_restore", "system_update", input.OperationID, "", nil, nil)
	response.JSON(w, http.StatusOK, status)
}
