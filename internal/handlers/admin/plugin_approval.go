package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/systemupdate"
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
	status.Services = pluginServices(r.Context(), status.Online)
	if status.Services != nil && !status.Services.Enabled {
		// Expected while the services are off, which the page says itself.
		status.Warnings = slices.DeleteFunc(status.Warnings, func(notice plugins.IsolationNotice) bool {
			return notice.Code == plugins.NoticeRunnerOffline
		})
	}
	response.JSON(w, http.StatusOK, status)
}

// pluginServices reports whether the services that run sidecar plugins are on.
// Without the updater the CMS sees only whether a runner is connected, and the
// setting is changed on the server.
func pluginServices(ctx context.Context, online bool) *plugins.RunnerServices {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	services, err := systemupdate.ApplicationClient().PluginServices(ctx)
	if err == nil {
		return &plugins.RunnerServices{Enabled: services.Enabled}
	}
	switch systemupdate.InstallationMode() {
	case "compose", "native":
		command := "sudo bash install.sh plugins on"
		if online {
			command = "sudo bash install.sh plugins off"
		}
		return &plugins.RunnerServices{Enabled: online, Command: command}
	}
	return nil
}

// SetPluginServices handles PUT /api/admin/plugins/runner. It starts or stops
// the services that run sidecar plugins.
func (h *Handler) SetPluginServices(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Enabled == nil {
		response.Error(w, http.StatusBadRequest, "invalid_request", "Choose whether plugins are on or off")
		return
	}
	if _, err := systemupdate.ApplicationClient().SetPluginServices(r.Context(), *input.Enabled); err != nil {
		writeSystemUpdateError(w, err)
		return
	}
	auditLog(r, "update", "plugin_services", "", "", nil, map[string]interface{}{"enabled": *input.Enabled})
	h.GetPluginRunnerStatus(w, r)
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
