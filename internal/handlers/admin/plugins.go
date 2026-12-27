package admin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/services"
)

type UpdatePluginStateRequest struct {
	Enabled *bool `json:"enabled"`
}

type UpdateEmailPluginConfigRequest struct {
	// Provider keeps the stored provider when empty.
	Provider        string `json:"provider"`
	Region          string `json:"region"`
	FromEmail       string `json:"from_email"`
	FromName        string `json:"from_name"`
	ReplyToEmail    string `json:"reply_to_email"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
	ResendAPIKey    string `json:"resend_api_key"`
}

// settings splits the request into public and secret plugin settings. Only the
// selected provider's own settings are included, so switching back does not
// require entering the other provider's settings again.
func (r UpdateEmailPluginConfigRequest) settings() (map[string]interface{}, map[string]string) {
	public := map[string]interface{}{
		"provider":       r.Provider,
		"from_email":     r.FromEmail,
		"from_name":      r.FromName,
		"reply_to_email": r.ReplyToEmail,
	}
	secrets := map[string]string{}
	switch r.Provider {
	case plugins.EmailProviderSES:
		public["region"] = r.Region
		secrets["access_key_id"] = r.AccessKeyID
		secrets["secret_access_key"] = r.SecretAccessKey
	case plugins.EmailProviderResend:
		secrets["resend_api_key"] = r.ResendAPIKey
	}
	return public, secrets
}

type UpdateOpenAIPluginConfigRequest struct {
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoning_effort"`
	TextVerbosity   string `json:"text_verbosity"`
	MaxOutputTokens int    `json:"max_output_tokens"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	APIKey          string `json:"api_key"`
}

const maxSidecarPackageBytes int64 = 256 << 20 // 256 MiB

func (h *Handler) GetPlugins(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.Error(w, http.StatusInternalServerError, "server_error", "Plugin manager is unavailable")
		return
	}

	records, err := manager.List()
	if err != nil {
		response.Error(w, http.StatusInternalServerError, "server_error", "Failed to load plugins")
		return
	}

	response.JSON(w, http.StatusOK, records)
}

func (h *Handler) GetPlugin(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.Error(w, http.StatusInternalServerError, "server_error", "Plugin manager is unavailable")
		return
	}

	record, err := manager.Detail(chi.URLParam(r, "id"))
	if err != nil {
		if errors.Is(err, plugins.ErrNotFound) {
			response.NotFound(w, "Plugin")
		} else {
			response.InternalError(w, "Failed to load plugin")
		}
		return
	}

	response.JSON(w, http.StatusOK, record)
}

func (h *Handler) UpdatePluginState(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.Error(w, http.StatusInternalServerError, "server_error", "Plugin manager is unavailable")
		return
	}

	pluginID := chi.URLParam(r, "id")

	var req UpdatePluginStateRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if req.Enabled == nil {
		response.Error(w, http.StatusBadRequest, "validation_error", "enabled is required")
		return
	}

	if pluginID == plugins.EmailPluginID && !*req.Enabled && services.GetSettings().RequireEmailVerification() {
		response.Error(w, http.StatusUnprocessableEntity, "validation_error", "Disable email verification before turning off the email plugin")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	record, err := manager.SetEnabled(ctx, pluginID, *req.Enabled)
	if err != nil {
		switch {
		case errors.Is(err, plugins.ErrNotFound):
			response.NotFound(w, "Plugin")
		case errors.Is(err, plugins.ErrApprovalRequired):
			response.Error(w, http.StatusConflict, "approval_required", "Approve the plugin's permissions before enabling it")
		case writePluginConfigError(w, err):
		default:
			response.InternalError(w, "Failed to update plugin")
		}
		return
	}

	response.JSON(w, http.StatusOK, record)
}

// writePluginConfigError answers settings a plugin cannot run with and reports
// whether err was one.
func writePluginConfigError(w http.ResponseWriter, err error) bool {
	var configErr *plugins.ConfigError
	if !errors.As(err, &configErr) {
		return false
	}
	if len(configErr.Missing) == 0 {
		response.ValidationError(w, configErr.Reason, nil)
		return true
	}
	response.ValidationError(w, "An enabled plugin needs these settings: "+strings.Join(configErr.Missing, ", "),
		map[string]interface{}{"missing": configErr.Missing})
	return true
}

func (h *Handler) UpdateEmailPluginConfig(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.Error(w, http.StatusInternalServerError, "server_error", "Plugin manager is unavailable")
		return
	}

	pluginID := chi.URLParam(r, "id")
	switch pluginID {
	case plugins.EmailPluginID:
		updateEmailPluginConfig(w, r, manager, pluginID)
	case plugins.OpenAIPluginID:
		updateOpenAIPluginConfig(w, r, manager, pluginID)
	default:
		response.Error(w, http.StatusBadRequest, "validation_error", "This plugin does not support global configuration")
		return
	}
}

func (h *Handler) InstallSidecarPackage(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.InternalError(w, "Plugin manager is unavailable")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxSidecarPackageBytes+(1<<20))
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		response.Error(w, http.StatusRequestEntityTooLarge, "too_large", "Plugin package exceeds the 256 MiB limit")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	file, header, err := r.FormFile("package")
	if err != nil {
		response.BadRequest(w, "package file is required")
		return
	}
	defer file.Close()
	if header.Size == 0 {
		response.BadRequest(w, "package file is empty")
		return
	}
	if header.Size > maxSidecarPackageBytes {
		response.Error(w, http.StatusRequestEntityTooLarge, "too_large", "Plugin package exceeds the 256 MiB limit")
		return
	}

	siteID := strings.TrimSpace(r.FormValue("site_id"))
	if siteID == "" {
		response.BadRequest(w, "site_id is required")
		return
	}

	tmp, err := os.CreateTemp("", "cms-sidecar-*.zip")
	if err != nil {
		response.InternalError(w, "Failed to stage plugin package")
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := io.Copy(tmp, file); err != nil {
		_ = tmp.Close()
		response.InternalError(w, "Failed to read plugin package")
		return
	}
	if err := tmp.Close(); err != nil {
		response.InternalError(w, "Failed to stage plugin package")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	detail, err := manager.InstallSidecarPackage(ctx, plugins.InstallSidecarPackageInput{
		PackagePath: tmpPath,
		SiteID:      siteID,
	})
	if err != nil {
		switch {
		case errors.Is(err, plugins.ErrInvalidPackage):
			// Validation messages describe the package, never the server.
			response.BadRequest(w, err.Error())
		case errors.Is(err, plugins.ErrVersionNotNewer):
			response.Conflict(w, err.Error())
		case errors.Is(err, gorm.ErrRecordNotFound):
			response.NotFound(w, "Site")
		default:
			response.InternalError(w, "Failed to install sidecar package")
		}
		return
	}

	response.JSON(w, http.StatusCreated, detail)
}

// CreateSidecarJob enqueues an import job for a managed sidecar: the uploaded
// source file (e.g. a WXR export) is staged on disk and the sidecar picks the
// job up through its heartbeat.
func (h *Handler) CreateSidecarJob(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.InternalError(w, "Plugin manager is unavailable")
		return
	}
	pluginID := chi.URLParam(r, "id")
	spec, err := manager.ImportJobSpec(pluginID)
	if err != nil {
		if errors.Is(err, plugins.ErrNotFound) || errors.Is(err, plugins.ErrNotSidecar) {
			response.NotFound(w, "Plugin")
		} else if errors.Is(err, plugins.ErrInvalidJob) {
			response.BadRequest(w, "Plugin does not support this import job")
		} else {
			response.InternalError(w, "Failed to inspect plugin import capabilities")
		}
		return
	}

	const multipartOverhead = int64(1 << 20)
	r.Body = http.MaxBytesReader(w, r.Body, manager.ImportJobMaxBytes()+multipartOverhead)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		response.Error(w, http.StatusRequestEntityTooLarge, "too_large", "Import source exceeds the configured size limit")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile(spec.File.Field)
	if err != nil {
		response.BadRequest(w, spec.File.Label+" is required")
		return
	}
	defer file.Close()
	if header.Size <= 0 || header.Size > manager.ImportJobMaxBytes() {
		response.Error(w, http.StatusRequestEntityTooLarge, "too_large", "Import source exceeds the configured size limit")
		return
	}

	payload := models.JSONMap{"type_key": strings.TrimSpace(r.FormValue("type_key"))}
	fieldBytes := 0
	for _, option := range spec.Options {
		raw := strings.TrimSpace(r.FormValue(option.Key))
		fieldBytes += len(raw)
		if option.Required && raw == "" {
			response.BadRequest(w, option.Label+" is required")
			return
		}
		if option.Type == "boolean" {
			payload[option.Key] = raw == "true"
		} else {
			payload[option.Key] = raw
		}
	}
	if fieldBytes > 64<<10 {
		response.BadRequest(w, "Import options are too large")
		return
	}

	createdBy := ""
	if user := middleware.GetUser(r.Context()); user != nil {
		createdBy = user.ID
	}

	job, err := manager.CreateImportJob(plugins.ImportJobInput{
		PluginID:  pluginID,
		Kind:      spec.Kind,
		Payload:   payload,
		File:      file,
		FileName:  header.Filename,
		CreatedBy: createdBy,
	})
	if err != nil {
		switch {
		case errors.Is(err, plugins.ErrInvalidJob):
			response.BadRequest(w, err.Error())
		case errors.Is(err, plugins.ErrApprovalRequired):
			response.Error(w, http.StatusConflict, "approval_required", "Approve the plugin's permissions before starting a job")
		case errors.Is(err, plugins.ErrJobConflict):
			response.Conflict(w, err.Error())
		case errors.Is(err, plugins.ErrNotFound), errors.Is(err, plugins.ErrNotSidecar):
			response.NotFound(w, "Plugin")
		default:
			response.InternalError(w, "Failed to create import job")
		}
		return
	}

	response.JSON(w, http.StatusCreated, job)
}

func (h *Handler) ListSidecarJobs(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.InternalError(w, "Plugin manager is unavailable")
		return
	}

	jobs, err := manager.ListJobs(chi.URLParam(r, "id"), 20)
	if err != nil {
		response.InternalError(w, "Failed to load jobs")
		return
	}
	response.JSON(w, http.StatusOK, jobs)
}

// CancelSidecarJob cancels a pending or running job. A running job's
// plugin run is stopped.
func (h *Handler) CancelSidecarJob(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.InternalError(w, "Plugin manager is unavailable")
		return
	}

	err := manager.CancelJob(chi.URLParam(r, "id"), chi.URLParam(r, "jobId"))
	switch {
	case err == nil:
		response.JSON(w, http.StatusOK, map[string]string{"status": "canceled"})
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.NotFound(w, "Job")
	case errors.Is(err, plugins.ErrJobConflict):
		response.Conflict(w, err.Error())
	default:
		response.InternalError(w, "Failed to cancel job")
	}
}

// DeleteSidecar removes a sidecar plugin, its runs, and its tokens.
// import_refs stay so a future reinstall resumes instead of duplicating
// content.
func (h *Handler) DeleteSidecar(w http.ResponseWriter, r *http.Request) {
	manager := plugins.Get()
	if manager == nil {
		response.InternalError(w, "Plugin manager is unavailable")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	pluginID := chi.URLParam(r, "id")
	if err := manager.DeleteSidecar(ctx, pluginID); err != nil {
		if errors.Is(err, plugins.ErrNotFound) {
			response.NotFound(w, "Plugin")
			return
		}
		if errors.Is(err, plugins.ErrNotSidecar) {
			response.BadRequest(w, "Only managed sidecar plugins can be deleted")
			return
		}
		response.InternalError(w, "Failed to delete sidecar plugin")
		return
	}

	response.NoContent(w)
}

func updateEmailPluginConfig(w http.ResponseWriter, r *http.Request, manager *plugins.Manager, pluginID string) {
	var req UpdateEmailPluginConfigRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if req.Provider = strings.TrimSpace(req.Provider); req.Provider == "" {
		stored, _, err := manager.GetGlobalConfig(pluginID)
		if err != nil {
			response.InternalError(w, "Failed to load plugin configuration")
			return
		}
		req.Provider = plugins.EmailProviderOf(stored)
	}
	public, secrets := req.settings()

	record, err := manager.UpdateGlobalConfig(ctx, pluginID, public, secrets)
	if err != nil {
		switch {
		case errors.Is(err, plugins.ErrNotFound):
			response.NotFound(w, "Plugin")
		case writePluginConfigError(w, err):
		default:
			response.InternalError(w, "Failed to update plugin configuration")
		}
		return
	}

	response.JSON(w, http.StatusOK, record)
}

func updateOpenAIPluginConfig(w http.ResponseWriter, r *http.Request, manager *plugins.Manager, pluginID string) {
	var req UpdateOpenAIPluginConfigRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if req.Model == "" {
		req.Model = "gpt-5.5"
	}
	if req.ReasoningEffort == "" {
		req.ReasoningEffort = "low"
	}
	if req.TextVerbosity == "" {
		req.TextVerbosity = "low"
	}
	if req.MaxOutputTokens <= 0 {
		req.MaxOutputTokens = 1200
	}
	if req.MaxOutputTokens > 16000 {
		req.MaxOutputTokens = 16000
	}
	if req.TimeoutSeconds <= 0 {
		req.TimeoutSeconds = 45
	}
	if req.TimeoutSeconds > 120 {
		req.TimeoutSeconds = 120
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	record, err := manager.UpdateGlobalConfig(ctx, pluginID, map[string]interface{}{
		"model":             req.Model,
		"reasoning_effort":  req.ReasoningEffort,
		"text_verbosity":    req.TextVerbosity,
		"max_output_tokens": req.MaxOutputTokens,
		"timeout_seconds":   req.TimeoutSeconds,
	}, map[string]string{
		"api_key": req.APIKey,
	})
	if err != nil {
		switch {
		case errors.Is(err, plugins.ErrNotFound):
			response.NotFound(w, "Plugin")
		case writePluginConfigError(w, err):
		default:
			response.InternalError(w, "Failed to update plugin configuration")
		}
		return
	}

	response.JSON(w, http.StatusOK, record)
}
