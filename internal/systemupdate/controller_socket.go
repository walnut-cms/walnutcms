package systemupdate

import (
	"errors"
	"fmt"
	"net"
	"os"
)

// applicationGroup is the group the container image runs the CMS as.
const applicationGroup = 10001

// ListenLocal serves the controller on a socket shared with the API container.
// Reaching the socket is the authorization, so only the CMS account may
// connect, and only the API container mounts the volume that holds it.
func ListenLocal(path string) (net.Listener, error) {
	// A container that was killed leaves its socket behind in the volume.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("remove the previous updater socket: %w", err)
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(os.Chown(path, 0, applicationGroup), os.Chmod(path, 0660)); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("restrict the updater socket: %w", err)
	}
	return listener, nil
}
