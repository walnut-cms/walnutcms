//go:build unix

package systemupdate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestInstallerLockSerializesAndCanBeInherited(t *testing.T) {
	path := filepath.Join(t.TempDir(), "installer.lock")
	first, err := acquireInstallerLock(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}

	blockedCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if second, err := acquireInstallerLock(blockedCtx, path); err == nil {
		second.Close()
		first.Close()
		t.Fatal("a second installer acquired the lock while it was held")
	}

	command := exec.Command("bash", "-c", "flock --exclusive --nonblock 3")
	command.ExtraFiles = []*os.File{first.File()}
	if output, err := command.CombinedOutput(); err != nil {
		first.Close()
		t.Fatalf("inherited installer lock was not reusable: %v: %s", err, output)
	}
	first.Close()

	third, err := acquireInstallerLock(context.Background(), path)
	if err != nil {
		t.Fatalf("released installer lock could not be reacquired: %v", err)
	}
	third.Close()
}
