package services

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/walnut-cms/walnutcms/internal/agentauth"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"

	"gorm.io/gorm"
)

type Scheduler struct {
	db       *gorm.DB
	interval time.Duration
}

func NewScheduler(db *gorm.DB) *Scheduler {
	return &Scheduler{
		db:       db,
		interval: 1 * time.Minute,
	}
}

func (s *Scheduler) Start(ctx context.Context) {
	var workers sync.WaitGroup
	workers.Add(1)
	go func() {
		defer workers.Done()
		s.runImageRenderDispatcher(ctx)
	}()
	for _, job := range []struct {
		run      func(context.Context)
		interval time.Duration
	}{{s.publishDueContent, s.interval}, {s.runHousekeeping, s.interval}, {s.retryAssets, s.interval}, {s.sweepPluginRuns, pluginRunSweepInterval}} {
		workers.Add(1)
		go func(run func(context.Context), interval time.Duration) {
			defer workers.Done()
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				if ctx.Err() != nil {
					return
				}
				func() {
					leave := EnterMaintenanceWork()
					defer leave()
					if IsBackgroundWorkPaused() {
						return
					}
					run(ctx)
				}()
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}(job.run, job.interval)
	}
	slog.Info("Scheduler started")
	workers.Wait()
	slog.Info("Scheduler stopped")
}

func (s *Scheduler) publishDueContent(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	service := NewContentService(database.GetDB().WithContext(ctx)).WithWebhookEvents(webhooksvc.SystemEventContext("scheduler"))
	if err := service.PublishScheduledEntries(); err != nil {
		slog.Error("Scheduler error", "error", err)
	}
}
func (s *Scheduler) runHousekeeping(ctx context.Context) {
	cleanupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := CleanupExpiredDeviceProofs(cleanupCtx, database.GetDB(), time.Now()); err != nil {
		slog.Error("Device proof cleanup error", "error", err)
	}
	if err := CleanupExpiredPasswordChanges(cleanupCtx, database.GetDB(), time.Now()); err != nil {
		slog.Error("Pending password cleanup error", "error", err)
	}
	if err := agentauth.Cleanup(cleanupCtx, database.GetDB(), time.Now()); err != nil {
		slog.Error("AI app connection cleanup error", "error", err)
	}
	if err := GetBackupCoordinator().RunDueScheduledBackup(); err != nil {
		slog.Error("Backup scheduler error", "error", err)
	}
	if manager := plugins.Get(); manager != nil {
		if err := manager.PruneSupersededPackages(cleanupCtx); err != nil {
			slog.Warn("Plugin package cleanup error", "error", err)
		}
	}
}

// pluginRunSweepInterval is well inside the run lease, so a run whose runner
// vanished is marked lost and its token revoked within about a minute.
const pluginRunSweepInterval = 15 * time.Second

// sweepPluginRuns ends plugin runs whose runner stopped renewing them and
// fails jobs that could not be started.
func (s *Scheduler) sweepPluginRuns(ctx context.Context) {
	manager := plugins.Get()
	if manager == nil {
		return
	}
	sweepCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := manager.SweepRuns(sweepCtx); err != nil {
		slog.Error("Plugin run sweep error", "error", err)
	}
}
func (s *Scheduler) retryAssets(ctx context.Context) {
	deletionCtx, cancelDeletion := context.WithTimeout(ctx, 30*time.Second)
	deletionErr := NewAssetDeletionService(database.GetDB().WithContext(deletionCtx), nil).
		WithWebhookEvents(webhooksvc.SystemEventContext("asset_worker")).RetryPending(deletionCtx, 100)
	cancelDeletion()
	if deletionErr != nil {
		slog.Warn("Asset deletion retry error", "error", deletionErr)
	}

	variantCtx, cancelVariants := context.WithTimeout(ctx, 30*time.Second)
	defer cancelVariants()
	if err := NewImageVariantService(database.GetDB().WithContext(variantCtx), webhooksvc.SystemEventContext("asset_worker")).
		RetryDeletions(variantCtx, 100, nil); err != nil {
		slog.Warn("Image variant deletion retry error", "error", err)
	}
}
