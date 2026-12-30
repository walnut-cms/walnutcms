//go:build unix

package systemupdate

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginServicesOverTheSocket(t *testing.T) {
	agent, log := composeInstallation(t, "", "v1.1.0")
	agent.config.InstallerLockPath = filepath.Join(t.TempDir(), "install.lock")
	socket := filepath.Join(t.TempDir(), "updater.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: agent.Handler()}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	client := Client{SocketPath: socket}

	if services, err := client.PluginServices(t.Context()); err != nil || services.Enabled {
		t.Fatalf("services = %+v, %v", services, err)
	}
	if services, err := client.SetPluginServices(t.Context(), true); err != nil || !services.Enabled {
		t.Fatalf("turning on = %+v, %v", services, err)
	}
	if services, err := client.PluginServices(t.Context()); err != nil || !services.Enabled {
		t.Fatalf("services = %+v, %v", services, err)
	}

	commands := len(log.commands)
	lock, err := acquireInstallerLock(context.Background(), agent.config.InstallerLockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err := client.SetPluginServices(t.Context(), false); err == nil || !strings.Contains(err.Error(), "update is running") {
		t.Fatalf("a change during an update: %v", err)
	}
	if len(log.commands) != commands {
		t.Fatalf("commands = %v", log.commands)
	}

	agent.config.InstallerLockPath = filepath.Join(t.TempDir(), "missing", "install.lock")
	var failure *ClientError
	if _, err := client.SetPluginServices(t.Context(), false); !errors.As(err, &failure) || failure.Code != "plugin_services_failed" {
		t.Fatalf("a lock file that cannot be opened: %v", err)
	}
}
