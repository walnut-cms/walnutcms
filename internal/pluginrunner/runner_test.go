package pluginrunner

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

// helperModeEnv makes the test binary act as a plugin. The runner hands a
// plugin only the environment its launch spec names, so the mode travels
// in the spec and the leak check below proves nothing else gets through.
const (
	helperModeEnv = "PLUGIN_TEST_MODE"
	leakEnv       = "PLUGINRUNNER_TEST_SECRET"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == ExecShimCommand {
		os.Exit(RunExecShim())
	}
	switch os.Getenv(helperModeEnv) {
	case "":
		os.Exit(m.Run())
	case "check-env":
		os.Exit(checkPluginEnv())
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "fence":
		os.Exit(probeFence())
	case "fill-disk":
		os.Exit(fillDisk())
	case "orphan":
		os.Exit(startChildHoldingOutput())
	case "parent":
		if code := startChildHoldingOutput(); code != 0 {
			os.Exit(code)
		}
		time.Sleep(time.Minute)
		os.Exit(0)
	default:
		if helper := linuxHelperModes[os.Getenv(helperModeEnv)]; helper != nil {
			os.Exit(helper())
		}
		os.Exit(3)
	}
}

// linuxHelperModes holds the modes that only compile on Linux.
var linuxHelperModes = map[string]func() int{}

func checkPluginEnv() int {
	if os.Getenv(leakEnv) != "" {
		fmt.Println("runner environment leaked into the plugin")
		return 10
	}
	if os.Getenv("CMS_TOKEN") != "cmsp_test" || os.Getenv("CMS_RUN_ID") == "" || os.Getenv("CMS_SITE_ID") != "site-1" {
		fmt.Println("missing run environment")
		return 11
	}
	if os.Getenv("HTTPS_PROXY") != "" || os.Getenv("CMS_EGRESS_PROXY") != "" {
		fmt.Println("proxy offered without network:public")
		return 12
	}
	fmt.Println("plugin environment ok")
	return 0
}

// probeFence tries what a sandboxed plugin must not be able to do. It exits
// 0 only when every attempt is refused.
func probeFence() int {
	if _, err := os.ReadFile(os.Getenv("FENCE_FILE")); err == nil {
		fmt.Println("read a file outside the sandbox")
		return 20
	}
	if _, err := os.ReadFile("/proc/" + os.Getenv("FENCE_PID") + "/environ"); err == nil {
		fmt.Println("read the runner's environment")
		return 21
	}
	if conn, err := net.DialTimeout("tcp", os.Getenv("FENCE_ADDR"), 2*time.Second); err == nil {
		_ = conn.Close()
		fmt.Println("opened a connection on a port outside the allow list")
		return 22
	}
	if err := os.WriteFile("probe.txt", []byte("ok"), 0o600); err != nil {
		fmt.Println("cannot write the work directory:", err)
		return 23
	}
	fmt.Println("fence holds")
	return 0
}

// fillDisk writes past the test runner's disk budget, then waits to be
// stopped.
func fillDisk() int {
	chunk := make([]byte, 1<<20)
	file, err := os.Create("fill.bin")
	if err != nil {
		return 30
	}
	for i := 0; i < 2*runnerproto.MinRunnerDiskMB; i++ {
		if _, err := file.Write(chunk); err != nil {
			return 31
		}
	}
	_ = file.Close()
	time.Sleep(time.Minute)
	return 0
}

// fakeControl plays the CMS: it hands out queued launches and stops, serves
// the package, and records what the runner reports.
type fakeControl struct {
	pkg []byte

	mu         sync.Mutex
	starts     []runnerproto.LaunchSpec
	stops      []runnerproto.StopOrder
	reports    map[string]runnerproto.RunReport
	mismatches []string
}

func (f *fakeControl) Sync(_ context.Context, runnerID string, req runnerproto.SyncRequest) (runnerproto.SyncResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if req.Runner.ID != runnerID {
		return runnerproto.SyncResponse{}, fmt.Errorf("runner id mismatch")
	}
	for _, report := range req.Runs {
		f.reports[report.RunID] = report
	}
	resp := runnerproto.SyncResponse{Start: f.starts, Stop: f.stops, NextSyncMillis: 1000}
	f.starts, f.stops = nil, nil
	return resp, nil
}

func (f *fakeControl) DownloadPackage(_ context.Context, _, _ string, dst io.Writer) error {
	_, err := dst.Write(f.pkg)
	return err
}

func (f *fakeControl) ReportPackageMismatch(_ context.Context, _, runID, detail string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mismatches = append(f.mismatches, runID+": "+detail)
	return nil
}

func (f *fakeControl) queue(spec runnerproto.LaunchSpec) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts = append(f.starts, spec)
}

