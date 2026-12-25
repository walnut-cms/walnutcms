// Package runnerproto is the wire contract between the CMS and plugin
// runners. Runners pull: every sync reports the runs they own and receives
// runs to start and stop. The CMS never connects to a runner, so a runner can
// sit on a network that reaches nothing but the CMS API.
package runnerproto

import "time"

const (
	// SyncPath is the runner's single control endpoint.
	SyncPath = "/api/runner/v1/sync"
	// PackagePathPrefix + {runId} + PackagePathSuffix streams a run's package.
	PackagePathPrefix = "/api/runner/v1/runs/"
	PackagePathSuffix = "/package"
	// MismatchPathSuffix reports a package whose checksum did not verify.
	MismatchPathSuffix = "/package-mismatch"
	// HeaderPackageChecksum carries the expected checksum on downloads.
	HeaderPackageChecksum = "X-Walnut-Package-Checksum"
	HeaderRunnerID        = "X-Walnut-Runner-ID"
	// MinSecretLength is the shortest accepted runner secret.
	MinSecretLength = 32
)

// Runner limits. The CMS configuration, the runner, and the CMS check of a
// runner's sync all use these, so a setting one side accepts the other does
// too.
const (
	// MinMemoryMB is the smallest memory a run can get, and so the smallest
	// runner budget. Plugin manifests share this floor.
	MinMemoryMB = 32
	// MaxRunnerMemoryMB is the largest memory budget a runner can report.
	MaxRunnerMemoryMB = 1 << 20
	// MaxRunnerRuns caps a runner's concurrent runs.
	MaxRunnerRuns = 64
	// DefaultRunnerDiskMB leaves room for an import source file at the
	// default upload limit plus what the importer extracts from it.
	DefaultRunnerDiskMB = 12288
	// MinRunnerDiskMB and MaxRunnerDiskMB bound a runner's scratch budget.
	MinRunnerDiskMB = 64
	MaxRunnerDiskMB = 1 << 20
)

func RunnerMemoryInRange(memoryMB int) bool {
	return memoryMB >= MinMemoryMB && memoryMB <= MaxRunnerMemoryMB
}

func RunnerRunsInRange(maxRuns int) bool {
	return maxRuns >= 1 && maxRuns <= MaxRunnerRuns
}

func RunnerDiskInRange(diskMB int) bool {
	return diskMB >= MinRunnerDiskMB && diskMB <= MaxRunnerDiskMB
}

// Runner modes. They match models.PluginRunnerMode* so the registry row
// stores what the runner reports.
const (
	// ModeContainer is a separate plugin-runner process without CMS secrets.
	ModeContainer = "container"
	// ModeEmbedded is a runner inside a single-process CMS.
	ModeEmbedded = "embedded"
)

// Network fence kinds a runner reports.
const (
	// NetworkFenceDeployment means the deployment (Compose network, Kubernetes
	// NetworkPolicy, systemd IP rules) gives plugins no direct route out.
	NetworkFenceDeployment = "deployment"
	// NetworkFenceLandlock means only Landlock TCP port rules limit plugins.
	NetworkFenceLandlock = "landlock"
	// NetworkFenceNone means plugins can open any connection.
	NetworkFenceNone = "none"
)

// Run states a runner reports.
const (
	RunStateStarting = "starting"
	RunStateRunning  = "running"
	RunStateExited   = "exited"
)

