package pluginrunner

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/walnut-cms/walnutcms/internal/diskspace"
)

// Disk limits. Plugins write only inside their run work directory, but that
// directory sits on the runner's volume, which is often the disk the
// database and the CMS write to as well. The runner measures the work
// directories and kills the run using the most space when runs together go
// over the budget, or when the disk itself runs low.
const (
	diskCheckInterval = 2 * time.Second
	// diskReserveBytes is the free space the runner keeps on its disk for
	// everything else that writes there.
	diskReserveBytes = 1 << 30
	// diskBlockBytes is what every file and directory is assumed to occupy
	// at least, so many tiny files still count.
	diskBlockBytes = 4096
)

func (r *Runner) runWorkDir(runID string) string {
	return filepath.Join(r.cfg.Dir, "runs", runID)
}

func (r *Runner) watchDisk(ctx context.Context) {
	ticker := time.NewTicker(diskCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.enforceDiskLimits()
		}
	}
}

func (r *Runner) enforceDiskLimits() {
	r.mu.Lock()
	active := make([]*run, 0, len(r.runs))
	for _, run := range r.runs {
		if !run.exited() {
			active = append(active, run)
		}
	}
	r.mu.Unlock()
	if len(active) == 0 {
		return
	}

	budget := int64(r.cfg.DiskMB) << 20
	usage := make([]int64, len(active))
	var total int64
	for i, run := range active {
		usage[i] = dirUsage(r.runWorkDir(run.spec.RunID), budget+1)
		total += usage[i]
	}

	// Over budget: stop the biggest runs until the rest fit.
	for total > budget {
		i := largest(usage)
		if usage[i] == 0 {
			return
		}
		r.abortForDisk(active[i], usage[i], fmt.Sprintf(
			"runs on this runner used more than the %d MB disk budget (PLUGIN_RUNNER_DISK_MB)", r.cfg.DiskMB))
		total -= usage[i]
		usage[i] = 0
	}

	// The disk is almost full, whoever filled it: free what plugins hold.
	free, err := diskspace.Available(r.cfg.Dir)
	if err != nil || free >= diskReserveBytes {
		return
	}
	if i := largest(usage); usage[i] > 0 {
		r.abortForDisk(active[i], usage[i], fmt.Sprintf(
			"the runner's disk has less than %d MB free", diskReserveBytes>>20))
	}
}

func (r *Runner) abortForDisk(run *run, used int64, reason string) {
	slog.Warn("Stopping plugin run over its disk limit", "run_id", run.spec.RunID, "plugin_id", run.spec.PluginID,
		"used_mb", used>>20, "reason", reason)
	run.abort(fmt.Sprintf("plugin was stopped because %s; it held at least %d MB of scratch space", reason, used>>20))
}

func largest(values []int64) int {
	best := 0
	for i, value := range values {
		if value > values[best] {
			best = i
		}
	}
	return best
}

// dirUsage estimates the space a directory tree occupies, rounding every
// entry up to a block. It stops counting once the total passes limit, so a
// tree of millions of files costs no more than the limit to measure. Links
// are not followed.
func dirUsage(root string, limit int64) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			// The entry vanished or cannot be read; count what can be.
			return nil
		}
		size := int64(diskBlockBytes)
		if !entry.IsDir() {
			if info, err := entry.Info(); err == nil && info.Size() > 0 {
				size = (info.Size() + diskBlockBytes - 1) / diskBlockBytes * diskBlockBytes
			}
		}
		total += size
		if total > limit {
			return filepath.SkipAll
		}
		return nil
	})
	return total
}
