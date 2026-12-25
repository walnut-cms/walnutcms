package pluginrunner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/walnut-cms/walnutcms/internal/pluginpkg"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

// completeMarker is written last into an extracted package, so a directory
// without it is a partial extraction and is never used.
const completeMarker = ".complete"

// packageCache keeps extracted packages by checksum. A package is downloaded
// once, verified against the checksum the CMS recorded at install, checked
// again with the same validation the CMS used, and extracted read-only.
type packageCache struct {
	dir      string
	control  Control
	runnerID string

	mu    sync.Mutex
	locks map[string]*sync.Mutex
	inUse map[string]int
}

func newPackageCache(dir string, control Control, runnerID string) *packageCache {
	return &packageCache{dir: dir, control: control, runnerID: runnerID, locks: map[string]*sync.Mutex{}, inUse: map[string]int{}}
}

func (c *packageCache) lockFor(checksum string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	lock, ok := c.locks[checksum]
	if !ok {
		lock = &sync.Mutex{}
		c.locks[checksum] = lock
	}
	return lock
}

// ensure returns the extracted package directory for spec, downloading it
// when needed. The caller must call release when the run ends.
func (c *packageCache) ensure(ctx context.Context, spec runnerproto.LaunchSpec, platform string) (string, error) {
	lock := c.lockFor(spec.PackageChecksum)
	lock.Lock()
	defer lock.Unlock()

	target := filepath.Join(c.dir, spec.PackageChecksum)
	if _, err := os.Stat(filepath.Join(target, completeMarker)); err == nil {
		now := time.Now()
		_ = os.Chtimes(target, now, now)
		if err := checkEntrypoint(target, spec.Entrypoint); err != nil {
			return "", err
		}
		c.acquire(spec.PackageChecksum)
		return target, nil
	}
	_ = os.RemoveAll(target)

	zipPath, err := c.download(ctx, spec)
	if err != nil {
		return "", err
	}
	defer os.Remove(zipPath)

	inspection, err := pluginpkg.Inspect(zipPath)
	if err != nil {
		return "", err
	}
	if inspection.Manifest.ID != spec.PluginID {
		return "", fmt.Errorf("package is for %s, not %s", inspection.Manifest.ID, spec.PluginID)
	}
	entry, ok := inspection.Manifest.Entrypoint(platform)
	if !ok || entry != spec.Entrypoint {
		return "", fmt.Errorf("package has no entrypoint %s for %s", spec.Entrypoint, platform)
	}

	staging, err := os.MkdirTemp(c.dir, ".extract-")
	if err != nil {
		return "", err
	}
	if err := pluginpkg.Extract(zipPath, staging, entry); err != nil {
		_ = os.RemoveAll(staging)
		return "", err
	}
	if err := os.WriteFile(filepath.Join(staging, completeMarker), nil, 0o600); err != nil {
		_ = os.RemoveAll(staging)
		return "", err
	}
	if err := os.Rename(staging, target); err != nil {
		_ = os.RemoveAll(staging)
		return "", err
	}
	c.acquire(spec.PackageChecksum)
	return target, nil
}

func checkEntrypoint(dir, entry string) error {
	path := filepath.Join(dir, filepath.FromSlash(entry))
	if err := pluginpkg.EnsureWithin(dir, path); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("entrypoint missing from cached package: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("entrypoint is not a regular file")
	}
	return nil
}

// download streams the package to a temporary file while hashing it, and
// reports a checksum mismatch to the CMS audit log before failing.
func (c *packageCache) download(ctx context.Context, spec runnerproto.LaunchSpec) (string, error) {
	tmp, err := os.CreateTemp(c.dir, ".download-*.zip")
	if err != nil {
		return "", err
	}
	path := tmp.Name()
	hash := sha256.New()
	limited := &limitWriter{w: io.MultiWriter(tmp, hash), remaining: pluginpkg.MaxPackageBytes}
	downloadErr := c.control.DownloadPackage(ctx, c.runnerID, spec.RunID, limited)
	closeErr := tmp.Close()
	if err := errors.Join(downloadErr, closeErr); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("download package: %w", err)
	}
	actual := hex.EncodeToString(hash.Sum(nil))
	if actual != spec.PackageChecksum {
		_ = os.Remove(path)
		detail := fmt.Sprintf("expected %s, received %s", spec.PackageChecksum, actual)
		if err := c.control.ReportPackageMismatch(ctx, c.runnerID, spec.RunID, detail); err != nil {
			slog.Warn("Failed to report plugin package mismatch", "run_id", spec.RunID, "error", err)
		}
		return "", fmt.Errorf("package checksum mismatch (%s)", detail)
	}
	return path, nil
}

func (c *packageCache) acquire(checksum string) {
	c.mu.Lock()
	c.inUse[checksum]++
	c.mu.Unlock()
}

func (c *packageCache) release(checksum string) {
	c.mu.Lock()
	c.inUse[checksum]--
	if c.inUse[checksum] <= 0 {
		delete(c.inUse, checksum)
	}
	c.mu.Unlock()
}

// collect removes packages no run uses that have been idle for maxIdle, and
// leftovers of interrupted downloads and extractions.
func (c *packageCache) collect(active map[string]bool, maxIdle time.Duration) {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxIdle)
	for _, entry := range entries {
		name := entry.Name()
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		c.mu.Lock()
		busy := c.inUse[name] > 0 || active[name]
		c.mu.Unlock()
		if busy {
			continue
		}
		lock := c.lockFor(name)
		if !lock.TryLock() {
			continue
		}
		_ = os.RemoveAll(filepath.Join(c.dir, name))
		lock.Unlock()
	}
}

type limitWriter struct {
	w         io.Writer
	remaining int64
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.remaining {
		return 0, fmt.Errorf("package exceeds %d MiB", pluginpkg.MaxPackageBytes>>20)
	}
	n, err := l.w.Write(p)
	l.remaining -= int64(n)
	return n, err
}
