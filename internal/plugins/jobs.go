package plugins

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
	"github.com/walnut-cms/walnutcms/internal/pluginpkg"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// jobsDirName holds uploaded job source files under the plugin base dir, one
// subdirectory per job, so terminal-state cleanup can remove the whole dir.
const jobsDirName = ".jobs"
const defaultPluginImportMaxSizeMB int64 = 10240

func (m *Manager) ImportJobSpec(pluginID string) (*pluginmanifest.ImportJobSpec, error) {
	record, err := loadSidecar(database.GetDB(), pluginID)
	if err != nil {
		return nil, err
	}
	manifest, err := sidecarManifest(*record)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidJob, err)
	}
	if manifest.ImportJob == nil {
		return nil, fmt.Errorf("%w: plugin does not declare an import job", ErrInvalidJob)
	}
	return manifest.ImportJob, nil
}

func (m *Manager) ImportJobMaxBytes() int64 {
	maxMB := defaultPluginImportMaxSizeMB
	if m.cfg != nil && m.cfg.PluginImportMaxSizeMB > 0 {
		maxMB = m.cfg.PluginImportMaxSizeMB
	}
	return maxMB * 1024 * 1024
}

type ImportJobInput struct {
	PluginID  string
	Kind      string
	Payload   models.JSONMap
	File      io.Reader
	FileName  string
	CreatedBy string
}

// CreateImportJob stages the uploaded source file on disk and enqueues a
// pending job for an approved, enabled sidecar. A job plugin gets a run of
// its own on the next runner sync; a service plugin finds the job in its
// heartbeat response. Only one pending/running job is allowed per plugin.
func (m *Manager) CreateImportJob(input ImportJobInput) (*models.PluginJob, error) {
	input.PluginID = strings.TrimSpace(input.PluginID)
	input.Kind = strings.TrimSpace(input.Kind)
	if input.PluginID == "" || input.Kind == "" || input.File == nil {
		return nil, fmt.Errorf("%w: plugin, kind, and file are required", ErrInvalidJob)
	}

	loaded, err := loadSidecar(database.GetDB(), input.PluginID)
	if err != nil {
		return nil, err
	}
	record := *loaded
	if record.ApprovalState != models.PluginApprovalApproved {
		return nil, ErrApprovalRequired
	}
	if !record.Enabled {
		return nil, fmt.Errorf("%w: enable the plugin before starting a job", ErrInvalidJob)
	}
	siteID := pluginSiteID(record)
	if siteID == "" {
		return nil, fmt.Errorf("%w: managed sidecar has no site_id", ErrInvalidJob)
	}

	var active int64
	if err := database.GetDB().Model(&models.PluginJob{}).
		Where("plugin_id = ? AND status IN ?", input.PluginID,
			models.PluginJobActiveStatuses).
		Count(&active).Error; err != nil {
		return nil, err
	}
	if active > 0 {
		return nil, fmt.Errorf("%w: a job is already pending or running for %s", ErrJobConflict, input.PluginID)
	}

	baseDir, err := m.pluginBaseDir()
	if err != nil {
		return nil, err
	}
	jobID := uuid.NewString()
	fileName := filepath.Base(strings.TrimSpace(input.FileName))
	if fileName == "" || fileName == "." || fileName == string(filepath.Separator) {
		fileName = "import-source"
	}
	jobDir := filepath.Join(baseDir, jobsDirName, jobID)
	filePath := filepath.Join(jobDir, fileName)
	if err := pluginpkg.EnsureWithin(baseDir, filePath); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(jobDir, 0o750); err != nil {
		return nil, err
	}

	dst, err := os.OpenFile(filePath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		_ = os.RemoveAll(jobDir)
		return nil, err
	}
	size, err := io.Copy(dst, input.File)
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.RemoveAll(jobDir)
		return nil, err
	}
	if size == 0 {
		_ = os.RemoveAll(jobDir)
		return nil, fmt.Errorf("%w: uploaded file is empty", ErrInvalidJob)
	}

	payload := input.Payload
	if payload == nil {
		payload = models.JSONMap{}
	}
	job := models.PluginJob{
		ID:       jobID,
		PluginID: record.ID,
		SiteID:   siteID,
		Kind:     input.Kind,
		Status:   string(models.PluginJobStatusPending),
		Payload:  payload,
		FilePath: filePath,
		FileName: fileName,
		FileSize: size,
	}
	if createdBy := strings.TrimSpace(input.CreatedBy); createdBy != "" {
		job.CreatedBy = &createdBy
	}

	if err := database.GetDB().Create(&job).Error; err != nil {
		_ = os.RemoveAll(jobDir)
		return nil, err
	}
	return &job, nil
}

func (m *Manager) ListJobs(pluginID string, limit int) ([]models.PluginJob, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var jobs []models.PluginJob
	err := database.GetDB().
		Where("plugin_id = ?", pluginID).
		Order("created_at DESC").
		Limit(limit).
		Find(&jobs).Error
	return jobs, err
}

// CancelJob cancels a pending or running job. The run started for the job
// and the run that claimed it (a service plugin's run) are stopped and their
// tokens revoked in the same transaction, so the plugin cannot keep writing
// after the admin cancels. A stopped service run is started again fresh.
func (m *Manager) CancelJob(pluginID, jobID string) error {
	var job models.PluginJob
	if err := database.GetDB().First(&job, "id = ? AND plugin_id = ?", jobID, pluginID).Error; err != nil {
		return err
	}

	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		// Lock the job's active runs before the job: ending a run and
		// claiming a job also take the run before the job, so a cancel that
		// races a claim waits instead of deadlocking.
		var locked []models.PluginRun
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
			Where("status IN ?", models.PluginRunActiveStatuses).
			Where("job_id = ? OR id IN (?)", job.ID,
				tx.Model(&models.PluginJob{}).Select("run_id").Where("id = ? AND run_id IS NOT NULL", job.ID)).
			Find(&locked).Error; err != nil {
			return err
		}
		result := tx.Model(&models.PluginJob{}).
			Where("id = ? AND status IN ?", job.ID, models.PluginJobActiveStatuses).
			Updates(map[string]interface{}{
				"status":      string(models.PluginJobStatusCanceled),
				"message":     "canceled by an administrator",
				"finished_at": now,
				"file_path":   "",
				"updated_at":  now,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return fmt.Errorf("%w: only pending or running jobs can be canceled", ErrJobConflict)
		}
		// Re-read the owner under the update's row lock: a claim that
		// committed before this cancel is visible here.
		claimRun := tx.Model(&models.PluginJob{}).Select("run_id").Where("id = ? AND run_id IS NOT NULL", job.ID)
		var runIDs []string
		if err := tx.Model(&models.PluginRun{}).
			Where("status IN ?", models.PluginRunActiveStatuses).
			Where("job_id = ? OR id IN (?)", job.ID, claimRun).
			Pluck("id", &runIDs).Error; err != nil {
			return err
		}
		return requestStopRuns(tx, runIDs, "job was canceled")
	})
	if err != nil {
		return err
	}

	RemoveJobFile(job.FilePath)
	return nil
}

// RemoveJobFile deletes a job's staged upload directory. The path was written
// by CreateImportJob under <base>/.jobs/<job-id>/, so removing the parent dir
// clears the whole staging area for that job.
func RemoveJobFile(filePath string) {
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return
	}
	dir := filepath.Dir(filePath)
	if filepath.Base(filepath.Dir(dir)) != jobsDirName {
		// Not a path this package staged; refuse to delete.
		return
	}
	_ = os.RemoveAll(dir)
}
