package plugins

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrUnavailable     = errors.New("plugin unavailable")
	ErrNotConfigured   = errors.New("plugin not configured")
	ErrNotFound        = errors.New("plugin not found")
	ErrInvalidPackage  = errors.New("invalid plugin package")
	ErrVersionNotNewer = errors.New("plugin package version is not newer")
	ErrInvalidJob      = errors.New("invalid plugin job")
	ErrJobConflict     = errors.New("plugin job conflict")
	ErrNotSidecar      = errors.New("plugin is not a managed sidecar")
	// ErrApprovalRequired blocks enabling a sidecar whose permissions a
	// super admin has not approved.
	ErrApprovalRequired = errors.New("plugin permissions must be approved first")
	// ErrApprovalMismatch rejects an approval that does not match the
	// plugin's current permission request.
	ErrApprovalMismatch = errors.New("approval does not match the requested permissions")
	// ErrRunnerUnauthorized rejects a runner request for a run it does not own.
	ErrRunnerUnauthorized = errors.New("run is not assigned to this runner")
	// ErrInvalidRunner rejects a sync whose runner description is malformed.
	ErrInvalidRunner = errors.New("invalid plugin runner")
	// ErrMaintenance pauses in-process runner calls while a restore drains
	// the instance; the runner retries as it would after an HTTP 503.
	ErrMaintenance = errors.New("a restore is in progress")
)

// ConfigError explains why a plugin cannot run with its settings: Missing
// lists required fields without a value, Reason describes a value that cannot
// be used.
type ConfigError struct {
	Missing []string
	Reason  string
}

func (e *ConfigError) Error() string {
	if len(e.Missing) > 0 {
		return fmt.Sprintf("%v: %s", ErrNotConfigured, strings.Join(e.Missing, ", "))
	}
	return fmt.Sprintf("%v: %s", ErrNotConfigured, e.Reason)
}

func (e *ConfigError) Unwrap() error {
	return ErrNotConfigured
}

// RuntimeError marks a failure that belongs to a single plugin's runtime —
// misconfiguration, a crashed start, or a panic inside plugin code — rather
// than to the reconciliation control plane (database reads/writes). Runtime
// faults are isolated incidents: the plugin is marked failed and skipped
// while the rest of the CMS keeps converging and serving.
type RuntimeError struct {
	PluginID string
	Err      error
}

// ControlPlaneError marks persistence, coordination, or host bookkeeping
// failures that must still propagate even when they accompany a runtime
// fault.
type ControlPlaneError struct{ Err error }

func (e *ControlPlaneError) Error() string {
	if e == nil || e.Err == nil {
		return "plugin control-plane error"
	}
	return e.Err.Error()
}

func (e *ControlPlaneError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *RuntimeError) Error() string {
	if e == nil || e.Err == nil {
		return "plugin runtime error"
	}
	return fmt.Sprintf("plugin %s runtime error: %v", e.PluginID, e.Err)
}

func (e *RuntimeError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// IsRuntimeFault reports whether err describes a single plugin's runtime
// failure that must be isolated instead of failing reconciliation. Anything
// else (database failures, coordination failures) is a control-plane error
// and must keep propagating so startup and the maintenance work gate can
// fail closed.
func IsRuntimeFault(err error) bool {
	if err == nil {
		return false
	}
	var controlErr *ControlPlaneError
	if errors.As(err, &controlErr) {
		return false
	}
	var runtimeErr *RuntimeError
	if errors.As(err, &runtimeErr) {
		return true
	}
	return errors.Is(err, ErrNotConfigured) || errors.Is(err, ErrUnavailable)
}
