package plugin

import (
	"net/http"
	"strings"
	"time"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

type heartbeatRequest struct {
	Progress models.JSONMap `json:"progress"`
	Message  string         `json:"message"`
}

// maxHeartbeatMessage bounds the status line a plugin shows in the admin UI.
const maxHeartbeatMessage = 500

// Heartbeat handles POST /api/plugin/v1/heartbeat. A running plugin reports
// progress for the admin UI. Liveness is tracked by the runner's lease, not
// by heartbeats, so a quiet plugin is never killed for being quiet.
//
// A service plugin also discovers work here: the response carries the
// oldest pending job, which the plugin claims before acting on it. A job
// run only ever sees its own job.
func (h *Handler) Heartbeat(w http.ResponseWriter, r *http.Request) {
	info := middleware.GetPluginToken(r.Context())

	var req heartbeatRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	// Plugin text is untrusted: a NUL byte would make PostgreSQL reject the
	// jsonb write.
	payload := models.JSONMap{}
	for key, value := range req.Progress {
		payload[valueconv.StorableText(key)] = valueconv.StorableJSON(value)
	}
	if message := valueconv.StorableText(req.Message); message != "" {
		if len(message) > maxHeartbeatMessage {
			message = strings.ToValidUTF8(message[:maxHeartbeatMessage], "")
		}
		payload["message"] = message
	}

	now := time.Now()
	if err := h.db.Model(&models.Plugin{}).
		Where("id = ? AND kind = ?", info.PluginID, string(models.PluginKindSidecar)).
		Updates(map[string]interface{}{
			"status_payload":    payload,
			"last_heartbeat_at": now,
		}).Error; err != nil {
		response.InternalError(w, "Failed to record heartbeat")
		return
	}

	result := map[string]interface{}{"status": "ok"}
	query := h.db.Where("plugin_id = ? AND status = ?", info.PluginID, string(models.PluginJobStatusPending))
	if info.JobID != "" {
		query = query.Where("id = ?", info.JobID)
	}
	var job models.PluginJob
	if err := query.Order("created_at ASC").First(&job).Error; err == nil {
		result["job"] = jobView(job)
	}
	response.JSON(w, http.StatusOK, result)
}

func jobView(job models.PluginJob) map[string]interface{} {
	return map[string]interface{}{
		"id":        job.ID,
		"kind":      job.Kind,
		"status":    job.Status,
		"payload":   job.Payload,
		"file_name": job.FileName,
		"file_size": job.FileSize,
	}
}
