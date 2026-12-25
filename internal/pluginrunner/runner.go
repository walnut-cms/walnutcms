// Package pluginrunner executes sidecar plugins. A runner pulls work from
// the CMS (see runnerproto), downloads and verifies plugin packages, and
// starts each run in a sandbox: its own process group, a work directory of
// its own, a clean environment holding only the run token, and on Linux a
// Landlock domain that limits files and network ports. The runner never
// holds database credentials or CMS secrets.
package pluginrunner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

// Control is how a runner talks to the CMS: over HTTP for a plugin-runner
// service, or in process for an embedded runner.
type Control interface {
	Sync(ctx context.Context, runnerID string, req runnerproto.SyncRequest) (runnerproto.SyncResponse, error)
	DownloadPackage(ctx context.Context, runnerID, runID string, dst io.Writer) error
	ReportPackageMismatch(ctx context.Context, runnerID, runID, detail string) error
}

type Config struct {
	Name    string
	Mode    string
	Version string
	// Dir holds the package cache, run work directories, and plugin logs.
	Dir string
	// MemoryMB is the budget shared by concurrent runs; MaxRuns caps them.
	MemoryMB int
	MaxRuns  int
	// DiskMB is the scratch space concurrent runs may fill together in their
	// work directories (see disk.go).
	DiskMB int
	// PluginCMSURL is the base URL plugins use for the plugin API.
	PluginCMSURL string
	// EgressProxyURL is the proxy network:public plugins use. Empty means
	// this runner offers no internet access.
	EgressProxyURL string
	// NetworkFence is the network fence the deployment provides, one of the
	// NetworkFence* values; empty when it provides none.
	NetworkFence string
	// CgroupDir is a delegated cgroup v2 directory for per-run limits.
	CgroupDir string
	// ExecPath is the binary implementing the plugin-exec sandbox shim.
	ExecPath string
}

// Network fences a deployment can declare (PLUGIN_RUNNER_NETWORK_FENCE).
const (
	// NetworkFenceIsolated means the deployment gives plugins no direct route
	// out: an internal Docker network or a Kubernetes NetworkPolicy.
	NetworkFenceIsolated = runnerproto.NetworkFenceDeployment
	// NetworkFenceLoopback means the deployment limits plugins to this host's
	// loopback addresses (systemd IPAddressAllow=localhost). Every local port
	// is still reachable, so it fences the network only together with
	// Landlock port rules (ABI 4).
	NetworkFenceLoopback = "loopback"
)

// ParseNetworkFence reads a PLUGIN_RUNNER_NETWORK_FENCE value.
func ParseNetworkFence(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	switch value {
	case "", NetworkFenceIsolated, NetworkFenceLoopback:
		return value, nil
	}
	return "", fmt.Errorf("PLUGIN_RUNNER_NETWORK_FENCE must be %q, %q, or empty, got %q", NetworkFenceIsolated, NetworkFenceLoopback, raw)
}

const (
	defaultSyncInterval = 5 * time.Second
	minSyncInterval     = time.Second
	maxSyncInterval     = 30 * time.Second
	syncTimeout         = 20 * time.Second
	// failSafeAfter stops every run when the CMS has been unreachable for
	// almost a lease: the CMS is about to mark them lost and revoke their
	// tokens, so nothing they do could be recorded anyway.
	failSafeAfter = 40 * time.Second
	stopGrace     = 10 * time.Second
	// deadlineGrace lets the CMS deliver a deadline stop first; the runner
	// enforces it itself only if the CMS is unreachable.
	deadlineGrace      = time.Minute
	packageGCInterval  = 10 * time.Minute
	packageIdleExpiry  = time.Hour
	maxLaunchesPerSync = 16
)

type Runner struct {
	cfg       Config
	control   Control
	id        string
	startedAt time.Time
	sandbox   *sandbox
	packages  *packageCache
	platform  string

	mu   sync.Mutex
	runs map[string]*run
	wake chan struct{}
}

