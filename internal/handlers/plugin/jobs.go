package plugin

import (
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

// loadOwnJob fetches a job and enforces that it belongs to the calling
// plugin, so one plugin can never see or drive another's jobs. A job run is
// further limited to the one job it was started for, and a claimed job
// belongs to the run that claimed it.
func (h *Handler) loadOwnJob(r *http.Request) (*models.PluginJob, error) {
	info := middleware.GetPluginToken(r.Context())
	jobID := chi.URLParam(r, "jobId")
	if info.JobID != "" && info.JobID != jobID {
		return nil, gorm.ErrRecordNotFound
	}

	var job models.PluginJob
	if err := h.db.First(&job, "id = ? AND plugin_id = ?", jobID, info.PluginID).Error; err != nil {
		return nil, err
	}
	if job.RunID != nil && *job.RunID != info.RunID {
		return nil, gorm.ErrRecordNotFound
	}
	return &job, nil
}

// JobFile handles GET /api/plugin/v1/jobs/{jobId}/file: streams the staged
// source file (e.g. the WXR export) to the sidecar.
func (h *Handler) JobFile(w http.ResponseWriter, r *http.Request) {
	job, err := h.loadOwnJob(r)
	if err != nil {
		response.NotFound(w, "Job")
		return
	}
	if job.FilePath == "" {
		response.NotFound(w, "Job file")
		return
	}

	file, err := os.Open(job.FilePath)
	if err != nil {
		response.InternalError(w, "Failed to open job file")
		return
	}
	defer file.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, job.FileName, job.UpdatedAt, file)
}

type jobStatusRequest struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

// UpdateJobStatus handles POST /api/plugin/v1/jobs/{jobId}/status. Transitions
// are guarded: claiming (pending -> running) is conditional so a duplicate
// offer can't be executed twice, and records the claiming run; only that run
// can finish the job. Repeating the terminal state a job already reached
// succeeds, so a retry after a lost response is safe. Terminal states also
// delete the staged file.
func (h *Handler) UpdateJobStatus(w http.ResponseWriter, r *http.Request) {
	job, err := h.loadOwnJob(r)
	if err != nil {
		response.NotFound(w, "Job")
		return
	}

	var req jobStatusRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	info := middleware.GetPluginToken(r.Context())
	if info.RunID == "" {
		response.Conflict(w, "only a running plugin can drive a job")
		return
	}
	now := time.Now()
	var fromStatuses []string
	updates := map[string]interface{}{
		"status":     req.Status,
		"updated_at": now,
	}

	switch req.Status {
	case string(models.PluginJobStatusRunning):
		fromStatuses = []string{string(models.PluginJobStatusPending)}
		updates["started_at"] = now
		updates["run_id"] = info.RunID
	case string(models.PluginJobStatusCompleted), string(models.PluginJobStatusFailed):
		// Allow pending -> failed too, for jobs the sidecar rejects before
		// claiming (e.g. unsupported kind).
		fromStatuses = []string{
			string(models.PluginJobStatusRunning),
			string(models.PluginJobStatusPending),
		}
		updates["finished_at"] = now
		updates["file_path"] = ""
	default:
		response.BadRequest(w, "status must be running, completed, or failed")
		return
	}
	if message := valueconv.StorableText(req.Message); message != "" {
		updates["message"] = message
	}

	// A running job is finished only by the run that claimed it; a pending job
	// has no owner yet. loadOwnJob already hid other runs' jobs, and the
	// conditional update closes the race with a concurrent claim. The calling
	// run is share-locked and must still be active: ending a run updates
	// that row, so a claim either commits first and is settled with the run,
	// or waits and then sees the run has ended. A job can never be left
	// running under a finished run.
	var applied bool
	err = h.db.Transaction(func(tx *gorm.DB) error {
		var run models.PluginRun
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id", "status").
			First(&run, "id = ?", info.RunID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if !run.IsActive() {
			return nil
		}
		result := tx.Model(&models.PluginJob{}).
			Where("id = ? AND status IN ?", job.ID, fromStatuses).
			Where("run_id IS NULL OR run_id = ?", info.RunID).
			Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected > 0 {
			applied = true
			return nil
		}
		// A plugin that lost the response to finishing a job retries it. The
		// job already ended that way, so confirm it instead of answering with
		// a conflict the plugin would take for a failure. A repeated claim
		// stays a conflict: it is how a duplicate offer is refused.
		if req.Status == string(models.PluginJobStatusRunning) {
			return nil
		}
		var repeated int64
		if err := tx.Model(&models.PluginJob{}).
			Where("id = ? AND status = ?", job.ID, req.Status).
			Where("run_id IS NULL OR run_id = ?", info.RunID).
			Count(&repeated).Error; err != nil {
			return err
		}
		applied = repeated > 0
		return nil
	})
	if err != nil {
		response.InternalError(w, "Failed to update job")
		return
	}
	if !applied {
		response.Conflict(w, "job is not in a state that allows this transition")
		return
	}

	if req.Status != string(models.PluginJobStatusRunning) {
		plugins.RemoveJobFile(job.FilePath)
	}

	response.JSON(w, http.StatusOK, map[string]string{"status": req.Status})
}
