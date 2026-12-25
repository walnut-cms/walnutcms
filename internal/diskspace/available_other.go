//go:build !unix && !windows

package diskspace

import "errors"

func Available(string) (int64, error) {
	return 0, errors.New("disk capacity checks are unsupported on this platform")
}
