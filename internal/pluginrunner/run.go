package pluginrunner

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

type run struct {
	spec runnerproto.LaunchSpec

	mu         sync.Mutex
	state      string
	startedAt  *time.Time
	exitedAt   *time.Time
	exitCode   *int
	errMessage string
	logTail    string
	process    *sandboxProcess
	cancel     context.CancelFunc
	stopReason string
	stopTimer  *time.Timer
	// failure is why the runner itself ended the run (a broken limit). It is
	// reported as the run's error, unlike a requested stop.
	failure string
}

func newRun(spec runnerproto.LaunchSpec) *run {
	return &run{spec: spec, state: runnerproto.RunStateStarting}
}

func (r *run) report() runnerproto.RunReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	report := runnerproto.RunReport{
		RunID:     r.spec.RunID,
		State:     r.state,
		StartedAt: r.startedAt,
		ExitedAt:  r.exitedAt,
		ExitCode:  r.exitCode,

		MemoryLimitMB: r.spec.MemoryLimitMB,
	}
	if r.state == runnerproto.RunStateExited {
		report.Error = r.errMessage
		report.LogTail = r.logTail
		if r.failure == "" {
			// A run the runner broke off for a limit is a failure; any other
			// stop (ordered, shutdown, lost CMS, refused) is not the plugin's.
			report.StopReason = r.stopReason
		}
	}
	return report
}

func (r *run) exited() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state == runnerproto.RunStateExited
}

// bindCancel lets a stop abort preparation. It reports false when the run
// was stopped before preparation began.
func (r *run) bindCancel(cancel context.CancelFunc) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopReason != "" || r.state == runnerproto.RunStateExited {
		r.markExitedLocked(nil, "stopped before start: "+r.stopReason, "")
		return false
	}
	r.cancel = cancel
	return true
}

// started records the live process. It reports false when a stop arrived
// meanwhile, in which case the caller terminates the process.
func (r *run) started(process *sandboxProcess) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now().UTC()
	r.process = process
	r.startedAt = &now
	r.state = runnerproto.RunStateRunning
	slog.Info("Plugin run started", "run_id", r.spec.RunID, "plugin_id", r.spec.PluginID)
	return r.stopReason == ""
}

func (r *run) fail(message string) {
	r.failWithLog(message, "")
}

func (r *run) failWithLog(message, tail string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == runnerproto.RunStateExited {
		return
	}
	switch {
	case r.failure != "":
		message = r.failure
	case r.stopReason != "":
		// A stop canceled the preparation; that is why it ended.
		message = "stopped before start: " + r.stopReason
	}
	slog.Warn("Plugin run could not start", "run_id", r.spec.RunID, "plugin_id", r.spec.PluginID, "error", message)
	r.markExitedLocked(nil, message, tail)
}

// refuse ends a run the runner cannot take right now because it is full. It
// is reported as stopped, not failed, so the CMS hands the work out again.
func (r *run) refuse(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == runnerproto.RunStateExited {
		return
	}
	r.stopReason = reason
	slog.Warn("Plugin run refused", "run_id", r.spec.RunID, "plugin_id", r.spec.PluginID, "reason", reason)
	r.markExitedLocked(nil, "runner refused the run: "+reason, "")
}

func (r *run) finish(exitCode int, message, tail string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopTimer != nil {
		r.stopTimer.Stop()
	}
	switch {
	case r.failure != "":
		message = r.failure
	case r.stopReason != "" && message != "" && !strings.Contains(message, "memory limit"):
		// A stopped process exits by signal; that is the expected outcome.
		message = ""
	}
	r.markExitedLocked(&exitCode, message, tail)
	slog.Info("Plugin run exited", "run_id", r.spec.RunID, "plugin_id", r.spec.PluginID, "exit_code", exitCode, "error", message)
}

func (r *run) markExitedLocked(exitCode *int, message, tail string) {
	now := time.Now().UTC()
	r.state = runnerproto.RunStateExited
	r.exitedAt = &now
	r.exitCode = exitCode
	r.errMessage = message
	r.logTail = tail
	r.process = nil
}

// abort kills a run that broke a runner limit at once, without the grace a
// requested stop gets, and reports it as failed with message.
func (r *run) abort(message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == runnerproto.RunStateExited || r.failure != "" {
		return
	}
	r.failure = message
	if r.stopReason == "" {
		r.stopReason = message
	}
	if r.process == nil {
		if r.cancel != nil {
			r.cancel()
		}
		return
	}
	r.process.kill()
}

// stop asks the plugin to exit with SIGTERM and kills its process group if
// it is still alive after the grace period.
func (r *run) stop(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == runnerproto.RunStateExited || r.stopReason != "" {
		return
	}
	if reason == "" {
		reason = "stop requested"
	}
	r.stopReason = reason
	slog.Info("Stopping plugin run", "run_id", r.spec.RunID, "plugin_id", r.spec.PluginID, "reason", reason)
	if r.process == nil {
		if r.cancel != nil {
			r.cancel()
		}
		return
	}
	process := r.process
	process.terminate()
	r.stopTimer = time.AfterFunc(stopGrace, process.kill)
}
