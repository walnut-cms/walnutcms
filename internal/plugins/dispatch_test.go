package plugins

import (
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

func intPtr(v int) *int { return &v }

func TestExitOutcome(t *testing.T) {
	t.Parallel()
	now := time.Now()
	cases := []struct {
		name   string
		run    models.PluginRun
		report runnerproto.RunReport
		want   string
	}{
		{"clean exit", models.PluginRun{}, runnerproto.RunReport{ExitCode: intPtr(0)}, models.PluginRunStatusSucceeded},
		{"non-zero exit", models.PluginRun{}, runnerproto.RunReport{ExitCode: intPtr(2)}, models.PluginRunStatusFailed},
		{"start failure", models.PluginRun{}, runnerproto.RunReport{Error: "checksum mismatch"}, models.PluginRunStatusFailed},
		{"requested stop", models.PluginRun{StopRequestedAt: &now}, runnerproto.RunReport{ExitCode: intPtr(137)}, models.PluginRunStatusStopped},
		// The runner stopped the run on its own (shutdown, lost contact, no
		// capacity): not the plugin's failure.
		{"runner shutdown", models.PluginRun{}, runnerproto.RunReport{ExitCode: intPtr(143), StopReason: "plugin runner is shutting down"}, models.PluginRunStatusStopped},
		{"stopped while preparing", models.PluginRun{}, runnerproto.RunReport{Error: "stopped before start: lost contact with the CMS", StopReason: "lost contact with the CMS"}, models.PluginRunStatusStopped},
		{"runner full", models.PluginRun{}, runnerproto.RunReport{Error: "runner refused the run: runner is at capacity", StopReason: "runner is at capacity"}, models.PluginRunStatusStopped},
	}
	for _, tc := range cases {
		if got, _ := exitOutcome(tc.run, tc.report); got != tc.want {
			t.Errorf("%s: exitOutcome() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestExitOutcomeExplainsRunnerStops(t *testing.T) {
	t.Parallel()
	_, report := exitOutcome(models.PluginRun{}, runnerproto.RunReport{ExitCode: intPtr(143), StopReason: "plugin runner is shutting down"})
	if report.Error != "plugin runner stopped the run: plugin runner is shutting down" {
		t.Fatalf("error = %q, want the runner's stop reason", report.Error)
	}
	_, report = exitOutcome(models.PluginRun{}, runnerproto.RunReport{Error: "stopped before start: x", StopReason: "x"})
	if report.Error != "stopped before start: x" {
		t.Fatalf("error = %q, want the runner's own message kept", report.Error)
	}
}

func TestServiceRetryDelayBacksOffAndCaps(t *testing.T) {
	t.Parallel()
	if got := serviceRetryDelay(1); got != startRetryBaseDelay {
		t.Fatalf("first retry = %v, want %v", got, startRetryBaseDelay)
	}
	if got := serviceRetryDelay(2); got != 2*startRetryBaseDelay {
		t.Fatalf("second retry = %v, want %v", got, 2*startRetryBaseDelay)
	}
	if got := serviceRetryDelay(100); got != startRetryMaxDelay {
		t.Fatalf("capped retry = %v, want %v", got, startRetryMaxDelay)
	}
}

func TestRunnerCanHost(t *testing.T) {
	t.Parallel()
	manifest := pluginmanifest.Manifest{
		Entrypoints: map[string]string{"linux-amd64": "bin/p"},
		Permissions: []string{pluginmanifest.PermissionNetworkPublic},
		Resources:   pluginmanifest.Resources{MemoryMB: 128},
	}
	runner := runnerproto.RunnerInfo{Platform: "linux-amd64", MemoryMB: 256, Egress: true}
	if !runnerCanHost(runner, manifest) {
		t.Fatal("capable runner rejected")
	}
	noEgress := runner
	noEgress.Egress = false
	if runnerCanHost(noEgress, manifest) {
		t.Fatal("network plugin assigned to a runner without egress")
	}
	otherPlatform := runner
	otherPlatform.Platform = "linux-arm64"
	if runnerCanHost(otherPlatform, manifest) {
		t.Fatal("plugin assigned to a platform it has no binary for")
	}
	small := runner
	small.MemoryMB = 64
	if runnerCanHost(small, manifest) {
		t.Fatal("plugin assigned to a runner that can never fit it")
	}
	for name, tc := range map[string]struct {
		runner runnerproto.RunnerInfo
		want   string
	}{
		"egress":   {noEgress, "egress proxy"},
		"platform": {otherPlatform, "linux-arm64"},
		"memory":   {small, "128 MB"},
	} {
		if got := hostRefusal(tc.runner, manifest); !strings.Contains(got, tc.want) {
			t.Errorf("%s: hostRefusal() = %q, want it to mention %q", name, got, tc.want)
		}
	}
}

func TestValidateRunnerInfo(t *testing.T) {
	t.Parallel()
	valid := runnerproto.RunnerInfo{
		ID: "runner-1234abcd", Name: "runner", Platform: "linux-amd64",
		Mode: models.PluginRunnerModeContainer, MemoryMB: 256, MaxRuns: 2,
	}
	if err := validateRunnerInfo(valid); err != nil {
		t.Fatalf("valid runner rejected: %v", err)
	}
	bad := valid
	bad.ID = "../../x"
	if err := validateRunnerInfo(bad); err == nil {
		t.Fatal("unsafe runner id accepted")
	}
	bad = valid
	bad.MaxRuns = 0
	if err := validateRunnerInfo(bad); err == nil {
		t.Fatal("zero max_runs accepted")
	}
	bad = valid
	bad.MaxRuns = runnerproto.MaxRunnerRuns + 1
	if err := validateRunnerInfo(bad); err == nil {
		t.Fatal("max_runs above the limit accepted")
	}
	bad = valid
	bad.Platform = "plan9-amd64"
	if err := validateRunnerInfo(bad); err == nil {
		t.Fatal("unsupported platform accepted")
	}
}

func TestIsolationNoticesExplainGaps(t *testing.T) {
	t.Parallel()
	strong := runnerproto.Isolation{
		FilesystemFence: true, NetworkFence: runnerproto.NetworkFenceDeployment,
		ProcessFence: true, PerRunLimits: true, SecretsFenced: true,
	}
	if notices := isolationNotices(models.PluginRunner{Mode: models.PluginRunnerModeContainer}, strong); len(notices) != 0 {
		t.Fatalf("fully isolated runner produced notices: %+v", notices)
	}
	weak := runnerproto.Isolation{NetworkFence: runnerproto.NetworkFenceNone}
	codes := map[string]bool{}
	for _, notice := range isolationNotices(models.PluginRunner{Mode: models.PluginRunnerModeEmbedded}, weak) {
		codes[notice.Code] = true
	}
	for _, code := range []string{"embedded_runner", "secrets_exposed", "no_filesystem_fence", "no_network_fence", "shared_limits"} {
		if !codes[code] {
			t.Errorf("missing notice %q", code)
		}
	}
}

func TestPortOnlyNetworkFenceIsReportedAsPartial(t *testing.T) {
	t.Parallel()
	portOnly := runnerproto.Isolation{
		FilesystemFence: true, NetworkFence: runnerproto.NetworkFenceLandlock,
		ProcessFence: true, PerRunLimits: true, SecretsFenced: true,
	}
	notices := isolationNotices(models.PluginRunner{Mode: models.PluginRunnerModeContainer}, portOnly)
	if len(notices) != 1 || notices[0].Code != "partial_network_fence" {
		t.Fatalf("Landlock port rules must not count as a full network fence: %+v", notices)
	}
}

func TestTruncateTextKeepsTail(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("a", 10) + "é" + "end"
	got := truncateText(text, 4)
	if got != "éend" && got != "end" {
		t.Fatalf("truncateText() = %q", got)
	}
	if !strings.HasSuffix(got, "end") {
		t.Fatalf("tail not kept: %q", got)
	}
}
