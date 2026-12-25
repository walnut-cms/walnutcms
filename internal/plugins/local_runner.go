package plugins

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/pluginegress"
	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
	"github.com/walnut-cms/walnutcms/internal/plugintokens"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

// Admission admits one unit of CMS work the way an HTTP request is
// admitted: it returns a release func, or false while a restore drains the
// instance. services.TryEnterAPIRequest is the production implementation.
type Admission func() (func(), bool)

// LocalRunnerControl connects an embedded runner to this manager without
// HTTP or a shared secret. It implements pluginrunner.Control. Every call is
// admitted like an HTTP request, so an embedded runner pauses during a
// restore exactly as an external runner does when the API answers 503.
type LocalRunnerControl struct {
	manager *Manager
	admit   Admission
	paused  func() bool
}

// LocalRunnerControl returns the in-process control channel. No plugin is
// started while paused reports true.
func (m *Manager) LocalRunnerControl(admit Admission, paused func() bool) *LocalRunnerControl {
	return &LocalRunnerControl{manager: m, admit: admit, paused: paused}
}

// enter joins the maintenance drain set for one call.
func enter(admit Admission) (func(), error) {
	if admit == nil {
		return func() {}, nil
	}
	leave, ok := admit()
	if !ok {
		return nil, ErrMaintenance
	}
	return leave, nil
}

func (c *LocalRunnerControl) Sync(ctx context.Context, runnerID string, req runnerproto.SyncRequest) (runnerproto.SyncResponse, error) {
	if req.Runner.ID != runnerID {
		return runnerproto.SyncResponse{}, ErrInvalidRunner
	}
	leave, err := enter(c.admit)
	if err != nil {
		return runnerproto.SyncResponse{}, err
	}
	defer leave()
	return c.manager.RunnerSync(ctx, RunnerSyncInput{Request: req, AllowStarts: c.paused == nil || !c.paused()})
}

func (c *LocalRunnerControl) DownloadPackage(ctx context.Context, runnerID, runID string, dst io.Writer) error {
	leave, err := enter(c.admit)
	if err != nil {
		return err
	}
	defer leave()
	file, _, err := c.manager.OpenRunPackage(ctx, runnerID, runID)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.Copy(dst, file)
	return err
}

func (c *LocalRunnerControl) ReportPackageMismatch(ctx context.Context, runnerID, runID, detail string) error {
	leave, err := enter(c.admit)
	if err != nil {
		return err
	}
	defer leave()
	file, run, err := c.manager.OpenRunPackage(ctx, runnerID, runID)
	if err != nil && run.ID == "" {
		return err
	}
	if file != nil {
		_ = file.Close()
	}
	c.manager.ReportPackageMismatch(ctx, run, detail)
	return nil
}

// LocalEgressAuthorizer validates plugin tokens for an in-process egress
// proxy. It implements pluginegress.Authorizer. Admit gates each check like
// an HTTP request, so the proxy fails closed during a restore.
type LocalEgressAuthorizer struct {
	Admit Admission
}

func (a LocalEgressAuthorizer) AuthorizeEgress(_ context.Context, token string) (string, error) {
	leave, err := enter(a.Admit)
	if err != nil {
		return "", err
	}
	defer leave()
	info, err := plugintokens.Validate(strings.TrimSpace(token))
	if err != nil {
		if errors.Is(err, plugintokens.ErrInvalid) {
			return "", pluginegress.ErrDenied
		}
		return "", err
	}
	if !info.HasScope(pluginmanifest.PermissionNetworkPublic) {
		return "", pluginegress.ErrDenied
	}
	return info.RunID, nil
}
