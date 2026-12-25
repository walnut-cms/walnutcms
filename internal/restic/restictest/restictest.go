// Package restictest helps tests that run the real restic tool.
package restictest

import (
	"os"
	"os/exec"
)

// Require skips a test on a machine without restic. CI installs it, so
// there a missing executable is a failure.
func Require(t interface {
	Helper()
	Skip(args ...any)
	Fatal(args ...any)
}) {
	t.Helper()
	if _, err := exec.LookPath("restic"); err == nil {
		return
	}
	if os.Getenv("CI") != "" {
		t.Fatal("restic is not installed")
	}
	t.Skip("restic is not installed")
}
