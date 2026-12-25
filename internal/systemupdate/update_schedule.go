package systemupdate

import (
	"context"
	"log/slog"
	"time"
)

const (
	automaticCheckAge      = 24 * time.Hour
	automaticCheckInterval = time.Hour
	automaticCheckDelay    = time.Minute // after the agent starts
	automaticCheckTimeout  = time.Minute
)

// checkForUpdatesDaily keeps the reported latest version current without an
// admin asking. A failed check is retried an hour later.
func (a *Agent) checkForUpdatesDaily(ctx context.Context) {
	timer := time.NewTimer(automaticCheckDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			a.checkAutomatically(ctx, time.Now())
			timer.Reset(automaticCheckInterval)
		}
	}
}

// checkAutomatically runs one due check. It never reports a failure or a
// "checking" phase to admins, and never replaces the status of an operation
// that is running, waiting for review, or stopped with work to resume.
func (a *Agent) checkAutomatically(ctx context.Context, now time.Time) {
	a.mu.Lock()
	before := a.status
	a.mu.Unlock()
	if !automaticCheckDue(before, now) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, automaticCheckTimeout)
	defer cancel()
	manifest, status, err := a.check(ctx)
	if err != nil {
		slog.Warn("Automatic update check failed", "error", err)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.status != before {
		return
	}
	a.manifest = &manifest
	a.status = status
	if err := a.persistLocked(); err != nil {
		slog.Warn("Could not save the automatic update check", "error", err)
	}
}

func automaticCheckDue(status Status, now time.Time) bool {
	if !status.Supported {
		return false
	}
	for _, last := range []*time.Time{status.CheckedAt, status.CompletedAt} {
		if last != nil && now.Sub(*last) < automaticCheckAge {
			return false
		}
	}
	switch status.Phase {
	case PhaseIdle, PhaseAvailable, PhaseComplete:
		return true
	case PhaseFailed:
		return status.OperationID == ""
	default:
		return false
	}
}