// Isolation describes what a runner can enforce. The admin sees it before
// approving a plugin and on the plugins page.
type Isolation struct {
	// FilesystemFence is true when each plugin is limited to its own files
	// with Landlock.
	FilesystemFence bool `json:"filesystem_fence"`
	// LandlockABI is the kernel's Landlock ABI version, 0 when unavailable.
	LandlockABI int `json:"landlock_abi"`
	// NetworkFence is one of the NetworkFence constants.
	NetworkFence string `json:"network_fence"`
	// ProcessFence is true when plugins cannot signal or reach processes
	// outside their sandbox (Landlock scoping, ABI 6).
	ProcessFence bool `json:"process_fence"`
	// PerRunLimits is true when each run gets its own memory, CPU, and
	// process limits (delegated cgroup v2). Otherwise the runner's own
	// container or service limit is shared by its runs.
	PerRunLimits bool `json:"per_run_limits"`
	// SecretsFenced is true when no CMS secret is reachable from the
	// runner's process tree.
	SecretsFenced bool `json:"secrets_fenced"`
}

type RunnerInfo struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Version   string    `json:"version"`
	Platform  string    `json:"platform"`
	Mode      string    `json:"mode"`
	Isolation Isolation `json:"isolation"`
	// MemoryMB is the memory budget shared by concurrent runs.
	MemoryMB int `json:"memory_mb"`
	// MaxRuns caps concurrent runs regardless of memory.
	MaxRuns int `json:"max_runs"`
	// Egress is true when plugins with network:public get a proxy.
	Egress    bool      `json:"egress"`
	StartedAt time.Time `json:"started_at"`
}

type RunReport struct {
	RunID     string     `json:"run_id"`
	State     string     `json:"state"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	ExitedAt  *time.Time `json:"exited_at,omitempty"`
	ExitCode  *int       `json:"exit_code,omitempty"`
	// MemoryLimitMB is the run's memory ceiling, which it holds on the runner
	// until it exits.
	MemoryLimitMB int `json:"memory_limit_mb,omitempty"`
	// Error explains a run that exited abnormally or could not start.
	Error string `json:"error,omitempty"`
	// StopReason is set when the run was stopped rather than ending on its
	// own: by a CMS stop order, or by the runner itself (shutdown, lost
	// contact with the CMS, no capacity left). A stopped run is not a plugin
	// failure.
	StopReason string `json:"stop_reason,omitempty"`
	// LogTail is the end of the plugin's output, sent once when it exits.
	LogTail string `json:"log_tail,omitempty"`
}

type SyncRequest struct {
	Runner RunnerInfo  `json:"runner"`
	Runs   []RunReport `json:"runs"`
	// Draining marks a runner's last sync before it exits. The CMS records
	// the runs it reports but assigns it nothing new.
	Draining bool `json:"draining,omitempty"`
}

type SyncResponse struct {
	Start []LaunchSpec `json:"start"`
	Stop  []StopOrder  `json:"stop"`
	// Forget lists finished runs the CMS has recorded; the runner can drop
	// their reports.
	Forget         []string `json:"forget"`
	NextSyncMillis int      `json:"next_sync_millis"`
}

type StopOrder struct {
	RunID  string `json:"run_id"`
	Reason string `json:"reason"`
}

type LaunchSpec struct {
	RunID           string            `json:"run_id"`
	PluginID        string            `json:"plugin_id"`
	PluginVersion   string            `json:"plugin_version"`
	SiteID          string            `json:"site_id"`
	JobID           string            `json:"job_id,omitempty"`
	Lifecycle       string            `json:"lifecycle"`
	PackageChecksum string            `json:"package_checksum"`
	PackageSize     int64             `json:"package_size"`
	Entrypoint      string            `json:"entrypoint"`
	Args            []string          `json:"args"`
	Env             map[string]string `json:"env"`
	// Token is the run's plugin API token. It carries exactly the approved
	// permissions and stops working when the run ends.
	Token         string     `json:"token"`
	Permissions   []string   `json:"permissions"`
	MemoryLimitMB int        `json:"memory_limit_mb"`
	Deadline      *time.Time `json:"deadline,omitempty"`
}

func PackagePath(runID string) string {
	return PackagePathPrefix + runID + PackagePathSuffix
}

func PackageMismatchPath(runID string) string {
	return PackagePathPrefix + runID + MismatchPathSuffix
}
