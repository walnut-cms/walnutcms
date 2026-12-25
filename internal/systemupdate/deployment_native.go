package systemupdate

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/releaseversion"
)

const deploySyncCommand = "sync-deploy"

const (
	syncScopeFull        = "full"
	syncScopeApplication = "application"
)

// deploymentSyncScope decides how much of a release's deployment bundle to
// apply. Moving to an older release refreshes only the application, so the
// controller never downgrades.
func deploymentSyncScope(version, sourceVersion string) string {
	if comparison, err := releaseversion.Compare(version, sourceVersion); err != nil || comparison < 0 {
		return syncScopeApplication
	}
	return syncScopeFull
}

// syncDeployment applies the release's deployment bundle: systemd units on a
// native installation, Compose manifests in a Compose one, plus the controller
// side and proxy routes when upgrading. The bundle's own installer runs, so a
// release brings the install logic that matches its files. The caller holds
// the installer lock; the installer inherits it as descriptor 3 rather than
// waiting on it.
func (a *Agent) syncDeployment(ctx context.Context, payload ReleasePayload, sourceVersion string, lock *installerLock) error {
	if payload.DeployBundle == "" {
		return nil
	}
	if lock == nil || lock.File() == nil {
		return errors.New("the installer lock must be held to apply a deployment bundle")
	}
	scope := deploymentSyncScope(payload.Version, sourceVersion)
	installer := filepath.Join(filepath.Dir(payload.DeployBundle), "target-install.sh")
	if err := os.Remove(installer); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := extractBundleInstaller(payload.DeployBundle, installer); err != nil {
		return err
	}
	env := []string{"WALNUTCMS_DEPLOY_BUNDLE=" + payload.DeployBundle, "WALNUTCMS_DEPLOY_SCOPE=" + scope, "WALNUTCMS_INSTALL_LOCK_FD=3"}
	if _, err := a.commandWithFiles(ctx, env, []*os.File{lock.File()}, "bash", installer, deploySyncCommand); err != nil {
		return fmt.Errorf("apply release deployment bundle: %w", err)
	}
	if scope == syncScopeFull {
		a.controllerReplaced.Store(true)
	}
	return nil
}

// restartIfControllerReplaced moves the controller to the release it has just
// installed. A native one stops serving, so systemd (Restart=always) starts the
// new binary; a Compose one has its container recreated. The operation status
// is already persisted and survives the restart.
func (a *Agent) restartIfControllerReplaced() {
	if a.deploymentMode() == "compose" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := a.replaceComposeUpdater(ctx); err != nil {
			slog.Warn("The updater keeps running the previous release until the next upgrade or repair", "error", err)
		}
		return
	}
	if a.controllerReplaced.Load() && a.restart != nil {
		a.restartOnce.Do(func() { close(a.restart) })
	}
}

func extractBundleInstaller(archive, destination string) error {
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
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return errors.New("deployment bundle contains no installer")
		}
		if err != nil {
			return err
		}
		if strings.TrimPrefix(header.Name, "./") != "install.sh" || header.Typeflag != tar.TypeReg {
			continue
		}
		if header.Size <= 0 || header.Size > 4<<20 {
			return errors.New("deployment bundle installer has an unexpected size")
		}
		output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if err != nil {
			return err
		}
		_, copyErr := io.CopyN(output, reader, header.Size)
		return errors.Join(copyErr, output.Close())
	}
}
