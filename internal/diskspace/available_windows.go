//go:build windows

package diskspace

import (
	"math"

	"golang.org/x/sys/windows"
)

// Available returns the bytes an unprivileged process can still write on
// the filesystem holding path.
func Available(path string) (int64, error) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var available uint64
	if err := windows.GetDiskFreeSpaceEx(pathPtr, &available, nil, nil); err != nil {
		return 0, err
	}
	if available > math.MaxInt64 {
		return math.MaxInt64, nil
	}
	return int64(available), nil
}
