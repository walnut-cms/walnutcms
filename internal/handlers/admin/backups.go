package admin

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pagination"
	"github.com/walnut-cms/walnutcms/internal/services"
)

type UpdateBackupConfigRequest struct {
	Enabled        *bool  `json:"enabled"`
	Provider       string `json:"provider"`
	Bucket         string `json:"bucket"`
	Endpoint       string `json:"endpoint"`
	Region         string `json:"region"`
	Prefix         string `json:"prefix"`
	ScheduleValue  int    `json:"schedule_value"`
	ScheduleUnit   string `json:"schedule_unit"`
	RetentionValue int    `json:"retention_value"`
	RetentionUnit  string `json:"retention_unit"`
	AccessKey      string `json:"access_key"`
	SecretKey      string `json:"secret_key"`
	// EncryptionEnabled is omitted to keep the current choice.
	EncryptionEnabled  *bool  `json:"encryption_enabled"`
	EncryptionPassword string `json:"encryption_password"`
}

func (h *Handler) GetBackupConfig(w http.ResponseWriter, r *http.Request) {
	config, err := services.GetBackupCoordinator().GetConfig()
	if err != nil {
		response.InternalError(w, "Failed to load backup configuration")
		return
	}

	response.JSON(w, http.StatusOK, config)
}

func (h *Handler) UpdateBackupConfig(w http.ResponseWriter, r *http.Request) {
	var req UpdateBackupConfigRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	// Changing the encryption password of a repository in use reaches the
	// storage provider.
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()

	config, err := services.GetBackupCoordinator().UpdateConfig(ctx, services.BackupConfigInput{
		Enabled:            req.Enabled,
		Provider:           req.Provider,
		Bucket:             req.Bucket,
		Endpoint:           req.Endpoint,
		Region:             req.Region,
		Prefix:             req.Prefix,
		ScheduleValue:      req.ScheduleValue,
		ScheduleUnit:       req.ScheduleUnit,
		RetentionValue:     req.RetentionValue,
		RetentionUnit:      req.RetentionUnit,
		AccessKey:          req.AccessKey,
		SecretKey:          req.SecretKey,
		EncryptionEnabled:  req.EncryptionEnabled,
		EncryptionPassword: req.EncryptionPassword,
	})
	if err != nil {
		writeBackupError(w, err)
		return
	}

	response.JSON(w, http.StatusOK, config)
}

func (h *Handler) ListBackups(w http.ResponseWriter, r *http.Request) {
	limit, offset := pagination.Parse(r.URL.Query(), 20, pagination.MaxLimit)

	runs, total, err := services.GetBackupCoordinator().ListBackups(limit, offset)
	if err != nil {
		response.InternalError(w, "Failed to load backups")
		return
	}

	response.JSONWithMeta(w, http.StatusOK, runs, &response.Meta{
		Total:   total,
		Limit:   limit,
		Offset:  offset,
		HasMore: pagination.HasMore(total, limit, offset),
	})
}

func (h *Handler) GetBackup(w http.ResponseWriter, r *http.Request) {
	run, err := services.GetBackupCoordinator().GetBackup(chi.URLParam(r, "id"))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(w, "Backup")
			return
		}
		response.InternalError(w, "Failed to load backup")
		return
	}

	response.JSON(w, http.StatusOK, run)
}

func (h *Handler) StartManualBackup(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	userID := ""
	if user != nil {
		userID = user.ID
	}

	run, err := services.GetBackupCoordinator().StartManualBackup(userID)
	if err != nil {
		writeBackupError(w, err)
		return
	}

	response.JSON(w, http.StatusAccepted, run)
}

func (h *Handler) DeleteBackup(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	err := services.GetBackupCoordinator().DeleteBackup(ctx, chi.URLParam(r, "id"))
	if err != nil {
		writeBackupError(w, err)
		return
	}

	response.NoContent(w)
}

func (h *Handler) ListRestoreRuns(w http.ResponseWriter, r *http.Request) {
	limit, offset := pagination.Parse(r.URL.Query(), 20, pagination.MaxLimit)

	runs, total, err := services.GetBackupCoordinator().ListRestores(limit, offset)
	if err != nil {
		response.InternalError(w, "Failed to load restore history")
		return
	}

	response.JSONWithMeta(w, http.StatusOK, runs, &response.Meta{
		Total:   total,
		Limit:   limit,
		Offset:  offset,
		HasMore: pagination.HasMore(total, limit, offset),
	})
}

func (h *Handler) StartRestore(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	userID := ""
	if user != nil {
		userID = user.ID
	}

	backupID := chi.URLParam(r, "id")
	restoreRun, err := services.GetBackupCoordinator().StartRestore(backupID, userID)
	if err != nil {
		writeBackupError(w, err)
		return
	}

	auditLog(r, models.AuditActionRestore, "backup", backupID, "", nil, nil)

	response.JSON(w, http.StatusAccepted, restoreRun)
}

// ActivateInstance lets a copy restored onto a new server start its background
// work.
func (h *Handler) ActivateInstance(w http.ResponseWriter, r *http.Request) {
	if err := services.ActivateInstance(h.db.WithContext(r.Context())); err != nil {
		if errors.Is(err, services.ErrNotPaused) {
			response.Conflict(w, err.Error())
			return
		}
		response.InternalError(w, "Failed to activate this server")
		return
	}
	auditLog(r, models.AuditActionUpdate, "instance", "activation", "", nil, map[string]interface{}{"paused": false})
	response.NoContent(w)
}

func writeBackupError(w http.ResponseWriter, err error) {
	var configValidationErr *services.BackupConfigValidationError
	var passwordErr *services.BackupPasswordError
	var storageErr *services.RestoreStorageError
	var providerErr *services.BackupStorageError

	switch {
	case errors.Is(err, services.ErrBackupJobRunning):
		response.Conflict(w, err.Error())
	case errors.As(err, &configValidationErr):
		response.ValidationError(w, configValidationErr.Error(), map[string]interface{}{
			"missing": configValidationErr.Missing,
		})
	case errors.As(err, &passwordErr):
		response.ValidationError(w, passwordErr.Error(), nil)
	case errors.As(err, &storageErr):
		response.ErrorWithDetails(w, http.StatusInsufficientStorage, "insufficient_restore_storage", storageErr.Error(), map[string]interface{}{
			"required_bytes":  storageErr.Required,
			"available_bytes": storageErr.Available,
		})
	case errors.Is(err, services.ErrInvalidBackupData):
		response.ValidationError(w, err.Error(), nil)
	case errors.As(err, &providerErr):
		response.Error(w, http.StatusBadGateway, "backup_storage_error", providerErr.Error())
	case errors.Is(err, services.ErrBackupDisabled), errors.Is(err, services.ErrBackupUnconfigured),
		errors.Is(err, services.ErrBackupNotRestorable), errors.Is(err, services.ErrBackupSchemaNewer),
		errors.Is(err, services.ErrBackupPaused), errors.Is(err, services.ErrRestorePaused):
		response.ValidationError(w, err.Error(), nil)
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.NotFound(w, "Backup")
	default:
		response.InternalError(w, "Backup operation failed")
	}
}
