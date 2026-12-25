package plugin

import (
	"net/http"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
)

// Run handles GET /api/plugin/v1/run. It tells a plugin who it is, what it
// may do, and, for a job run, which job to work on.
func (h *Handler) Run(w http.ResponseWriter, r *http.Request) {
	info := middleware.GetPluginToken(r.Context())

	permissions := make([]string, 0, len(info.Scopes))
	for _, scope := range info.Scopes {
		if scope != pluginmanifest.ScopeRuntime {
			permissions = append(permissions, scope)
		}
	}
	result := map[string]interface{}{
		"run_id":      info.RunID,
		"plugin_id":   info.PluginID,
		"site_id":     info.SiteID,
		"permissions": permissions,
	}
	if info.JobID != "" {
		var job models.PluginJob
		if err := h.db.First(&job, "id = ? AND plugin_id = ?", info.JobID, info.PluginID).Error; err == nil {
			result["job"] = jobView(job)
		}
	}
	response.JSON(w, http.StatusOK, result)
}

// AuthorizeEgress handles POST /api/plugin/v1/egress/authorize. The egress
// proxy forwards the token a plugin presented and opens the connection only
// when this answers 200, so internet access follows the admin's approval
// and ends with the run.
func (h *Handler) AuthorizeEgress(w http.ResponseWriter, r *http.Request) {
	info := middleware.GetPluginToken(r.Context())
	response.JSON(w, http.StatusOK, map[string]string{
		"run_id":    info.RunID,
		"plugin_id": info.PluginID,
	})
}
