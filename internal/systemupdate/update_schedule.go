package systemupdate

import (
	"context"
	"log/slog"
	"time"
)

const (
	automaticCheckInterval = time.Hour
	automaticCheckDelay    = 10 * time.Second // after the agent starts
	automaticCheckTimeout  = time.Minute
	operationResultAge     = 24 * time.Hour
)

// checkForUpdatesHourly keeps the reported latest version current without an
// admin asking. A finished operation clears it, so that asks for a check at once.
func (a *Agent) checkForUpdatesHourly(ctx context.Context) {
	timer := time.NewTimer(automaticCheckDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-a.checkRequested:
		}
		a.checkAutomatically(ctx, time.Now())
		timer.Reset(automaticCheckInterval)
	}
}

// requestAutomaticCheck never blocks. A process that does not serve, such as an
// operator command, has nothing to wake.
func (a *Agent) requestAutomaticCheck() {
	select {
	case a.checkRequested <- struct{}{}:
	default:
	}
}

// checkAutomatically runs one check. It never reports a failure or a
// "checking" phase to admins, and never replaces the status of an operation
// that is running, waiting for review, or stopped with work to resume.
func (a *Agent) checkAutomatically(ctx context.Context, now time.Time) {
	before := a.CurrentStatus()
	if !automaticCheckAllowed(before) {
		return
	}
	checkCtx, cancel := context.WithTimeout(ctx, automaticCheckTimeout)
	defer cancel()
	manifest, status, err := a.check(checkCtx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("Automatic update check failed", "error", err)
		}
		return
	}
	if showsOperationResult(before, status, now) {
		status = withOperationResult(status, before)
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

func automaticCheckAllowed(status Status) bool {
	if !status.Supported {
		return false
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

// showsOperationResult reports whether admins should still see how the last
// operation ended. A newer release matters more than a finished upgrade, but
// after a rollback there almost always is one: the release it left.
func showsOperationResult(operation, checked Status, now time.Time) bool {
	if operation.Phase != PhaseComplete || operation.CompletedAt == nil || now.Sub(*operation.CompletedAt) >= operationResultAge {
		return false
	}
	return operation.Action != "upgrade" || !checked.UpdateAvailable
}

func withOperationResult(checked, operation Status) Status {
	checked.Phase = operation.Phase
	checked.Message = operation.Message
	checked.Action = operation.Action
	checked.JobID = operation.JobID
	checked.OperationID = operation.OperationID
	checked.RecoveryPointPath = operation.RecoveryPointPath
	checked.CompletedAt = operation.CompletedAt
	return checked
}