func New(cfg Config, control Control) (*Runner, error) {
	if control == nil {
		return nil, errors.New("plugin runner needs a CMS control channel")
	}
	if cfg.Mode != runnerproto.ModeContainer && cfg.Mode != runnerproto.ModeEmbedded {
		return nil, fmt.Errorf("unsupported runner mode %q", cfg.Mode)
	}
	if !runnerproto.RunnerMemoryInRange(cfg.MemoryMB) {
		return nil, fmt.Errorf("runner memory must be between %d and %d MB, got %d", runnerproto.MinMemoryMB, runnerproto.MaxRunnerMemoryMB, cfg.MemoryMB)
	}
	if !runnerproto.RunnerRunsInRange(cfg.MaxRuns) {
		return nil, fmt.Errorf("runner max runs must be between 1 and %d, got %d", runnerproto.MaxRunnerRuns, cfg.MaxRuns)
	}
	if !runnerproto.RunnerDiskInRange(cfg.DiskMB) {
		return nil, fmt.Errorf("runner disk budget must be between %d and %d MB, got %d", runnerproto.MinRunnerDiskMB, runnerproto.MaxRunnerDiskMB, cfg.DiskMB)
	}
	if _, err := url.ParseRequestURI(cfg.PluginCMSURL); err != nil {
		return nil, fmt.Errorf("plugin CMS URL is invalid: %w", err)
	}
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name, _ = os.Hostname()
		if cfg.Name == "" {
			cfg.Name = "plugin-runner"
		}
	}
	dir, err := filepath.Abs(cfg.Dir)
	if err != nil {
		return nil, err
	}
	cfg.Dir = dir
	for _, sub := range []string{"packages", "runs", "logs"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return nil, fmt.Errorf("prepare runner directory: %w", err)
		}
	}
	// Work directories of a previous runner process belong to runs that
	// died with it (their processes were killed with the runner).
	if entries, err := os.ReadDir(filepath.Join(dir, "runs")); err == nil {
		for _, entry := range entries {
			_ = os.RemoveAll(filepath.Join(dir, "runs", entry.Name()))
		}
	}
	idBytes := make([]byte, 12)
	if _, err := rand.Read(idBytes); err != nil {
		return nil, err
	}
	sb, err := newSandbox(cfg)
	if err != nil {
		return nil, err
	}
	r := &Runner{
		cfg:       cfg,
		control:   control,
		id:        "runner-" + hex.EncodeToString(idBytes),
		startedAt: time.Now().UTC(),
		sandbox:   sb,
		platform:  pluginmanifest.CurrentPlatform(),
		runs:      make(map[string]*run),
		wake:      make(chan struct{}, 1),
	}
	r.packages = newPackageCache(filepath.Join(dir, "packages"), control, r.id)
	return r, nil
}

func (r *Runner) ID() string { return r.id }

func (r *Runner) Isolation() runnerproto.Isolation { return r.sandbox.isolation }

func (r *Runner) info() runnerproto.RunnerInfo {
	return runnerproto.RunnerInfo{
		ID:        r.id,
		Name:      r.cfg.Name,
		Version:   r.cfg.Version,
		Platform:  r.platform,
		Mode:      r.cfg.Mode,
		Isolation: r.sandbox.isolation,
		MemoryMB:  r.cfg.MemoryMB,
		MaxRuns:   r.cfg.MaxRuns,
		Egress:    r.cfg.EgressProxyURL != "",
		StartedAt: r.startedAt,
	}
}

