//go:build windows

package imageworker

import (
	"os"

	"golang.org/x/sys/windows"
)

// lowerPriority makes the worker yield CPU to the server. Failure only means
// the worker competes at normal priority.
func lowerPriority() {
	_ = windows.SetPriorityClass(windows.CurrentProcess(), windows.BELOW_NORMAL_PRIORITY_CLASS)
}

func killed(*os.ProcessState) bool { return false }
