// Package memlimit reads how much memory the container or systemd unit allows
// this process and tells the Go garbage collector.
package memlimit

import (
	"io/fs"
	"log/slog"
	"os"
	"path"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
)

// maxLimit rules out the huge number cgroup v1 reports for "no limit".
const maxLimit = 1 << 50

// Apply sets a soft memory limit of 90% of the hard one. Without it the
// collector sizes the heap by growth alone, so a burst can be killed for using
// memory it was about to free. An operator's GOMEMLIMIT takes precedence, and
// without a hard limit nothing changes.
func Apply() {
	if os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	limit, ok := Limit()
	if !ok {
		return
	}
	soft := limit / 10 * 9
	debug.SetMemoryLimit(soft)
	slog.Info("Go memory limit follows the memory this process may use", "limit_bytes", soft)
}

// Limit returns the memory this process and its children may use together, or
// false when nothing limits it.
func Limit() (int64, bool) {
	return cgroupLimit(os.DirFS("/"))
}

func cgroupLimit(root fs.FS) (int64, bool) {
	lowest := int64(maxLimit)
	for _, name := range limitFiles(root) {
		content, err := fs.ReadFile(root, name)
		if err != nil {
			continue
		}
		// An unlimited cgroup v2 group reports "max", which does not parse.
		limit, err := strconv.ParseInt(strings.TrimSpace(string(content)), 10, 64)
		if err == nil && limit > 0 {
			lowest = min(lowest, limit)
		}
	}
	return lowest, lowest < maxLimit
}

// limitFiles lists the files that can limit this process. A container sees its
// own cgroup as the root of the tree. A systemd unit has a directory further
// down, and every parent of it can set a lower limit.
func limitFiles(root fs.FS) []string {
	const (
		v2, v2File = "sys/fs/cgroup", "memory.max"
		v1, v1File = "sys/fs/cgroup/memory", "memory.limit_in_bytes"
	)
	files := []string{path.Join(v2, v2File), path.Join(v1, v1File)}
	groups, err := fs.ReadFile(root, "proc/self/cgroup")
	if err != nil {
		return files
	}
	for _, line := range strings.Split(strings.TrimSpace(string(groups)), "\n") {
		// hierarchy-ID:controllers:path, without controllers in cgroup v2.
		fields := strings.SplitN(line, ":", 3)
		if len(fields) != 3 {
			continue
		}
		base, file := v2, v2File
		if fields[1] != "" {
			if !slices.Contains(strings.Split(fields[1], ","), "memory") {
				continue
			}
			base, file = v1, v1File
		}
		for group := strings.Trim(fields[2], "/"); group != "" && group != "."; group = path.Dir(group) {
			files = append(files, path.Join(base, group, file))
		}
	}
	return files
}