// Run syncs with the CMS until ctx ends, then stops every run.
func (r *Runner) Run(ctx context.Context) error {
	slog.Info("Plugin runner started", "runner_id", r.id, "mode", r.cfg.Mode, "platform", r.platform,
		"memory_mb", r.cfg.MemoryMB, "max_runs", r.cfg.MaxRuns, "disk_mb", r.cfg.DiskMB, "isolation", r.sandbox.isolation)
	diskCtx, stopDiskWatch := context.WithCancel(ctx)
	defer stopDiskWatch()
	go r.watchDisk(diskCtx)
	lastSync := time.Now()
	lastGC := time.Now()
	failures := 0
	interval := defaultSyncInterval
	for {
		resp, err := r.syncOnce(ctx, false)
		switch {
		case err == nil:
			if failures > 0 {
				slog.Info("Plugin runner reconnected to the CMS", "runner_id", r.id)
			}
			failures = 0
			lastSync = time.Now()
			interval = clampInterval(time.Duration(resp.NextSyncMillis) * time.Millisecond)
			r.apply(ctx, resp)
		case ctx.Err() != nil:
		default:
			failures++
			if failures == 1 || failures%12 == 0 {
				slog.Warn("Plugin runner cannot reach the CMS", "runner_id", r.id, "error", err, "failures", failures)
			}
			if time.Since(lastSync) > failSafeAfter {
				r.stopAll("lost contact with the CMS")
			}
			interval = clampInterval(time.Duration(failures) * time.Second)
		}
		if time.Since(lastGC) > packageGCInterval {
			lastGC = time.Now()
			r.packages.collect(r.activeChecksums(), packageIdleExpiry)
		}
		r.enforceDeadlines()

		select {
		case <-ctx.Done():
			r.shutdown()
			return nil
		case <-time.After(interval):
		case <-r.wake:
		}
	}
}

func clampInterval(d time.Duration) time.Duration {
	if d <= 0 {
		return defaultSyncInterval
	}
	if d < minSyncInterval {
		return minSyncInterval
	}
	if d > maxSyncInterval {
		return maxSyncInterval
	}
	return d
}

func (r *Runner) wakeUp() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// syncOnce reports this runner's runs. draining marks the final sync of a
// runner that is exiting, so the CMS hands it no new work it would drop.
func (r *Runner) syncOnce(ctx context.Context, draining bool) (runnerproto.SyncResponse, error) {
	syncCtx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	return r.control.Sync(syncCtx, r.id, runnerproto.SyncRequest{Runner: r.info(), Runs: r.reports(), Draining: draining})
}

func (r *Runner) reports() []runnerproto.RunReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	reports := make([]runnerproto.RunReport, 0, len(r.runs))
	for _, run := range r.runs {
		reports = append(reports, run.report())
	}
	return reports
}

func (r *Runner) apply(ctx context.Context, resp runnerproto.SyncResponse) {
	for _, runID := range resp.Forget {
		r.mu.Lock()
		if run, ok := r.runs[runID]; ok && run.exited() {
			delete(r.runs, runID)
		}
		r.mu.Unlock()
	}
	for _, order := range resp.Stop {
		r.mu.Lock()
		run := r.runs[order.RunID]
		r.mu.Unlock()
		if run != nil {
			run.stop(order.Reason)
		}
	}
	for i, spec := range resp.Start {
		if i >= maxLaunchesPerSync {
			break
		}
		r.launch(ctx, spec)
	}
}

// launch registers a run and starts it in the background. A spec the runner
// cannot honor still becomes a run, one that exits at once with the reason,
// so the CMS records why instead of reassigning it forever. A launch refused
// only because the runner is full is reported as stopped, so the CMS assigns
// the work again once there is room.
func (r *Runner) launch(ctx context.Context, spec runnerproto.LaunchSpec) {
	r.mu.Lock()
	if _, exists := r.runs[spec.RunID]; exists {
		r.mu.Unlock()
		return
	}
	run := newRun(spec)
	r.runs[spec.RunID] = run
	full := r.capacityRefusalLocked(spec)
	r.mu.Unlock()

	if full != "" {
		run.refuse(full)
		r.wakeUp()
		return
	}
	if invalid := validateSpec(spec, r.platform); invalid != "" {
		run.fail(invalid)
		r.wakeUp()
		return
	}
	go func() {
		r.execute(ctx, run)
		r.wakeUp()
	}()
}

func (r *Runner) capacityRefusalLocked(spec runnerproto.LaunchSpec) string {
	active, memory := 0, 0
	for id, run := range r.runs {
		if id == spec.RunID || run.exited() {
			continue
		}
		active++
		memory += run.spec.MemoryLimitMB
	}
	if active >= r.cfg.MaxRuns || memory+spec.MemoryLimitMB > r.cfg.MemoryMB {
		return "runner is at capacity"
	}
	return ""
}

