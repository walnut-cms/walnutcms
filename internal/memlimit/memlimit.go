// Package memlimit tells the Go garbage collector how much memory the
// container allows.
package memlimit

import (
	"io/fs"
	"log/slog"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

var limitFiles = []string{
	"sys/fs/cgroup/memory.max",
	"sys/fs/cgroup/memory/memory.limit_in_bytes",
}

// maxLimit rules out the huge number cgroup v1 reports for "no limit".
const maxLimit = 1 << 50

// Apply sets a soft memory limit of 90% of the container's. Without one the
// collector sizes the heap by growth alone, so a burst can be killed for using
// memory it was about to free. An operator's GOMEMLIMIT takes precedence, and
// outside a limited container nothing changes.
func Apply() {
	if os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	limit, ok := containerLimit(os.DirFS("/"))
	if !ok {
		return
	}
	soft := limit / 10 * 9
	debug.SetMemoryLimit(soft)
	slog.Info("Go memory limit follows the container", "limit_bytes", soft)
}

func containerLimit(root fs.FS) (int64, bool) {
	for _, name := range limitFiles {
		content, err := fs.ReadFile(root, name)
		if err != nil {
			continue
		}
		// An unlimited cgroup v2 group reports "max", which does not parse.
		limit, err := strconv.ParseInt(strings.TrimSpace(string(content)), 10, 64)
		if err == nil && limit > 0 && limit < maxLimit {
			return limit, true
		}
	}
	return 0, false
}
