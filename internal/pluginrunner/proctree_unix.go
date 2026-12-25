//go:build !linux && !windows

package pluginrunner

import (
	"os/exec"
	"syscall"
)

// startProcessTree starts the plugin as the leader of its own process group,
// so a stop on macOS reaches helpers it forked as well as the plugin itself.
func startProcessTree(cmd *exec.Cmd) (*processTree, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pgid := cmd.Process.Pid
	return &processTree{
		signal: func(kill bool) {
			sig := syscall.SIGTERM
			if kill {
				sig = syscall.SIGKILL
			}
			// The group outlives its leader, so this still reaches children
			// after the plugin itself exited.
			_ = syscall.Kill(-pgid, sig)
		},
		release: func() {},
	}, nil
}
