//go:build windows

package systemupdate

import (
	"context"
	"fmt"
	"os"
)

type installerLock struct {
	file *os.File
}

func acquireInstallerLock(_ context.Context, _ string) (*installerLock, error) {
	return nil, fmt.Errorf("managed system updates require Linux")
}

func (l *installerLock) File() *os.File {
	return l.file
}

func (l *installerLock) Close() {}

func syncStateDirectory(string) error { return nil }

func requireRecoverySpace(string, uint64) error { return nil }
