//go:build unix

package diskspace

import (
	"math"

	"golang.org/x/sys/unix"
)

// Available returns the bytes an unprivileged process can still write on
// the filesystem holding path.
func Available(path string) (int64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}
	available := uint64(stat.Bavail) * uint64(stat.Bsize)
	if available > math.MaxInt64 {
		return math.MaxInt64, nil
	}
	return int64(available), nil
}
