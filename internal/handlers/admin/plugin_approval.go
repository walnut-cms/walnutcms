package admin

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/plugins"
)

// ApproveSidecarRequest repeats the permissions the admin saw. The approval
// only applies when they still match the plugin's request, so an update
// that adds a permission cannot slip in while the dialog is open.
type ApproveSidecarRequest struct {
	Permissions []string `json:"permissions"`
	Enable      bool     `json:"enable"`
}

func (h *Handler) ApproveSidecar(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.InternalError(w, "Plugin manager is unavailable")
		return
	}
	var req ApproveSidecarRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	if req.Permissions == nil {
		response.BadRequest(w, "permissions is required")
		return
	}
	user := middleware.GetUser(r.Context())
	if user == nil {
		response.Unauthorized(w, "Authentication required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	detail, err := manager.ApproveSidecar(ctx, plugins.ApproveSidecarInput{
		PluginID:    chi.URLParam(r, "id"),
		Permissions: req.Permissions,
		ApprovedBy:  user.ID,
		Enable:      req.Enable,
	})
	if err != nil {
		writeSidecarError(w, err, "Failed to approve plugin")
		return
	}
	response.JSON(w, http.StatusOK, detail)
}

func (h *Handler) RevokeSidecarApproval(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.InternalError(w, "Plugin manager is unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	detail, err := manager.RevokeSidecarApproval(ctx, chi.URLParam(r, "id"))
	if err != nil {
		writeSidecarError(w, err, "Failed to revoke plugin permissions")
		return
	}
	response.JSON(w, http.StatusOK, detail)
}

func (h *Handler) ListSidecarRuns(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.InternalError(w, "Plugin manager is unavailable")
		return
	}
	runs, err := manager.ListRuns(chi.URLParam(r, "id"), 20)
	if err != nil {
		writeSidecarError(w, err, "Failed to load plugin runs")
		return
	}
	response.JSON(w, http.StatusOK, runs)
}

// GetPluginRunnerStatus handles GET /api/admin/plugins/runner. It tells the
// admin whether sidecars can run and what isolation they get.
func (h *Handler) GetPluginRunnerStatus(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.InternalError(w, "Plugin manager is unavailable")
		return
	}
	status, err := manager.RunnerStatus(r.Context())
	if err != nil {
		response.InternalError(w, "Failed to load plugin runner status")
		return
	}
	response.JSON(w, http.StatusOK, status)
}

func writeSidecarError(w http.ResponseWriter, err error, fallback string) {
	switch {
	case errors.Is(err, plugins.ErrNotFound), errors.Is(err, plugins.ErrNotSidecar):
		response.NotFound(w, "Plugin")
	case errors.Is(err, plugins.ErrApprovalMismatch):
		response.Error(w, http.StatusConflict, "approval_mismatch", err.Error())
	case errors.Is(err, plugins.ErrApprovalRequired):
		response.Error(w, http.StatusConflict, "approval_required", err.Error())
	default:
		response.InternalError(w, fallback)
	}
}
