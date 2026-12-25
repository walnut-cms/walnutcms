package plugins

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/config"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
	"github.com/walnut-cms/walnutcms/internal/plugintokens"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

// Run timing. A runner syncs every runnerSyncInterval and each sync renews
// the leases of the runs it reports. A run whose lease lapses belongs to a
// runner that crashed or lost the CMS, so the sweep marks it lost.
const (
	runnerSyncInterval   = 5 * time.Second
	runLeaseDuration     = 45 * time.Second
	runnerOfflineAfter   = 30 * time.Second
	runnerForgetAfter    = 10 * time.Minute
	runTokenGrace        = 5 * time.Minute
	finishedRunRetention = 30 * 24 * time.Hour
	maxRunErrorBytes     = 2000
	maxRunLogTailBytes   = 16 << 10
	// unhostableJobTimeout is how long a job may wait while connected
	// runners are unable to run its plugin before it fails with the reason.
	unhostableJobTimeout = 15 * time.Minute
)

// errRunNotEligible rolls back a run assignment that must not happen now:
// the plugin changed, another sync assigned it first, or it has no work.
var errRunNotEligible = errors.New("plugin run is not eligible")

var runnerIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{7,63}$`)

// RunnerSyncInput is one runner sync. AllowStarts is false while the CMS is
// in maintenance mode: running plugins are tracked, but nothing new starts.
// A draining runner (Request.Draining) never gets new work either.
type RunnerSyncInput struct {
	Request     runnerproto.SyncRequest
	AllowStarts bool
}

// RunnerSync is the whole runner protocol: record the runner, apply its run
// reports, and hand back the runs to start and stop. Every write is guarded
// by the run's owner and status so concurrent syncs handled by different API
// replicas cannot both act on one run.
func (m *Manager) RunnerSync(ctx context.Context, input RunnerSyncInput) (runnerproto.SyncResponse, error) {
	info := input.Request.Runner
	if err := validateRunnerInfo(info); err != nil {
		return runnerproto.SyncResponse{}, err
	}
	db := database.DB.WithContext(ctx)
	now := time.Now()
	draining := input.Request.Draining
	if err := upsertRunner(db, info, now, draining); err != nil {
		return runnerproto.SyncResponse{}, err
	}

	response := runnerproto.SyncResponse{
		Start:          []runnerproto.LaunchSpec{},
		Stop:           []runnerproto.StopOrder{},
		Forget:         []string{},
		NextSyncMillis: int(runnerSyncInterval / time.Millisecond),
	}

	reports := make(map[string]runnerproto.RunReport, len(input.Request.Runs))
	for _, report := range input.Request.Runs {
		if report.RunID != "" {
			reports[report.RunID] = report
		}
	}

	var owned []models.PluginRun
	if err := db.Where("runner_id = ? AND status IN ?", info.ID, models.PluginRunActiveStatuses).Find(&owned).Error; err != nil {
		return response, err
	}
	ownedIDs := make(map[string]bool, len(owned))
	var resend []models.PluginRun
	var live []models.PluginRun
	for _, run := range owned {
		ownedIDs[run.ID] = true
		report, reported := reports[run.ID]
		switch {
		case reported && report.State == runnerproto.RunStateExited:
			outcome, report := exitOutcome(run, report)
			if err := m.finishRun(db, run, outcome, report); err != nil {
				return response, err
			}
			response.Forget = append(response.Forget, run.ID)
		case reported:
			updated, err := m.renewRun(db, run, report, now)
			if err != nil {
				return response, err
			}
			live = append(live, updated)
		case run.Status == models.PluginRunStatusAssigned && run.StopRequestedAt == nil:
			// The runner never saw this assignment (its last response was
			// lost). Resend it while the lease is still valid, unless the
			// runner is leaving: then release the work now so another runner
			// can take it without waiting for the lease.
			if now.Before(run.LeaseExpiresAt) && !draining {
				resend = append(resend, run)
				live = append(live, run)
				continue
			}
			message := "runner never started the run"
			if draining {
				message = "runner shut down before starting the run"
			}
			if err := m.finishRun(db, run, models.PluginRunStatusLost, runnerproto.RunReport{Error: message}); err != nil {
				return response, err
			}
		default:
			outcome := models.PluginRunStatusLost
			message := "runner no longer reports this run"
			if run.StopRequestedAt != nil {
				outcome = models.PluginRunStatusStopped
				message = ""
			}
			if err := m.finishRun(db, run, outcome, runnerproto.RunReport{Error: message}); err != nil {
				return response, err
			}
		}
	}

	// Reports for runs this runner does not own any more: the CMS already
	// finished them (lease lapsed, plugin deleted). Stop the process if it
	// still lives and let the runner drop the report. Until it exits it still
	// holds a slot and memory on the runner, so it counts against capacity.
	var lingering []runnerproto.RunReport
	for runID, report := range reports {
		if ownedIDs[runID] {
			continue
		}
		if report.State == runnerproto.RunStateExited {
			response.Forget = append(response.Forget, runID)
			continue
		}
		lingering = append(lingering, report)
		response.Stop = append(response.Stop, runnerproto.StopOrder{RunID: runID, Reason: "run is no longer active"})
	}

	stops, err := m.collectStops(db, live, now)
	if err != nil {
		return response, err
	}
	response.Stop = append(response.Stop, stops...)
	stopping := make(map[string]bool, len(stops))
	for _, stop := range stops {
		stopping[stop.RunID] = true
	}

	for _, run := range resend {
		if stopping[run.ID] {
			continue
		}
		spec, err := m.relaunchSpec(db, run, info)
		if err != nil {
			slog.Error("Failed to resend plugin run", "run_id", run.ID, "error", err)
			continue
		}
		if spec != nil {
			response.Start = append(response.Start, *spec)
		}
	}

	if input.AllowStarts && !draining {
		starts, err := m.assignRuns(db, info, live, lingering, now)
		if err != nil {
			return response, err
		}
		response.Start = append(response.Start, starts...)
	}
	return response, nil
}

func validateRunnerInfo(info runnerproto.RunnerInfo) error {
	switch {
	case !runnerIDPattern.MatchString(info.ID):
		return fmt.Errorf("%w: runner id is invalid", ErrInvalidRunner)
	case strings.TrimSpace(info.Name) == "" || len(info.Name) > 100:
		return fmt.Errorf("%w: runner name is required", ErrInvalidRunner)
	case !pluginmanifest.ValidPlatform(info.Platform):
		return fmt.Errorf("%w: unsupported platform %q", ErrInvalidRunner, info.Platform)
	case info.Mode != models.PluginRunnerModeContainer && info.Mode != models.PluginRunnerModeEmbedded:
		return fmt.Errorf("%w: unsupported mode %q", ErrInvalidRunner, info.Mode)
	case !runnerproto.RunnerMemoryInRange(info.MemoryMB):
		return fmt.Errorf("%w: memory_mb is out of range", ErrInvalidRunner)
	case !runnerproto.RunnerRunsInRange(info.MaxRuns):
		return fmt.Errorf("%w: max_runs is out of range", ErrInvalidRunner)
	case len(info.Version) > 64:
		return fmt.Errorf("%w: version is too long", ErrInvalidRunner)
	}
	return nil
}

// upsertRunner records a runner's sync. A draining runner leaves the online
// list at once instead of looking available until it times out.
func upsertRunner(db *gorm.DB, info runnerproto.RunnerInfo, now time.Time, draining bool) error {
	isolation, err := encodeJSONMap(info.Isolation)
	if err != nil {
		return err
	}
	startedAt := info.StartedAt
	if startedAt.IsZero() || startedAt.After(now) {
		startedAt = now
	}
	lastSeen := now
	if draining {
		lastSeen = now.Add(-runnerOfflineAfter)
	}
	row := models.PluginRunner{
		ID:         info.ID,
		Name:       strings.TrimSpace(info.Name),
		Version:    info.Version,
		Platform:   info.Platform,
		Mode:       info.Mode,
		Isolation:  isolation,
		MemoryMB:   info.MemoryMB,
		MaxRuns:    info.MaxRuns,
		Egress:     info.Egress,
		StartedAt:  startedAt,
		LastSeenAt: lastSeen,
	}
	return db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"name", "version", "platform", "mode", "isolation", "memory_mb", "max_runs", "egress", "last_seen_at", "updated_at",
		}),
	}).Create(&row).Error
}

// renewRun extends a reported run's lease and records that it started.
func (m *Manager) renewRun(db *gorm.DB, run models.PluginRun, report runnerproto.RunReport, now time.Time) (models.PluginRun, error) {
	lease := now.Add(runLeaseDuration)
	updates := map[string]interface{}{"lease_expires_at": lease, "updated_at": now}
	becameRunning := run.Status == models.PluginRunStatusAssigned && report.State == runnerproto.RunStateRunning
	if becameRunning {
		startedAt := now
		if report.StartedAt != nil && !report.StartedAt.After(now) {
			startedAt = *report.StartedAt
		}
		updates["status"] = models.PluginRunStatusRunning
		updates["started_at"] = startedAt
		run.Status = models.PluginRunStatusRunning
		run.StartedAt = &startedAt
	}
	result := db.Model(&models.PluginRun{}).
		Where("id = ? AND runner_id = ? AND status IN ?", run.ID, run.RunnerID, models.PluginRunActiveStatuses).
		Updates(updates)
	if result.Error != nil {
		return run, result.Error
	}
	run.LeaseExpiresAt = lease
	if result.RowsAffected == 0 || !becameRunning {
		if result.RowsAffected > 0 {
			m.settleServiceBackoff(db, run, now)
		}
		return run, nil
	}
	err := db.Model(&models.Plugin{}).
		Where("id = ? AND enabled = ?", run.PluginID, true).
		Updates(map[string]interface{}{
			"runtime_state":   string(models.PluginRuntimeStateRunning),
			"health_status":   string(models.PluginHealthHealthy),
			"last_error":      nil,
			"last_started_at": now,
		}).Error
	return run, err
}

// settleServiceBackoff clears a service plugin's crash backoff once a run
// has stayed up for the stability window.
func (m *Manager) settleServiceBackoff(db *gorm.DB, run models.PluginRun, now time.Time) {
	if run.JobID != nil || run.StartedAt == nil || now.Sub(*run.StartedAt) < pluginStabilityWindow {
		return
	}
	if err := db.Model(&models.Plugin{}).
		Where("id = ? AND consecutive_failures <> 0", run.PluginID).
		Updates(map[string]interface{}{"consecutive_failures": 0, "next_retry_at": nil}).Error; err != nil {
		slog.Warn("Failed to clear plugin retry state", "plugin_id", run.PluginID, "error", err)
	}
}

// exitOutcome classifies a run its runner reports as exited, and returns the
// report with the message to record. A stop the CMS ordered and a stop the
// runner made on its own (shutdown, lost contact with the CMS, no capacity)
// both end as stopped: neither is the plugin's failure, so a service is not
// backed off and a job the plugin never claimed is queued again.
func exitOutcome(run models.PluginRun, report runnerproto.RunReport) (string, runnerproto.RunReport) {
	switch {
	case run.StopRequestedAt != nil:
		return models.PluginRunStatusStopped, report
	case report.StopReason != "":
		if strings.TrimSpace(report.Error) == "" {
			report.Error = "plugin runner stopped the run: " + report.StopReason
		}
		return models.PluginRunStatusStopped, report
	case report.ExitCode != nil && *report.ExitCode == 0 && report.Error == "":
		return models.PluginRunStatusSucceeded, report
	}
	return models.PluginRunStatusFailed, report
}

// collectStops returns stop orders for live runs that must end: a stop was
// requested, the job deadline passed, or the plugin is no longer allowed to
// run the package it was started with.
func (m *Manager) collectStops(db *gorm.DB, live []models.PluginRun, now time.Time) ([]runnerproto.StopOrder, error) {
	if len(live) == 0 {
		return nil, nil
	}
	pluginIDs := make([]string, 0, len(live))
	for _, run := range live {
		pluginIDs = append(pluginIDs, run.PluginID)
	}
	var records []models.Plugin
	if err := db.Select("id", "enabled", "approval_state", "package_checksum", "granted_permissions").
		Where("id IN ?", pluginIDs).Find(&records).Error; err != nil {
		return nil, err
	}
	byID := make(map[string]models.Plugin, len(records))
	for _, record := range records {
		byID[record.ID] = record
	}

	var stops []runnerproto.StopOrder
	for _, run := range live {
		reason := run.StopReason
		if run.StopRequestedAt == nil {
			record, ok := byID[run.PluginID]
			switch {
			case !ok:
				reason = "plugin was removed"
			case !record.Enabled:
				reason = "plugin was disabled"
			case record.ApprovalState != models.PluginApprovalApproved:
				reason = "plugin permissions were revoked"
			case record.PackageChecksum != run.PackageChecksum:
				reason = "plugin package was updated"
			case run.DeadlineAt != nil && now.After(*run.DeadlineAt):
				reason = "run reached its time limit"
			default:
				continue
			}
			if err := requestStopRuns(db, []string{run.ID}, reason); err != nil {
				return nil, err
			}
		}
		if reason == "" {
			reason = "stop requested"
		}
		if run.Status != models.PluginRunStatusStopping {
			if err := db.Model(&models.PluginRun{}).
				Where("id = ? AND status IN ?", run.ID, []string{models.PluginRunStatusAssigned, models.PluginRunStatusRunning}).
				Updates(map[string]interface{}{"status": models.PluginRunStatusStopping, "updated_at": now}).Error; err != nil {
				return nil, err
			}
		}
		stops = append(stops, runnerproto.StopOrder{RunID: run.ID, Reason: reason})
	}
	return stops, nil
}

// finishRun records a run's end, revokes its token, settles its job, and
// updates the plugin's visible state. It is a no-op when another sync or the
// sweep already finished the run.
func (m *Manager) finishRun(db *gorm.DB, run models.PluginRun, outcome string, report runnerproto.RunReport) error {
	return m.finishRunIf(db, run, outcome, report, time.Time{})
}

// finishRunIf is finishRun with a lease guard: when leaseExpiredBefore is
// set, the run ends only if its lease is still older than that instant, so a
// sync that renewed the lease after the sweep read it keeps the run alive.
func (m *Manager) finishRunIf(db *gorm.DB, run models.PluginRun, outcome string, report runnerproto.RunReport, leaseExpiredBefore time.Time) error {
	now := time.Now()
	message := truncateText(strings.TrimSpace(report.Error), maxRunErrorBytes)
	if outcome == models.PluginRunStatusFailed && message == "" {
		if report.ExitCode != nil {
			message = fmt.Sprintf("plugin exited with code %d", *report.ExitCode)
		} else {
			message = "plugin exited abnormally"
		}
	}
	if outcome == models.PluginRunStatusStopped && message == "" {
		message = run.StopReason
	}
	if run.JobID == nil && outcome == models.PluginRunStatusSucceeded {
		// A service is meant to keep running; a clean exit is still a crash
		// from the operator's point of view and goes through backoff.
		outcome = models.PluginRunStatusFailed
		message = "service plugin exited unexpectedly"
	}

	var finished bool
	var settledFiles []string
	err := db.Transaction(func(tx *gorm.DB) error {
		settledFiles = nil
		updates := map[string]interface{}{
			"status":      outcome,
			"finished_at": now,
			"error":       message,
			"updated_at":  now,
		}
		if report.ExitCode != nil {
			updates["exit_code"] = *report.ExitCode
		}
		if report.StartedAt != nil && run.StartedAt == nil {
			updates["started_at"] = *report.StartedAt
		}
		if report.LogTail != "" {
			updates["log_tail"] = truncateText(report.LogTail, maxRunLogTailBytes)
		}
		query := tx.Model(&models.PluginRun{}).
			Where("id = ? AND status IN ?", run.ID, models.PluginRunActiveStatuses)
		if !leaseExpiredBefore.IsZero() {
			query = query.Where("lease_expires_at < ?", leaseExpiredBefore)
		}
		result := query.Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		finished = true
		if err := revokeRunTokens(tx, []string{run.ID}); err != nil {
			return err
		}
		files, err := settleRunJobs(tx, run, outcome, message)
		if err != nil {
			return err
		}
		settledFiles = files
		return m.recordRunOutcome(tx, run, outcome, message, now)
	})
	if err != nil || !finished {
		return err
	}
	// Staged uploads go only once the failed jobs are committed: a rolled
	// back settle leaves the jobs active, and they still need their files.
	for _, path := range settledFiles {
		RemoveJobFile(path)
	}
	logLevel := slog.LevelInfo
	if outcome == models.PluginRunStatusFailed || outcome == models.PluginRunStatusLost {
		logLevel = slog.LevelWarn
	}
	slog.Log(context.Background(), logLevel, "Plugin run finished", "plugin_id", run.PluginID, "run_id", run.ID, "status", outcome, "error", message)
	return nil
}

// settleRunJobs fails the jobs a finished run left unfinished: the job the
// run was started for and every job it claimed, so a crashed service plugin
// cannot leave an import stuck in running. It returns the staged files of the
// jobs it failed, for the caller to remove after the transaction commits.
func settleRunJobs(tx *gorm.DB, run models.PluginRun, outcome, message string) ([]string, error) {
	running := string(models.PluginJobStatusRunning)
	query := tx.Where("run_id = ? AND status = ?", run.ID, running)
	if run.JobID != nil {
		query = tx.Where("(run_id = ? AND status = ?) OR id = ?", run.ID, running, *run.JobID)
	}
	var jobs []models.PluginJob
	if err := query.Find(&jobs).Error; err != nil {
		return nil, err
	}
	if len(jobs) == 0 {
		return nil, nil
	}
	requeue := false
	if outcome == models.PluginRunStatusLost || outcome == models.PluginRunStatusStopped {
		runnable, err := pluginCanRun(tx, run.PluginID)
		if err != nil {
			return nil, err
		}
		requeue = runnable
	}
	var files []string
	for _, job := range jobs {
		failed, err := settleRunJob(tx, job, requeue, message)
		if err != nil {
			return nil, err
		}
		if failed && job.FilePath != "" {
			files = append(files, job.FilePath)
		}
	}
	return files, nil
}

// pluginCanRun reports whether a plugin is still enabled and approved, so
// work left over from a run can be handed to the next one.
func pluginCanRun(tx *gorm.DB, pluginID string) (bool, error) {
	var record models.Plugin
	err := tx.Select("id", "enabled", "approval_state").First(&record, "id = ?", pluginID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return record.Enabled && record.ApprovalState == models.PluginApprovalApproved, nil
}

// settleRunJob fails one job its run left unfinished. A job the plugin never
// claimed goes back to pending when requeue is set (the run was lost or
// stopped, for example by a package update, and the plugin can still run),
// so the next run picks it up until its attempts are used. It reports whether
// the job was failed.
func settleRunJob(tx *gorm.DB, job models.PluginJob, requeue bool, message string) (bool, error) {
	switch job.Status {
	case string(models.PluginJobStatusPending):
		if requeue && job.Attempts < models.PluginJobMaxAttempts {
			return false, nil
		}
	case string(models.PluginJobStatusRunning):
	default:
		return false, nil
	}
	reason := "plugin stopped before finishing the job"
	if message != "" {
		reason = reason + ": " + message
	}
	return failJob(tx, job, reason)
}

// failJob marks an active job failed and reports whether it did. It leaves
// the staged upload in place, because tx may still roll back: callers remove
// it once the change is committed (see failJobNow).
func failJob(tx *gorm.DB, job models.PluginJob, reason string) (bool, error) {
	now := time.Now()
	result := tx.Model(&models.PluginJob{}).
		Where("id = ? AND status IN ?", job.ID, models.PluginJobActiveStatuses).
		Updates(map[string]interface{}{
			"status":      string(models.PluginJobStatusFailed),
			"message":     truncateText(reason, maxRunErrorBytes),
			"finished_at": now,
			"file_path":   "",
			"updated_at":  now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// failJobNow fails a job outside a transaction, where the update commits on
// its own, and then removes its staged upload.
func failJobNow(db *gorm.DB, job models.PluginJob, reason string) error {
	failed, err := failJob(db, job, reason)
	if err != nil {
		return err
	}
	if failed {
		RemoveJobFile(job.FilePath)
	}
	return nil
}

// recordRunOutcome moves the plugin's visible state to match a finished run
// and schedules a backoff before a crashed service is started again.
func (m *Manager) recordRunOutcome(tx *gorm.DB, run models.PluginRun, outcome, message string, now time.Time) error {
	var record models.Plugin
	if err := tx.Select("id", "enabled", "lifecycle", "consecutive_failures").First(&record, "id = ?", run.PluginID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	updates := map[string]interface{}{}
	switch {
	case !record.Enabled:
		updates["runtime_state"] = string(models.PluginRuntimeStateDisabled)
		updates["health_status"] = string(models.PluginHealthInactive)
	case outcome == models.PluginRunStatusFailed || outcome == models.PluginRunStatusLost:
		updates["runtime_state"] = string(models.PluginRuntimeStateFailed)
		updates["health_status"] = string(models.PluginHealthFailed)
		updates["last_error"] = message
		updates["restart_count"] = gorm.Expr("restart_count + 1")
		if record.Lifecycle == models.PluginLifecycleService {
			failures := record.ConsecutiveFailures + 1
			updates["consecutive_failures"] = failures
			updates["next_retry_at"] = now.Add(serviceRetryDelay(failures))
		}
	default:
		updates["runtime_state"] = string(models.PluginRuntimeStateStopped)
		updates["health_status"] = string(models.PluginHealthInactive)
		if outcome == models.PluginRunStatusSucceeded {
			updates["last_error"] = nil
		}
	}
	return tx.Model(&models.Plugin{}).Where("id = ?", record.ID).Updates(updates).Error
}

func serviceRetryDelay(failures int) time.Duration {
	shift := failures - 1
	if shift < 0 {
		shift = 0
	}
	if shift > startRetryMaxShift {
		shift = startRetryMaxShift
	}
	delay := startRetryBaseDelay << shift
	if delay > startRetryMaxDelay {
		delay = startRetryMaxDelay
	}
	return delay
}

// assignRuns starts as many eligible plugins as the runner has room for.
// Memory is the budget that matters on small hosts: a run is only assigned
// when its declared ceiling fits next to the runs already there.
// lingering are runs the CMS no longer owns but the runner still reports
// alive (being stopped): they hold their slot and memory until they exit, and
// the runner would refuse a launch that does not fit next to them.
func (m *Manager) assignRuns(db *gorm.DB, info runnerproto.RunnerInfo, live []models.PluginRun, lingering []runnerproto.RunReport, now time.Time) ([]runnerproto.LaunchSpec, error) {
	usedMemory := 0
	for _, run := range live {
		usedMemory += run.MemoryLimitMB
	}
	for _, report := range lingering {
		usedMemory += max(report.MemoryLimitMB, runnerproto.MinMemoryMB)
	}
	freeMemory := info.MemoryMB - usedMemory
	freeSlots := info.MaxRuns - len(live) - len(lingering)
	if freeSlots <= 0 || freeMemory < pluginmanifest.MinMemoryMB {
		return nil, nil
	}

	var records []models.Plugin
	activeRun := db.Model(&models.PluginRun{}).Select("1").
		Where("plugin_runs.plugin_id = plugins.id AND plugin_runs.status IN ?", models.PluginRunActiveStatuses)
	pendingJob := db.Model(&models.PluginJob{}).Select("1").
		Where("plugin_jobs.plugin_id = plugins.id AND plugin_jobs.status = ? AND plugin_jobs.attempts < ?",
			string(models.PluginJobStatusPending), models.PluginJobMaxAttempts)
	err := db.Where("kind = ? AND managed = ? AND enabled = ? AND approval_state = ?",
		string(models.PluginKindSidecar), true, true, models.PluginApprovalApproved).
		Where("NOT EXISTS (?)", activeRun).
		Where("(lifecycle = ? AND (next_retry_at IS NULL OR next_retry_at <= ?)) OR (lifecycle = ? AND EXISTS (?))",
			models.PluginLifecycleService, now, models.PluginLifecycleJob, pendingJob).
		Order("updated_at ASC").
		Find(&records).Error
	if err != nil {
		return nil, err
	}

	var starts []runnerproto.LaunchSpec
	for _, record := range records {
		if freeSlots <= 0 {
			break
		}
		manifest, err := sidecarManifest(record)
		if err != nil {
			m.markSidecarBroken(db, record.ID, "stored manifest is invalid: "+err.Error())
			continue
		}
		// A cheap pre-filter; createRun decides on the locked, current row.
		if !runnerCanHost(info, manifest) || manifest.Resources.MemoryMB > freeMemory {
			continue
		}
		spec, err := m.createRun(db, record.ID, info, freeMemory, now)
		if err != nil {
			return starts, err
		}
		if spec == nil {
			continue
		}
		starts = append(starts, *spec)
		freeSlots--
		freeMemory -= spec.MemoryLimitMB
	}
	return starts, nil
}

func runnerCanHost(info runnerproto.RunnerInfo, manifest pluginmanifest.Manifest) bool {
	return hostRefusal(info, manifest) == ""
}

// hostRefusal explains why a runner can never run a plugin: it needs a
// binary for the runner's platform, network:public needs an egress proxy,
// and the plugin's memory ceiling must fit the runner's whole budget. It is
// empty when the runner can run it.
func hostRefusal(info runnerproto.RunnerInfo, manifest pluginmanifest.Manifest) string {
	if _, ok := manifest.Entrypoint(info.Platform); !ok {
		return fmt.Sprintf("the package has no binary for %s", info.Platform)
	}
	if slices.Contains(manifest.Permissions, pluginmanifest.PermissionNetworkPublic) && !info.Egress {
		return "the plugin needs internet access and the runner has no egress proxy"
	}
	if manifest.Resources.MemoryMB > info.MemoryMB {
		return fmt.Sprintf("the plugin needs %d MB of memory and the runner allows %d MB", manifest.Resources.MemoryMB, info.MemoryMB)
	}
	return ""
}

// requireReapproval withdraws the grant of a plugin whose manifest asks for
// more than was approved, disables it, and records a security event. It is
// guarded on the plugin still being approved, so the event is written once.
func (m *Manager) requireReapproval(db *gorm.DB, pluginID, message string) {
	var audit bool
	err := db.Transaction(func(tx *gorm.DB) error {
		var record models.Plugin
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&record, "id = ?", pluginID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if record.ApprovalState != models.PluginApprovalApproved {
			return nil
		}
		manifest, err := sidecarManifest(record)
		if err != nil || pluginmanifest.IsSubset(manifest.Permissions, record.GrantedPermissions) {
			// Changed meanwhile; createRun decides again on the next sync.
			return nil
		}
		now := time.Now()
		if err := tx.Model(&models.Plugin{}).Where("id = ?", record.ID).Updates(map[string]interface{}{
			"approval_state":        models.PluginApprovalPending,
			"requested_permissions": models.JSONStringSlice(manifest.Permissions),
			"granted_permissions":   models.JSONStringSlice{},
			"approved_at":           nil,
			"approved_by":           nil,
			"enabled":               false,
			"disabled_at":           now,
			"runtime_state":         string(models.PluginRuntimeStateFailed),
			"health_status":         string(models.PluginHealthFailed),
			"last_error":            message,
			"updated_at":            now,
		}).Error; err != nil {
			return err
		}
		audit = true
		return requestStopActiveRuns(tx, record.ID, "plugin permissions were revoked")
	})
	if err != nil {
		slog.Error("Failed to send plugin back for approval", "plugin_id", pluginID, "error", err)
		return
	}
	if audit {
		auditPluginSecurity(db, pluginID, "run blocked: manifest requests permissions that are not granted; approval withdrawn")
	}
}

func (m *Manager) markSidecarBroken(db *gorm.DB, pluginID, message string) {
	if err := db.Model(&models.Plugin{}).
		Where("id = ? AND (runtime_state <> ? OR last_error IS DISTINCT FROM ?)", pluginID, string(models.PluginRuntimeStateFailed), message).
		Updates(map[string]interface{}{
			"runtime_state": string(models.PluginRuntimeStateFailed),
			"health_status": string(models.PluginHealthFailed),
			"last_error":    message,
		}).Error; err != nil {
		slog.Error("Failed to record sidecar failure", "plugin_id", pluginID, "error", err)
	}
}

// createRun inserts a run, claims a job for job plugins, and mints the run's
// token in one transaction. The plugin row is locked and re-read first, so
// the run always uses the package and grants current at that moment: a
// package update, revoke, or disable either committed before (and is seen
// here) or waits for this transaction and then stops the new run. The partial
// unique index on active runs makes a concurrent assignment of the same
// plugin fail cleanly, so it is skipped. maxMemoryMB is what the runner has
// left; a run that no longer fits is skipped.
func (m *Manager) createRun(db *gorm.DB, pluginID string, info runnerproto.RunnerInfo, maxMemoryMB int, now time.Time) (*runnerproto.LaunchSpec, error) {
	var (
		spec     *runnerproto.LaunchSpec
		broken   string
		security bool
	)
	err := db.Transaction(func(tx *gorm.DB) error {
		var record models.Plugin
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&record, "id = ?", pluginID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errRunNotEligible
			}
			return err
		}
		if record.Kind != string(models.PluginKindSidecar) || !record.Managed || !record.Enabled ||
			record.ApprovalState != models.PluginApprovalApproved {
			return errRunNotEligible
		}
		manifest, err := sidecarManifest(record)
		if err != nil {
			broken = "stored manifest is invalid: " + err.Error()
			return errRunNotEligible
		}
		if !runnerCanHost(info, manifest) || manifest.Resources.MemoryMB > maxMemoryMB {
			return errRunNotEligible
		}
		granted := []string(record.GrantedPermissions)
		if !pluginmanifest.IsSubset(manifest.Permissions, granted) {
			// The stored grant no longer covers the manifest. Never run with
			// permissions the admin did not approve; send the plugin back for
			// approval so this is found (and audited) once, not every sync.
			broken = "the plugin requests permissions that were not approved; approve it again"
			security = true
			return errRunNotEligible
		}
		siteID := pluginSiteID(record)
		if siteID == "" {
			broken = "plugin has no site"
			return errRunNotEligible
		}

		run := models.PluginRun{
			PluginID:        record.ID,
			RunnerID:        info.ID,
			Status:          models.PluginRunStatusAssigned,
			PluginVersion:   record.Version,
			PackageChecksum: record.PackageChecksum,
			MemoryLimitMB:   manifest.Resources.MemoryMB,
			LeaseExpiresAt:  now.Add(runLeaseDuration),
		}
		createdBy := ""
		if record.ApprovedBy != nil {
			createdBy = *record.ApprovedBy
		}
		var job *models.PluginJob
		if manifest.Lifecycle == pluginmanifest.LifecycleJob {
			var pending models.PluginJob
			err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
				Where("plugin_id = ? AND status = ? AND attempts < ?", record.ID, string(models.PluginJobStatusPending), models.PluginJobMaxAttempts).
				Order("created_at ASC").First(&pending).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errRunNotEligible
			}
			if err != nil {
				return err
			}
			if err := tx.Model(&models.PluginJob{}).Where("id = ?", pending.ID).
				Updates(map[string]interface{}{"attempts": gorm.Expr("attempts + 1"), "updated_at": now}).Error; err != nil {
				return err
			}
			job = &pending
			run.JobID = &pending.ID
			deadline := now.Add(time.Duration(manifest.Resources.TimeoutMinutes) * time.Minute)
			run.DeadlineAt = &deadline
			if pending.CreatedBy != nil {
				createdBy = *pending.CreatedBy
			}
		}

		if err := tx.Create(&run).Error; err != nil {
			if database.IsUniqueViolation(err) {
				// Another sync assigned this plugin first; roll back the
				// job claim too.
				return errRunNotEligible
			}
			return err
		}
		token, err := mintRunToken(tx, run, siteID, granted, createdBy)
		if err != nil {
			return err
		}
		spec = launchSpec(run, record, manifest, info, siteID, granted, token, job)
		return nil
	})
	if security {
		m.requireReapproval(db, pluginID, broken)
	} else if broken != "" {
		m.markSidecarBroken(db, pluginID, broken)
	}
	if errors.Is(err, errRunNotEligible) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	slog.Info("Plugin run assigned", "plugin_id", pluginID, "run_id", spec.RunID, "runner_id", info.ID, "job_id", spec.JobID)
	return spec, nil
}

func mintRunToken(tx *gorm.DB, run models.PluginRun, siteID string, granted []string, createdBy string) (string, error) {
	var expiresAt *time.Time
	if run.DeadlineAt != nil {
		expiry := run.DeadlineAt.Add(runTokenGrace)
		expiresAt = &expiry
	}
	_, token, err := plugintokens.CreateWithDB(tx, plugintokens.CreateInput{
		PluginID:  run.PluginID,
		SiteID:    siteID,
		RunID:     run.ID,
		Name:      "run " + run.ID,
		Scopes:    pluginmanifest.TokenScopes(granted),
		ExpiresAt: expiresAt,
		CreatedBy: createdBy,
	})
	return token, err
}

func launchSpec(run models.PluginRun, record models.Plugin, manifest pluginmanifest.Manifest, info runnerproto.RunnerInfo, siteID string, granted []string, token string, job *models.PluginJob) *runnerproto.LaunchSpec {
	entrypoint, _ := manifest.Entrypoint(info.Platform)
	env := make(map[string]string, len(manifest.Env))
	for key, value := range manifest.Env {
		env[key] = value
	}
	spec := &runnerproto.LaunchSpec{
		RunID:           run.ID,
		PluginID:        record.ID,
		PluginVersion:   record.Version,
		SiteID:          siteID,
		Lifecycle:       string(manifest.Lifecycle),
		PackageChecksum: run.PackageChecksum,
		PackageSize:     record.PackageSize,
		Entrypoint:      entrypoint,
		Args:            append([]string{}, manifest.Args...),
		Env:             env,
		Token:           token,
		Permissions:     append([]string{}, granted...),
		MemoryLimitMB:   run.MemoryLimitMB,
		Deadline:        run.DeadlineAt,
	}
	if job != nil {
		spec.JobID = job.ID
	}
	return spec
}

// relaunchSpec rebuilds the launch of an assigned run the runner never
// received. Only token hashes are stored, so the old token is revoked and a
// fresh one minted.
func (m *Manager) relaunchSpec(db *gorm.DB, run models.PluginRun, info runnerproto.RunnerInfo) (*runnerproto.LaunchSpec, error) {
	var spec *runnerproto.LaunchSpec
	err := db.Transaction(func(tx *gorm.DB) error {
		// Like createRun, mint the token from the locked, current row so a
		// relaunch never carries grants that were revoked or narrowed.
		var record models.Plugin
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&record, "id = ?", run.PluginID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if record.PackageChecksum != run.PackageChecksum || !record.Enabled ||
			record.ApprovalState != models.PluginApprovalApproved {
			return nil
		}
		manifest, err := sidecarManifest(record)
		if err != nil {
			return err
		}
		granted := []string(record.GrantedPermissions)
		if !pluginmanifest.IsSubset(manifest.Permissions, granted) {
			return nil
		}
		siteID := pluginSiteID(record)
		var job *models.PluginJob
		createdBy := ""
		if record.ApprovedBy != nil {
			createdBy = *record.ApprovedBy
		}
		if run.JobID != nil {
			var loaded models.PluginJob
			if err := tx.First(&loaded, "id = ?", *run.JobID).Error; err != nil {
				return err
			}
			job = &loaded
			if loaded.CreatedBy != nil {
				createdBy = *loaded.CreatedBy
			}
		}
		if err := revokeRunTokens(tx, []string{run.ID}); err != nil {
			return err
		}
		token, err := mintRunToken(tx, run, siteID, granted, createdBy)
		if err != nil {
			return err
		}
		spec = launchSpec(run, record, manifest, info, siteID, granted, token, job)
		return nil
	})
	return spec, err
}

// OpenRunPackage opens the package of an active run for the runner that owns
// it. Packages are immutable files named by checksum, so the runner verifies
// the bytes it receives against the run's checksum.
func (m *Manager) OpenRunPackage(ctx context.Context, runnerID, runID string) (*os.File, models.PluginRun, error) {
	var run models.PluginRun
	err := database.DB.WithContext(ctx).
		Where("id = ? AND runner_id = ? AND status IN ?", runID, runnerID, models.PluginRunActiveStatuses).
		First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, run, ErrRunnerUnauthorized
	}
	if err != nil {
		return nil, run, err
	}
	baseDir, err := m.pluginBaseDir()
	if err != nil {
		return nil, run, err
	}
	path := filepath.Join(baseDir, run.PluginID, run.PackageChecksum+packageFileSuffix)
	file, err := os.Open(path)
	if err != nil {
		return nil, run, fmt.Errorf("open plugin package: %w", err)
	}
	return file, run, nil
}

// ReportPackageMismatch records a runner's checksum failure. The bytes on the
// shared plugin volume no longer match what was installed, which is either
// corruption or tampering; either way the admin must see it.
func (m *Manager) ReportPackageMismatch(ctx context.Context, run models.PluginRun, detail string) {
	auditPluginSecurity(database.DB.WithContext(ctx), run.PluginID, "package checksum mismatch on runner "+run.RunnerID+": "+detail)
}

// SweepRuns is the elected worker's janitor for runs and runners. It ends
// runs whose runner stopped renewing their lease, fails jobs that used all
// their attempts, and drops stale runner rows and old run history.
func (m *Manager) SweepRuns(ctx context.Context) error {
	db := database.DB.WithContext(ctx)
	now := time.Now()
	var errs []error

	var expired []models.PluginRun
	if err := db.Where("status IN ? AND lease_expires_at < ?", models.PluginRunActiveStatuses, now).
		Limit(200).Find(&expired).Error; err != nil {
		return err
	}
	for _, run := range expired {
		outcome := models.PluginRunStatusLost
		message := "plugin runner stopped responding"
		if run.StopRequestedAt != nil {
			outcome = models.PluginRunStatusStopped
			message = ""
		}
		if err := m.finishRunIf(db, run, outcome, runnerproto.RunReport{Error: message}, now); err != nil {
			errs = append(errs, err)
		}
	}

	var exhausted []models.PluginJob
	activeRunForJob := db.Model(&models.PluginRun{}).Select("1").
		Where("plugin_runs.job_id = plugin_jobs.id AND plugin_runs.status IN ?", models.PluginRunActiveStatuses)
	if err := db.Where("status = ? AND attempts >= ?", string(models.PluginJobStatusPending), models.PluginJobMaxAttempts).
		Where("NOT EXISTS (?)", activeRunForJob).Limit(200).Find(&exhausted).Error; err != nil {
		errs = append(errs, err)
	}
	for _, job := range exhausted {
		reason := fmt.Sprintf("plugin could not start the job after %d attempts", models.PluginJobMaxAttempts)
		if err := failJobNow(db, job, reason); err != nil {
			errs = append(errs, err)
		}
	}

	// A running job whose run has ended can never finish. Settling a run
	// fails its claimed jobs, so this only catches a claim that raced the
	// end of its run; it must also run before old runs are deleted, which
	// would clear the job's run_id and break chk_plugin_jobs_running_run.
	var orphaned []models.PluginJob
	activeClaimRun := db.Model(&models.PluginRun{}).Select("1").
		Where("plugin_runs.id = plugin_jobs.run_id AND plugin_runs.status IN ?", models.PluginRunActiveStatuses)
	if err := db.Where("status = ?", string(models.PluginJobStatusRunning)).
		Where("NOT EXISTS (?)", activeClaimRun).Limit(200).Find(&orphaned).Error; err != nil {
		errs = append(errs, err)
	}
	for _, job := range orphaned {
		if err := failJobNow(db, job, "plugin stopped before finishing the job"); err != nil {
			errs = append(errs, err)
		}
	}

	if err := m.reportUnhostable(db, now); err != nil {
		errs = append(errs, err)
	}

	staleRunner := now.Add(-runnerForgetAfter)
	activeOnRunner := db.Model(&models.PluginRun{}).Select("1").
		Where("plugin_runs.runner_id = plugin_runners.id AND plugin_runs.status IN ?", models.PluginRunActiveStatuses)
	if err := db.Where("last_seen_at < ?", staleRunner).Where("NOT EXISTS (?)", activeOnRunner).
		Delete(&models.PluginRunner{}).Error; err != nil {
		errs = append(errs, err)
	}

	// Run rows cascade to their tokens.
	if err := db.Where("status NOT IN ? AND finished_at < ?", models.PluginRunActiveStatuses, now.Add(-finishedRunRetention)).
		Delete(&models.PluginRun{}).Error; err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

const unhostablePrefix = "no connected plugin runner can run this plugin: "

// reportUnhostable finds plugins waiting to run that no connected runner can
// ever run (no binary for its platform, no egress proxy, too little memory).
// The plugin shows why, and a job that waits past unhostableJobTimeout fails
// with the reason instead of staying queued forever. With no runner
// connected the Plugins page already says so and jobs wait for one.
func (m *Manager) reportUnhostable(db *gorm.DB, now time.Time) error {
	var runners []models.PluginRunner
	if err := db.Where("last_seen_at >= ?", now.Add(-runnerOfflineAfter)).Find(&runners).Error; err != nil {
		return err
	}
	if len(runners) == 0 {
		return nil
	}
	activeRun := db.Model(&models.PluginRun{}).Select("1").
		Where("plugin_runs.plugin_id = plugins.id AND plugin_runs.status IN ?", models.PluginRunActiveStatuses)
	pendingJob := db.Model(&models.PluginJob{}).Select("1").
		Where("plugin_jobs.plugin_id = plugins.id AND plugin_jobs.status = ?", string(models.PluginJobStatusPending))
	var records []models.Plugin
	if err := db.Where("kind = ? AND managed = ? AND enabled = ? AND approval_state = ?",
		string(models.PluginKindSidecar), true, true, models.PluginApprovalApproved).
		Where("NOT EXISTS (?)", activeRun).
		Where("lifecycle = ? OR EXISTS (?)", models.PluginLifecycleService, pendingJob).
		Find(&records).Error; err != nil {
		return err
	}

	var errs []error
	for _, record := range records {
		manifest, err := sidecarManifest(record)
		if err != nil {
			continue // assignRuns already marks an invalid manifest
		}
		refusal := ""
		for _, runner := range runners {
			reason := hostRefusal(runnerproto.RunnerInfo{
				Platform: runner.Platform,
				MemoryMB: runner.MemoryMB,
				Egress:   runner.Egress,
			}, manifest)
			if reason == "" {
				refusal = ""
				break
			}
			if refusal == "" {
				refusal = reason
			}
		}
		if refusal == "" {
			// A runner that can run it is connected now; drop the old notice.
			if record.LastError != nil && strings.HasPrefix(*record.LastError, unhostablePrefix) {
				if err := db.Model(&models.Plugin{}).
					Where("id = ? AND last_error = ?", record.ID, *record.LastError).
					Updates(map[string]interface{}{
						"runtime_state": string(models.PluginRuntimeStateStopped),
						"health_status": string(models.PluginHealthInactive),
						"last_error":    nil,
					}).Error; err != nil {
					errs = append(errs, err)
				}
			}
			continue
		}
		message := unhostablePrefix + refusal
		m.markSidecarBroken(db, record.ID, message)

		var stale []models.PluginJob
		if err := db.Where("plugin_id = ? AND status = ? AND created_at < ?",
			record.ID, string(models.PluginJobStatusPending), now.Add(-unhostableJobTimeout)).
			Find(&stale).Error; err != nil {
			errs = append(errs, err)
			continue
		}
		for _, job := range stale {
			if err := failJobNow(db, job, message); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// RunnerStatus reports whether sidecars can run here and how well they are
// isolated, in words an admin can act on.
func (m *Manager) RunnerStatus(ctx context.Context) (RunnerStatus, error) {
	status := RunnerStatus{
		Mode:     config.PluginRunnerExternal,
		Runners:  []RunnerSummary{},
		Warnings: []IsolationNotice{},
	}
	if m.cfg != nil {
		status.Mode = m.cfg.PluginRunnerMode
	}
	status.Configured = status.Mode == config.PluginRunnerEmbedded ||
		(status.Mode == config.PluginRunnerExternal && m.cfg != nil && m.cfg.PluginRunnerSecret != "")
	if m.cfg != nil && m.cfg.PluginRunnerConfigError != "" {
		status.Warnings = append(status.Warnings, IsolationNotice{
			Code:    "runner_misconfigured",
			Message: "Sidecar plugins are turned off because a plugin runner setting is invalid: " + m.cfg.PluginRunnerConfigError + ". The rest of the CMS is unaffected.",
		})
		return status, nil
	}
	if status.Mode == config.PluginRunnerDisabled {
		status.Warnings = append(status.Warnings, IsolationNotice{
			Code:    "runner_disabled",
			Message: "Sidecar plugins are turned off on this server (PLUGIN_RUNNER_MODE=disabled). They can be installed and approved but will not run.",
		})
		return status, nil
	}
	if !status.Configured {
		status.Warnings = append(status.Warnings, IsolationNotice{
			Code:    "runner_secret_missing",
			Message: "PLUGIN_RUNNER_SECRET is not set, so no plugin runner can connect. Set it on the CMS and on the plugin-runner service.",
		})
	}

	db := database.DB.WithContext(ctx)
	var runners []models.PluginRunner
	if err := db.Where("last_seen_at >= ?", time.Now().Add(-runnerOfflineAfter)).
		Order("started_at DESC").Find(&runners).Error; err != nil {
		return status, err
	}
	type runCount struct {
		RunnerID string
		Count    int
	}
	var counts []runCount
	if err := db.Model(&models.PluginRun{}).Select("runner_id, count(*) AS count").
		Where("status IN ?", models.PluginRunActiveStatuses).Group("runner_id").Scan(&counts).Error; err != nil {
		return status, err
	}
	active := make(map[string]int, len(counts))
	for _, count := range counts {
		active[count.RunnerID] = count.Count
	}

	notices := map[string]bool{}
	addNotice := func(code, message string) {
		if notices[code] {
			return
		}
		notices[code] = true
		status.Warnings = append(status.Warnings, IsolationNotice{Code: code, Message: message})
	}
	for _, runner := range runners {
		isolation := runnerIsolation(runner.Isolation)
		status.Runners = append(status.Runners, RunnerSummary{
			ID:         runner.ID,
			Name:       runner.Name,
			Version:    runner.Version,
			Platform:   runner.Platform,
			Mode:       runner.Mode,
			Isolation:  isolation,
			MemoryMB:   runner.MemoryMB,
			MaxRuns:    runner.MaxRuns,
			Egress:     runner.Egress,
			ActiveRuns: active[runner.ID],
			StartedAt:  runner.StartedAt,
			LastSeenAt: runner.LastSeenAt,
		})
		for _, notice := range isolationNotices(runner, isolation) {
			addNotice(notice.Code, notice.Message)
		}
	}
	status.Online = len(status.Runners) > 0
	if !status.Online && status.Configured {
		addNotice("runner_offline", "No plugin runner is connected. Sidecar plugins will wait until one is running.")
	}
	return status, nil
}

func runnerIsolation(raw models.JSONMap) runnerproto.Isolation {
	var isolation runnerproto.Isolation
	if err := decodeJSONMap(raw, &isolation); err != nil {
		return runnerproto.Isolation{NetworkFence: runnerproto.NetworkFenceNone}
	}
	return isolation
}

func isolationNotices(runner models.PluginRunner, isolation runnerproto.Isolation) []IsolationNotice {
	var notices []IsolationNotice
	if runner.Mode == models.PluginRunnerModeEmbedded {
		notices = append(notices, IsolationNotice{
			Code:    "embedded_runner",
			Message: "Plugins run inside the CMS container. They share its CPU and memory, and a misbehaving plugin can slow the CMS down. Run a separate plugin-runner service for stronger isolation.",
		})
	}
	if !isolation.SecretsFenced {
		notices = append(notices, IsolationNotice{
			Code:    "secrets_exposed",
			Message: "Plugins may be able to read CMS secrets on this host. Only approve plugins you trust, or run a separate plugin-runner service.",
		})
	}
	if !isolation.FilesystemFence {
		notices = append(notices, IsolationNotice{
			Code:    "no_filesystem_fence",
			Message: "This kernel does not support Landlock, so plugins are not limited to their own files.",
		})
	}
	switch isolation.NetworkFence {
	case runnerproto.NetworkFenceDeployment:
	case runnerproto.NetworkFenceLandlock:
		// Landlock limits destination ports, not addresses: a plugin can
		// still reach other hosts that listen on the CMS or proxy port.
		notices = append(notices, IsolationNotice{
			Code:    "partial_network_fence",
			Message: "Plugins are limited to the CMS and egress proxy ports but not to their addresses, so they could reach other hosts on those ports. Run the plugin runner on an isolated network (the Compose plugins network, the systemd unit, or the Helm plugin NetworkPolicy) to block them.",
		})
	default:
		notices = append(notices, IsolationNotice{
			Code:    "no_network_fence",
			Message: "Plugins can open network connections directly instead of only through the egress proxy.",
		})
	}
	if !isolation.PerRunLimits {
		notices = append(notices, IsolationNotice{
			Code:    "shared_limits",
			Message: "Plugin runs share the runner's memory and CPU limit instead of getting their own.",
		})
	}
	return notices
}
