package services

import (
	"context"
	"log/slog"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
)

// The render dispatcher runs on the elected worker and sleeps until there is
// work: a job is queued (PostgreSQL NOTIFY from any replica, or a local wake
// from this one) or a failed job's retry falls due. A long safety interval
// covers notifications lost while the listener reconnects, so an idle
// installation renders nothing and issues one indexed query every few minutes.

const (
	imageRenderChannel        = "walnut_image_render"
	imageRenderSafetyInterval = 5 * time.Minute
	imageRenderBatch          = 10
)

var imageRenderWake = database.Subscribe(imageRenderChannel)

// WakeImageRenderer prompts this process's dispatcher to look for due jobs.
// It never blocks; on a replica that is not the elected worker it is a no-op.
func WakeImageRenderer() {
	database.Wake(imageRenderChannel)
}

// notifyRenderQueued wakes the elected worker on any replica. PostgreSQL
// delivers the notification only when tx commits.
func notifyRenderQueued(tx *gorm.DB) error {
	return database.Notify(tx, imageRenderChannel)
}

func (s *Scheduler) runImageRenderDispatcher(ctx context.Context) {
	for ctx.Err() == nil {
		func() {
			leave := EnterMaintenanceWork()
			defer leave()
			if IsMaintenanceMode() {
				return
			}
			service := NewImageVariantService(database.GetDB().WithContext(ctx), webhooksvc.SystemEventContext("asset_worker"))
			if _, err := service.ProcessRenderJobs(ctx, imageRenderBatch, nil); err != nil && ctx.Err() == nil {
				slog.Error("Image render error", "error", err)
			}
		}()
		// Every attempted job is published or rescheduled, so the earliest due
		// time is either remaining backlog (now) or a future retry.
		wait := imageRenderSafetyInterval
		if next, err := NewImageVariantService(database.GetDB().WithContext(ctx), webhooksvc.EventContext{}).NextRenderDue(ctx); err != nil {
			if ctx.Err() == nil {
				slog.Warn("Image render schedule lookup failed", "error", err)
			}
		} else if next != nil {
			wait = min(wait, max(time.Until(*next), time.Second))
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-imageRenderWake:
			timer.Stop()
		case <-timer.C:
		}
	}
}
