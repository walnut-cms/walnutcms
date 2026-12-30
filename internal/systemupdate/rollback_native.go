package systemupdate

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func extractRollbackBinary(archive, destination string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)
	found := false
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(header.Name, "./")
		if name != "walnutcms" || header.Typeflag != tar.TypeReg || header.Size <= 0 || header.Size > 512<<20 || found {
			return fmt.Errorf("rollback archive contains an unexpected entry %q", header.Name)
		}
		output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if err != nil {
			return err
		}
		copied, copyErr := io.CopyN(output, reader, header.Size)
		if err := errors.Join(copyErr, output.Close()); err != nil {
			return fmt.Errorf("extract rollback binary: %w", err)
		}
		if copied != header.Size {
			return errors.New("rollback binary was truncated")
		}
		found = true
	}
	if !found {
		return errors.New("rollback archive contains no application binary")
	}
	return nil
}

func copyBinary(source, destination string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, input)
	if err := errors.Join(copyErr, output.Sync(), output.Close()); err != nil {
		return err
	}
	return nil
}

func atomicInstallBinary(source, destination string) error {
	id, err := randomID()
	if err != nil {
		return err
	}
	temporary := destination + ".rollback-" + id
	if err := copyBinary(source, temporary); err != nil {
		return err
	}
	defer os.Remove(temporary)
	// The service account runs this file, and the updater's umask hides new
	// files from it.
	if err := os.Chmod(temporary, 0755); err != nil {
		return err
	}
	if err := os.Rename(temporary, destination); err != nil {
		return err
	}
	return syncStateDirectory(filepath.Dir(destination))
}

func restartNativeApplication(ctx context.Context) error {
	command := exec.CommandContext(ctx, "systemctl", "restart", "walnutcms-api.service", "walnutcms-worker.service")
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("restart rolled-back application: %w: %s", err, tailOutput(output, 2048))
	}
	restartNativePluginServices(ctx)
	return nil
}

// nativePluginUnits run sidecar plugins next to the CMS. They are optional:
// an install may not have them, and a failure to restart them must never
// fail an update of the core.
var nativePluginUnits = []string{"walnutcms-plugin-runner.service", "walnutcms-plugin-egress.service"}

// restartNativePluginServices moves enabled plugin services onto the new
// binary, starting them if the installer has just enabled them. Units an
// operator disabled, or an install without them, are left alone.
func restartNativePluginServices(ctx context.Context) {
	var enabled []string
	for _, unit := range nativePluginUnits {
		if exec.CommandContext(ctx, "systemctl", "is-enabled", "--quiet", unit).Run() == nil {
			enabled = append(enabled, unit)
		}
	}
	if len(enabled) == 0 {
		return
	}
	args := append([]string{"restart"}, enabled...)
	if output, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput(); err != nil {
		slog.Warn("Plugin services did not restart after the update; the CMS runs without sidecar plugins until they do",
			"error", err, "output", tailOutput(output, 512))
	}
}

func (a *Agent) nativeProbePorts() (map[string]string, error) {
	ports := make(map[string]string, 2)
	for _, probe := range []struct{ role, key, fallback string }{
		{"api", "PORT", "8080"},
		{"worker", "WORKER_HEALTH_PORT", "8081"},
	} {
		port, err := readEnvironmentValueOrDefault(a.config.NativeEnvFile, probe.key, probe.fallback)
		if err != nil {
			return nil, err
		}
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return nil, fmt.Errorf("%s must be a valid TCP port in the native environment", probe.key)
		}
		ports[probe.role] = strconv.Itoa(number)
	}
	return ports, nil
}

func (a *Agent) waitNativeLive(ctx context.Context, version, commit string) error {
	ports, err := a.nativeProbePorts()
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.NewTimer(2 * time.Minute)
	defer deadline.Stop()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		allLive := true
		for role, port := range ports {
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/livez", nil)
			if err != nil {
				return err
			}
			response, err := client.Do(request)
			if err != nil {
				allLive = false
				break
			}
			_ = response.Body.Close()
			if response.StatusCode != http.StatusOK ||
				response.Header.Get("X-WalnutCMS-Version") != version ||
				response.Header.Get("X-WalnutCMS-Commit") != commit ||
				response.Header.Get("X-WalnutCMS-Role") != role {
				allLive = false
				break
			}
		}
		if allLive {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("rolled-back API and worker did not become live")
		case <-ticker.C:
		}
	}
}
