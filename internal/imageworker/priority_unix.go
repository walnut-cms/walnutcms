//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package imageworker

import "golang.org/x/sys/unix"

// lowerPriority makes the worker yield CPU to the server. Failure only means
// the worker competes at normal priority.
func lowerPriority() {
	_ = unix.Setpriority(unix.PRIO_PROCESS, 0, 10)
}