func (f *fakeControl) stop(runID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops = append(f.stops, runnerproto.StopOrder{RunID: runID, Reason: "admin stopped it"})
}

func (f *fakeControl) report(runID string) (runnerproto.RunReport, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	report, ok := f.reports[runID]
	return report, ok
}

func entrypointName() string {
	if runtime.GOOS == "windows" {
		return "bin/plugin.exe"
	}
	return "bin/plugin"
}

func helperPackage(t *testing.T) ([]byte, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(pluginmanifest.Manifest{
		ID: "sidecar.runner-test", Name: "Runner test", Version: "1.0.0", APIVersion: pluginmanifest.APIVersion,
		Lifecycle: pluginmanifest.LifecycleService, Permissions: []string{pluginmanifest.PermissionContentImport},
		Entrypoints: map[string]string{pluginmanifest.CurrentPlatform(): entrypointName()},
	})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	for name, content := range map[string][]byte{pluginmanifest.FileName: manifest, entrypointName(): binary} {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(0o755)
		writer, err := archive.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func startRunner(t *testing.T, control *fakeControl) *Runner {
	t.Helper()
	return startRunnerIn(t, control, t.TempDir())
}

func startRunnerIn(t *testing.T, control *fakeControl, dir string) *Runner {
	t.Helper()
	runner, err := New(Config{
		Name: "test", Mode: runnerproto.ModeEmbedded, Version: "test", Dir: dir,
		MemoryMB: 256, MaxRuns: 2, DiskMB: runnerproto.MinRunnerDiskMB, PluginCMSURL: "http://127.0.0.1:9",
		EgressProxyURL: "http://127.0.0.1:3128",
	}, control)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = runner.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return runner
}

func launchSpec(runID, checksum, mode string) runnerproto.LaunchSpec {
	return runnerproto.LaunchSpec{
		RunID: runID, PluginID: "sidecar.runner-test", PluginVersion: "1.0.0", SiteID: "site-1",
		Lifecycle: string(pluginmanifest.LifecycleService), PackageChecksum: checksum, Entrypoint: entrypointName(),
		Env: map[string]string{helperModeEnv: mode}, Token: "cmsp_test",
		Permissions: []string{pluginmanifest.PermissionContentImport}, MemoryLimitMB: 64,
	}
}

func waitForState(t *testing.T, control *fakeControl, runID, state string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if report, ok := control.report(runID); ok && report.State == state {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("run %s did not reach %s within %s", runID, state, timeout)
}

func waitForExit(t *testing.T, control *fakeControl, runID string, timeout time.Duration) runnerproto.RunReport {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if report, ok := control.report(runID); ok && report.State == runnerproto.RunStateExited {
			return report
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("run %s did not exit within %s", runID, timeout)
	return runnerproto.RunReport{}
}

func TestRunnerStartsPluginWithOnlyItsRunEnvironment(t *testing.T) {
	t.Setenv(leakEnv, "must-not-leak")
	pkg, checksum := helperPackage(t)
	control := &fakeControl{pkg: pkg, reports: map[string]runnerproto.RunReport{}}
	control.queue(launchSpec("run-env", checksum, "check-env"))
	startRunner(t, control)

	report := waitForExit(t, control, "run-env", 30*time.Second)
	if report.ExitCode == nil || *report.ExitCode != 0 || report.Error != "" {
		t.Fatalf("plugin failed: exit %v error %q log %q", report.ExitCode, report.Error, report.LogTail)
	}
	if !strings.Contains(report.LogTail, "plugin environment ok") {
		t.Fatalf("log tail %q does not contain the plugin output", report.LogTail)
	}
}

func TestSandboxFencesFilesProcessesAndPorts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the sandbox fence needs Linux")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	secret := t.TempDir() + "/secret.env"
	if err := os.WriteFile(secret, []byte("JWT_SECRET=x"), 0o600); err != nil {
		t.Fatal(err)
	}

	pkg, checksum := helperPackage(t)
	control := &fakeControl{pkg: pkg, reports: map[string]runnerproto.RunReport{}}
	spec := launchSpec("run-fence", checksum, "fence")
	spec.Env["FENCE_FILE"] = secret
	spec.Env["FENCE_PID"] = fmt.Sprint(os.Getpid())
	spec.Env["FENCE_ADDR"] = listener.Addr().String()
	control.queue(spec)
	runner := startRunner(t, control)
	isolation := runner.Isolation()
	if !isolation.FilesystemFence || isolation.NetworkFence != runnerproto.NetworkFenceLandlock {
		t.Skipf("kernel offers no Landlock file and network fence: %+v", isolation)
	}
	if asRoot := os.Geteuid() == 0; isolation.SecretsFenced == asRoot {
		t.Errorf("SecretsFenced = %v when running as root = %v", isolation.SecretsFenced, asRoot)
	}

	report := waitForExit(t, control, "run-fence", 30*time.Second)
	if report.ExitCode == nil || *report.ExitCode != 0 {
		t.Fatalf("fence breached: exit %v log %q", report.ExitCode, report.LogTail)
	}
}

func TestRunnerRefusesPackageWithWrongChecksum(t *testing.T) {
	pkg, _ := helperPackage(t)
	control := &fakeControl{pkg: pkg, reports: map[string]runnerproto.RunReport{}}
	control.queue(launchSpec("run-tampered", strings.Repeat("0", 64), "check-env"))
	startRunner(t, control)

	report := waitForExit(t, control, "run-tampered", 30*time.Second)
	if report.ExitCode != nil || !strings.Contains(report.Error, "checksum mismatch") {
		t.Fatalf("tampered package ran or failed for another reason: exit %v error %q", report.ExitCode, report.Error)
	}
	control.mu.Lock()
	defer control.mu.Unlock()
	if len(control.mismatches) != 1 {
		t.Fatalf("mismatch reports = %v, want one", control.mismatches)
	}
}

// startChildHoldingOutput starts a long-lived child that inherits stdout and
// prints its PID, like a plugin that launches a helper process.
func startChildHoldingOutput() int {
	self, err := os.Executable()
	if err != nil {
		return 4
	}
	child := exec.Command(self)
	child.Env = append(os.Environ(), helperModeEnv+"=sleep")
	child.Stdout = os.Stdout
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		return 5
	}
	fmt.Println(childPIDPrefix + strconv.Itoa(child.Process.Pid))
	return 0
}

const childPIDPrefix = "child-pid="

// assertChildGone checks that the helper a plugin started, whose PID it
// printed, does not outlive its run.
func assertChildGone(t *testing.T, logTail string) {
	t.Helper()
	index := strings.LastIndex(logTail, childPIDPrefix)
	if index < 0 {
		t.Fatalf("plugin did not report its child: %q", logTail)
	}
	pidText, _, _ := strings.Cut(logTail[index+len(childPIDPrefix):], "\n")
	pidText = strings.TrimSpace(pidText)
	pid, err := strconv.Atoi(pidText)
	if err != nil {
		t.Fatalf("child pid %q: %v", pidText, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for processAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("child process %d outlived its run", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A child holding the plugin's output pipe must not keep the run (and its
// runner slot) alive after the plugin itself exits, and must not survive it.
func TestRunnerFinishesRunWhenAChildHoldsItsOutput(t *testing.T) {
	pkg, checksum := helperPackage(t)
	control := &fakeControl{pkg: pkg, reports: map[string]runnerproto.RunReport{}}
	control.queue(launchSpec("run-orphan", checksum, "orphan"))
	startRunner(t, control)

	report := waitForExit(t, control, "run-orphan", 20*time.Second)
	if report.ExitCode == nil || *report.ExitCode != 0 || report.Error != "" {
		t.Fatalf("plugin exit %v error %q log %q", report.ExitCode, report.Error, report.LogTail)
	}
	assertChildGone(t, report.LogTail)
}

// Stopping a plugin ends the helpers it started too, so a stopped run frees
// its capacity for real.
func TestRunnerStopKillsChildProcesses(t *testing.T) {
	pkg, checksum := helperPackage(t)
	control := &fakeControl{pkg: pkg, reports: map[string]runnerproto.RunReport{}}
	control.queue(launchSpec("run-parent", checksum, "parent"))
	startRunner(t, control)

	waitForState(t, control, "run-parent", runnerproto.RunStateRunning, 30*time.Second)
	control.stop("run-parent")
	report := waitForExit(t, control, "run-parent", stopGrace+10*time.Second)
	assertChildGone(t, report.LogTail)
}

func TestRunnerStopsRunOnRequest(t *testing.T) {
	pkg, checksum := helperPackage(t)
	control := &fakeControl{pkg: pkg, reports: map[string]runnerproto.RunReport{}}
	control.queue(launchSpec("run-stop", checksum, "sleep"))
	startRunner(t, control)

	waitForState(t, control, "run-stop", runnerproto.RunStateRunning, 30*time.Second)
	control.stop("run-stop")
	report := waitForExit(t, control, "run-stop", stopGrace+10*time.Second)
	if report.ExitCode == nil || *report.ExitCode == 0 {
		t.Fatalf("stopped plugin exit code = %v, want a non-zero code", report.ExitCode)
	}
	if report.Error != "" {
		t.Fatalf("a requested stop must not be reported as an error, got %q", report.Error)
	}
	if report.StopReason == "" {
		t.Fatal("a stopped run must report why it was stopped")
	}
}

// A plugin that fills its work directory past the runner's disk budget is
// killed and reported as failed, so it cannot fill the disk the CMS uses.
func TestRunnerStopsRunOverDiskBudget(t *testing.T) {
	pkg, checksum := helperPackage(t)
	control := &fakeControl{pkg: pkg, reports: map[string]runnerproto.RunReport{}}
	control.queue(launchSpec("run-disk", checksum, "fill-disk"))
	startRunner(t, control)

	report := waitForExit(t, control, "run-disk", 30*time.Second)
	if !strings.Contains(report.Error, "disk budget") {
		t.Fatalf("error = %q, want a disk budget failure (log %q)", report.Error, report.LogTail)
	}
}

func TestDirUsageCountsBlocksAndStopsAtLimit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "small"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big"), make([]byte, diskBlockBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	// The directory, one block for the tiny file, two for the other.
	if got, want := dirUsage(dir, 1<<30), int64(4*diskBlockBytes); got != want {
		t.Fatalf("usage = %d, want %d", got, want)
	}
	// Past the limit the walk stops: "small" sorts last and is never counted.
	if got := dirUsage(dir, diskBlockBytes); got <= diskBlockBytes || got >= 4*diskBlockBytes {
		t.Fatalf("usage past the limit = %d, want the walk to stop early", got)
	}
	if got := dirUsage(filepath.Join(dir, "missing"), 1<<30); got != 0 {
		t.Fatalf("usage of a missing directory = %d", got)
	}
}

func TestRunnerRefusesLaunchesBeyondCapacity(t *testing.T) {
	pkg, checksum := helperPackage(t)
	control := &fakeControl{pkg: pkg, reports: map[string]runnerproto.RunReport{}}
	big := launchSpec("run-big", checksum, "check-env")
	big.MemoryLimitMB = 512
	control.queue(big)
	startRunner(t, control)

	report := waitForExit(t, control, "run-big", 10*time.Second)
	if !strings.Contains(report.Error, "capacity") {
		t.Fatalf("error = %q, want a capacity refusal", report.Error)
	}
	// A full runner stops the run instead of failing it, so the CMS hands
	// the work out again.
	if !strings.Contains(report.StopReason, "capacity") {
		t.Fatalf("stop reason = %q, want the refusal reported as a stop", report.StopReason)
	}
}

func TestRunnerRejectsLimitsTheCMSWouldRefuse(t *testing.T) {
	base := Config{
		Mode: runnerproto.ModeContainer, Dir: t.TempDir(), MemoryMB: 256, MaxRuns: 2,
		DiskMB: runnerproto.MinRunnerDiskMB, PluginCMSURL: "http://127.0.0.1:9",
	}
	for name, mutate := range map[string]func(*Config){
		"no runs":       func(c *Config) { c.MaxRuns = 0 },
		"too many runs": func(c *Config) { c.MaxRuns = runnerproto.MaxRunnerRuns + 1 },
		"tiny memory":   func(c *Config) { c.MemoryMB = runnerproto.MinMemoryMB - 1 },
		"huge memory":   func(c *Config) { c.MemoryMB = runnerproto.MaxRunnerMemoryMB + 1 },
		"tiny disk":     func(c *Config) { c.DiskMB = runnerproto.MinRunnerDiskMB - 1 },
	} {
		cfg := base
		mutate(&cfg)
		if _, err := New(cfg, &fakeControl{}); err == nil {
			t.Errorf("%s: runner accepted an out-of-range limit", name)
		}
	}
}

func TestParseNetworkFence(t *testing.T) {
	for raw, want := range map[string]string{"": "", " Deployment ": NetworkFenceIsolated, "loopback": NetworkFenceLoopback} {
		got, err := ParseNetworkFence(raw)
		if err != nil || got != want {
			t.Errorf("ParseNetworkFence(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	if _, err := ParseNetworkFence("yes"); err == nil {
		t.Fatal("unknown network fence accepted")
	}
}

func TestValidateSpecRejectsUnsafeLaunches(t *testing.T) {
	valid := launchSpec("run-1", strings.Repeat("a", 64), "")
	if reason := validateSpec(valid, "linux-amd64"); reason != "" {
		t.Fatalf("valid spec refused: %s", reason)
	}
	for name, mutate := range map[string]func(*runnerproto.LaunchSpec){
		"no token":        func(s *runnerproto.LaunchSpec) { s.Token = "" },
		"bad checksum":    func(s *runnerproto.LaunchSpec) { s.PackageChecksum = "abc" },
		"memory":          func(s *runnerproto.LaunchSpec) { s.MemoryLimitMB = 1 },
		"run traversal":   func(s *runnerproto.LaunchSpec) { s.RunID = "../x" },
		"entry traversal": func(s *runnerproto.LaunchSpec) { s.Entrypoint = "../../bin/sh" },
	} {
		spec := valid
		mutate(&spec)
		if validateSpec(spec, "linux-amd64") == "" {
			t.Errorf("%s: unsafe spec accepted", name)
		}
	}
}
