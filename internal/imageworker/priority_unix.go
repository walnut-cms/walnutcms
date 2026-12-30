//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package imageworker

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// lowerPriority makes the worker yield CPU to the server, and makes it the
// process Linux ends first when memory runs out. Failure only means the worker
// competes at normal priority.
func lowerPriority() {
	_ = unix.Setpriority(unix.PRIO_PROCESS, 0, 10)
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0)
}

func killed(state *os.ProcessState) bool {
	status, ok := state.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && status.Signal() == syscall.SIGKILL
}
