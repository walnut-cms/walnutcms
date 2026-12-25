//go:build !linux

package pluginrunner

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"

	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

// On platforms without Landlock the runner still gives each plugin a clean
// environment, its own work directory, and lifecycle control over the plugin
// and every process it starts (see startProcessTree), but no file, network,
// or secret fence. This exists for development; the admin sees the
// gaps as warnings.
type sandbox struct {
	cfg       Config
	isolation runnerproto.Isolation
}

func newSandbox(cfg Config) (*sandbox, error) {
	fence := runnerproto.NetworkFenceNone
	// A loopback-only deployment still leaves every local port open without
	// Landlock, so only an isolated network counts as a fence here.
	if cfg.NetworkFence == NetworkFenceIsolated {
		fence = runnerproto.NetworkFenceDeployment
	}
	slog.Warn("Plugin sandboxing needs Linux; plugins run without file, network, or secret isolation on this platform")
	return &sandbox{cfg: cfg, isolation: runnerproto.Isolation{NetworkFence: fence}}, nil
}

func (s *sandbox) start(l sandboxLaunch) (*sandboxProcess, error) {
	cmd := exec.Command(entrypointPath(l), l.spec.Args...)
	cmd.Env = l.env
	cmd.Dir = l.workDir
	cmd.Stdout = l.output
	cmd.Stderr = l.output
	cmd.WaitDelay = outputDrainDelay
	tree, err := startProcessTree(cmd)
	if err != nil {
		return nil, err
	}
	return &sandboxProcess{cmd: cmd, signal: tree.signal, cleanup: tree.release}, nil
}

// processTree is a started plugin together with every process it starts.
// startProcessTree is implemented per platform.
type processTree struct {
	// signal asks the whole tree to stop, or kills it.
	signal func(kill bool)
	// release frees what tracks the tree once the plugin has been waited for.
	release func()
}

// RunExecShim is only used on Linux.
func RunExecShim() int {
	fmt.Fprintln(os.Stderr, "plugin-exec is only supported on Linux")
	return 126
}

func exitCodeOf(cmd *exec.Cmd, _ error) int {
	if cmd.ProcessState == nil {
		return -1
	}
	return cmd.ProcessState.ExitCode()
}