func validateSpec(spec runnerproto.LaunchSpec, platform string) string {
	switch {
	case spec.RunID == "" || spec.PluginID == "" || spec.Token == "":
		return "launch is missing its run, plugin, or token"
	case len(spec.PackageChecksum) != 64:
		return "launch has an invalid package checksum"
	case spec.MemoryLimitMB < pluginmanifest.MinMemoryMB || spec.MemoryLimitMB > pluginmanifest.MaxMemoryMB:
		return "launch has an invalid memory limit"
	}
	if strings.ContainsAny(spec.RunID, `/\.`) || strings.ContainsAny(spec.PluginID, `/\`) {
		return "launch has an unsafe identifier"
	}
	if _, err := pluginmanifest.CleanPackagePath(spec.Entrypoint); err != nil {
		return "launch has an unsafe entrypoint"
	}
	if platform == "" {
		return "runner platform is unknown"
	}
	return ""
}

func (r *Runner) execute(ctx context.Context, run *run) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if !run.bindCancel(cancel) {
		return
	}

	pkgDir, err := r.packages.ensure(runCtx, run.spec, r.platform)
	if err != nil {
		run.fail("prepare package: " + err.Error())
		return
	}
	defer r.packages.release(run.spec.PackageChecksum)

	workDir := r.runWorkDir(run.spec.RunID)
	defer os.RemoveAll(workDir)
	if err := os.MkdirAll(filepath.Join(workDir, "tmp"), 0o700); err != nil {
		run.fail("prepare work directory: " + err.Error())
		return
	}
	logDir := filepath.Join(r.cfg.Dir, "logs", run.spec.PluginID)
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		run.fail("prepare log directory: " + err.Error())
		return
	}
	output, err := openRunLog(run.spec.PluginID, logDir, runLogMaxBytes)
	if err != nil {
		run.fail("open plugin log: " + err.Error())
		return
	}
	defer output.Close()
	fmt.Fprintf(output, "--- run %s of %s %s started %s ---\n", run.spec.RunID, run.spec.PluginID, run.spec.PluginVersion, time.Now().UTC().Format(time.RFC3339))

	process, err := r.sandbox.start(sandboxLaunch{
		spec:       run.spec,
		packageDir: pkgDir,
		workDir:    workDir,
		env:        r.pluginEnv(run.spec, workDir),
		output:     output,
	})
	if err != nil {
		run.failWithLog("start plugin: "+err.Error(), output.Tail())
		return
	}
	if !run.started(process) {
		// A stop arrived while the process was starting.
		process.terminate()
		go func() {
			time.Sleep(stopGrace)
			process.kill()
		}()
	}
	r.wakeUp()

	exitCode, waitErr := process.wait()
	message := ""
	if waitErr != nil {
		message = waitErr.Error()
	}
	if exitCode != 0 && message == "" {
		message = fmt.Sprintf("plugin exited with code %d", exitCode)
	}
	if process.oomKilled() {
		message = fmt.Sprintf("plugin exceeded its %d MB memory limit", run.spec.MemoryLimitMB)
	}
	run.finish(exitCode, message, output.Tail())
}

// pluginEnv is everything a plugin process sees in its environment. Nothing
// is inherited from the runner, so runner and CMS secrets never leak in.
func (r *Runner) pluginEnv(spec runnerproto.LaunchSpec, workDir string) []string {
	env := map[string]string{}
	for key, value := range spec.Env {
		env[key] = value
	}
	if runtime.GOOS == "windows" {
		for _, key := range []string{"PATH", "SystemRoot", "SYSTEMROOT", "WINDIR"} {
			if value, ok := os.LookupEnv(key); ok {
				env[key] = value
			}
		}
		env["USERPROFILE"] = workDir
		env["TEMP"] = filepath.Join(workDir, "tmp")
		env["TMP"] = filepath.Join(workDir, "tmp")
	} else {
		env["PATH"] = "/usr/local/bin:/usr/bin:/bin"
	}
	env["HOME"] = workDir
	env["TMPDIR"] = filepath.Join(workDir, "tmp")
	env["LANG"] = "C.UTF-8"
	env["GOMEMLIMIT"] = fmt.Sprintf("%dMiB", spec.MemoryLimitMB*9/10)
	env["CMS_URL"] = strings.TrimRight(r.cfg.PluginCMSURL, "/")
	env["CMS_TOKEN"] = spec.Token
	env["CMS_RUN_ID"] = spec.RunID
	env["CMS_PLUGIN_ID"] = spec.PluginID
	env["CMS_PLUGIN_VERSION"] = spec.PluginVersion
	env["CMS_SITE_ID"] = spec.SiteID
	env["CMS_LIFECYCLE"] = spec.Lifecycle
	env["CMS_PERMISSIONS"] = strings.Join(spec.Permissions, ",")
	if spec.JobID != "" {
		env["CMS_JOB_ID"] = spec.JobID
	}
	if proxy := r.proxyURL(spec); proxy != "" {
		noProxy := "localhost,127.0.0.1"
		if parsed, err := url.Parse(r.cfg.PluginCMSURL); err == nil && parsed.Hostname() != "" {
			noProxy = parsed.Hostname() + "," + noProxy
		}
		// CMS_EGRESS_PROXY names the proxy explicitly for clients that
		// ignore the standard variables on purpose, such as SSRF-hardened
		// ones.
		env["CMS_EGRESS_PROXY"] = proxy
		for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
			env[key] = proxy
		}
		env["NO_PROXY"] = noProxy
		env["no_proxy"] = noProxy
	}
	out := make([]string, 0, len(env))
	for key, value := range env {
		out = append(out, key+"="+value)
	}
	return out
}

// proxyURL embeds the run token as proxy credentials so standard HTTP
// clients authenticate to the egress proxy without plugin code changes.
func (r *Runner) proxyURL(spec runnerproto.LaunchSpec) string {
	if r.cfg.EgressProxyURL == "" {
		return ""
	}
	granted := false
	for _, permission := range spec.Permissions {
		if permission == pluginmanifest.PermissionNetworkPublic {
			granted = true
		}
	}
	if !granted {
		return ""
	}
	parsed, err := url.Parse(r.cfg.EgressProxyURL)
	if err != nil {
		return ""
	}
	parsed.User = url.UserPassword("run", spec.Token)
	return parsed.String()
}

func (r *Runner) activeChecksums() map[string]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	active := map[string]bool{}
	for _, run := range r.runs {
		if !run.exited() {
			active[run.spec.PackageChecksum] = true
		}
	}
	return active
}

// enforceDeadlines stops job runs that outlived their deadline. The CMS
// normally sends the stop; this covers a CMS that cannot be reached.
func (r *Runner) enforceDeadlines() {
	now := time.Now()
	r.mu.Lock()
	var overdue []*run
	for _, run := range r.runs {
		if run.spec.Deadline != nil && now.After(run.spec.Deadline.Add(deadlineGrace)) && !run.exited() {
			overdue = append(overdue, run)
		}
	}
	r.mu.Unlock()
	for _, run := range overdue {
		run.stop("run reached its time limit")
	}
}

func (r *Runner) stopAll(reason string) {
	r.mu.Lock()
	runs := make([]*run, 0, len(r.runs))
	for _, run := range r.runs {
		runs = append(runs, run)
	}
	r.mu.Unlock()
	for _, run := range runs {
		run.stop(reason)
	}
}

// shutdown stops every run, waits for them within the grace period, and
// reports the exits so the CMS does not have to wait for leases to lapse.
func (r *Runner) shutdown() {
	r.stopAll("plugin runner is shutting down")
	deadline := time.Now().Add(stopGrace + 2*time.Second)
	for time.Now().Before(deadline) {
		if len(r.activeChecksums()) == 0 {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := r.syncOnce(ctx, true); err != nil {
		slog.Warn("Final plugin runner sync failed; the CMS will expire the runs", "runner_id", r.id, "error", err)
	}
	slog.Info("Plugin runner stopped", "runner_id", r.id)
}
