//go:build unix

package systemupdate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestInstalledBinaryRunsForTheServiceAccount(t *testing.T) {
	previous := syscall.Umask(0077)
	defer syscall.Umask(previous)
	directory := t.TempDir()
	source, destination := filepath.Join(directory, "staged"), filepath.Join(directory, "walnutcms")
	if err := os.WriteFile(source, []byte("binary"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := atomicInstallBinary(source, destination); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(destination)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0755 {
		t.Fatalf("installed binary mode = %o, want 755", info.Mode().Perm())
	}
}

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
