// Package runner serves /api/runner/v1, the control API of plugin runners.
// Runners authenticate with the shared runner secret (middleware.RunnerAuth)
// and never receive database access or CMS secrets: everything they need to
// start a plugin arrives in a sync response or a package download.
package runner

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// MaxSyncBodyBytes bounds a sync request: up to 64 run reports with a log
// tail each.
const MaxSyncBodyBytes = 4 << 20

// Sync handles POST /api/runner/v1/sync. The response is the bare
// runnerproto.SyncResponse, not the usual data envelope, because it is a
// machine protocol shared with the runner.
func Sync(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.Error(w, http.StatusServiceUnavailable, "plugins_unavailable", "Plugin manager is unavailable")
		return
	}
	var req runnerproto.SyncRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	if req.Runner.ID != middleware.GetRunnerID(r.Context()) {
		response.BadRequest(w, "runner.id must match the "+runnerproto.HeaderRunnerID+" header")
		return
	}
	result, err := manager.RunnerSync(r.Context(), plugins.RunnerSyncInput{
		Request:     req,
		AllowStarts: !services.IsBackgroundWorkPaused(),
	})
	if err != nil {
		if errors.Is(err, plugins.ErrInvalidRunner) {
			response.BadRequest(w, err.Error())
			return
		}
		slog.Error("Plugin runner sync failed", "runner_id", req.Runner.ID, "error", err)
		response.InternalError(w, "Runner sync failed")
		return
	}
	writeProtocolJSON(w, result)
}

// Package handles GET /api/runner/v1/runs/{runId}/package. Only the runner
// that owns an active run can download its package.
func Package(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.Error(w, http.StatusServiceUnavailable, "plugins_unavailable", "Plugin manager is unavailable")
		return
	}
	file, run, err := manager.OpenRunPackage(r.Context(), middleware.GetRunnerID(r.Context()), chi.URLParam(r, "runId"))
	if err != nil {
		if errors.Is(err, plugins.ErrRunnerUnauthorized) {
			response.NotFound(w, "Run")
			return
		}
		slog.Error("Plugin package unavailable", "run_id", chi.URLParam(r, "runId"), "error", err)
		response.InternalError(w, "Plugin package is unavailable")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		response.InternalError(w, "Plugin package is unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.Header().Set(runnerproto.HeaderPackageChecksum, run.PackageChecksum)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, file); err != nil {
		slog.Warn("Plugin package download interrupted", "run_id", run.ID, "error", err)
	}
}

type packageMismatchRequest struct {
	Detail string `json:"detail"`
}

// PackageMismatch handles POST /api/runner/v1/runs/{runId}/package-mismatch.
// A runner reports a package whose bytes do not match the run's checksum so
// the event lands in the audit log.
func PackageMismatch(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.Error(w, http.StatusServiceUnavailable, "plugins_unavailable", "Plugin manager is unavailable")
		return
	}
	var req packageMismatchRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	file, run, err := manager.OpenRunPackage(r.Context(), middleware.GetRunnerID(r.Context()), chi.URLParam(r, "runId"))
	if err != nil {
		if errors.Is(err, plugins.ErrRunnerUnauthorized) {
			response.NotFound(w, "Run")
			return
		}
		// The package file itself may be gone; still record the report.
		if run.ID == "" {
			response.InternalError(w, "Failed to record report")
			return
		}
	} else {
		_ = file.Close()
	}
	detail := req.Detail
	if len(detail) > 500 {
		detail = detail[:500]
	}
	manager.ReportPackageMismatch(r.Context(), run, detail)
	response.NoContent(w)
}

func writeProtocolJSON(w http.ResponseWriter, value interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Warn("Failed to write runner response", "error", err)
	}
}
