package systemupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// DeploymentConfig is operator-owned, never accepted from a CMS request.
// The CMS can select signed releases, but cannot select projects, namespaces,
// commands, credentials, paths, values files, or container repositories.
type DeploymentConfig struct {
	RecoverySecret   string `json:"recovery_secret,omitempty"`
	Mode             string `json:"mode"`
	ComposeProject   string `json:"compose_project,omitempty"`
	ComposeEnvFile   string `json:"compose_env_file,omitempty"`
	Namespace        string `json:"namespace,omitempty"`
	HelmRelease      string `json:"helm_release,omitempty"`
	APIDeployment    string `json:"api_deployment,omitempty"`
	WorkerDeployment string `json:"worker_deployment,omitempty"`
	ImageRepository  string `json:"image_repository,omitempty"`
	PluginDirectory  string `json:"plugin_directory,omitempty"`
	// MediaDirectory holds local media files when the environment file does not
	// name their location.
	MediaDirectory  string `json:"media_directory,omitempty"`
	PublicStatusURL string `json:"public_status_url,omitempty"`
}

type ReleasePayload struct {
	SHA256      string `json:"sha256,omitempty"`
	OperationID string `json:"operation_id"`
	Version     string `json:"version"`
	Commit      string `json:"commit"`
	Image       string `json:"image,omitempty"`
	Binary      string `json:"binary,omitempty"`
	Chart       string `json:"chart,omitempty"`
	// DeployBundle is the verified deployment bundle applied with a native
	// binary or a Compose image.
	DeployBundle string `json:"deploy_bundle,omitempty"`
}

type DeploymentSnapshot struct {
	Mode                string `json:"mode"`
	Version             string `json:"version"`
	Commit              string `json:"commit"`
	Image               string `json:"image,omitempty"`
	APIReplicas         int    `json:"api_replicas"`
	WorkerReplicas      int    `json:"worker_replicas"`
	ConfigurationSHA256 string `json:"configuration_sha256"`
}

type commandRunner func(context.Context, []string, []byte, string, ...string) ([]byte, error)

func runDeploymentCommand(ctx context.Context, env []string, input []byte, name string, args ...string) ([]byte, error) {
	return runDeploymentCommandWithFiles(ctx, env, input, nil, name, args...)
}

// runDeploymentCommandWithFiles passes extraFiles to the child as descriptors
// 3, 4, ... in order.
func runDeploymentCommandWithFiles(ctx context.Context, env []string, input []byte, extraFiles []*os.File, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.ExtraFiles = extraFiles
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	if input != nil {
		cmd.Stdin = strings.NewReader(string(input))
	}
	// Callers parse standard output, so warnings must not be mixed into it.
	var output, diagnostics bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &diagnostics
	if err := cmd.Run(); err != nil {
		// Commands can print database URLs or Secret values. Keep diagnostics in
		// the controller's own log, never reflect raw stderr into the Super
		// Admin API.
		slog.Error("Deployment command failed", "command", filepath.Base(name), "error", err, "output", tailOutput(append(diagnostics.Bytes(), output.Bytes()...), 4096))
		return nil, fmt.Errorf("%s failed: %w", filepath.Base(name), err)
	}
	return output.Bytes(), nil
}

var deploymentName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)
var immutableImage = regexp.MustCompile(`^[a-z0-9][a-z0-9./:_-]*@sha256:[0-9a-f]{64}$`)

func (a *Agent) deploymentMode() string {
	if a.config.Deployment.Mode != "" {
		return a.config.Deployment.Mode
	}
	return "native"
}

func (a *Agent) command(ctx context.Context, env []string, input []byte, name string, args ...string) ([]byte, error) {
	if a.config.RunCommand != nil {
		return a.config.RunCommand(ctx, env, input, name, args...)
	}
	return runDeploymentCommand(ctx, env, input, name, args...)
}

// commandWithFiles is command for children that inherit open descriptors.
// A configured RunCommand cannot receive descriptors and gets only env.
func (a *Agent) commandWithFiles(ctx context.Context, env []string, extraFiles []*os.File, name string, args ...string) ([]byte, error) {
	if a.config.RunCommand != nil {
		return a.config.RunCommand(ctx, env, nil, name, args...)
	}
	return runDeploymentCommandWithFiles(ctx, env, nil, extraFiles, name, args...)
}

func (a *Agent) validateDeployment() error {
	c := a.config.Deployment
	switch a.deploymentMode() {
	case "native":
		return nil
	case "compose":
		files := a.composeFiles()
		if len(files) == 0 {
			return errors.New("set COMPOSE_FILE in .env to the Compose files of this installation")
		}
		if !deploymentName.MatchString(c.ComposeProject) || !filepath.IsAbs(c.ComposeEnvFile) {
			return errors.New("register an absolute Compose environment and project")
		}
		for _, path := range files {
			if !filepath.IsAbs(path) || !fileIsRegular(path) {
				return fmt.Errorf("the updater cannot read %s, which COMPOSE_FILE names; keep Compose files in the installation directory", path)
			}
		}
	case "kubernetes":
		for _, name := range []string{c.Namespace, c.HelmRelease, c.APIDeployment, c.WorkerDeployment} {
			if !deploymentName.MatchString(name) {
				return errors.New("register the controller namespace, Helm release, API and worker deployments")
			}
		}
	default:
		return errors.New("unrecognized release deployment adapter")
	}
	if c.ImageRepository == "" || strings.ContainsAny(c.ImageRepository, "@ \n\r\t") {
		return errors.New("register the allowed release image repository")
	}
	if !filepath.IsAbs(c.PluginDirectory) {
		return errors.New("mount the installation plugin directory into the controller")
	}
	return nil
}

// stageRelease prepares the signed release payload. With archive set, the
// payload comes from that recovery archive instead of the release service, and
// a container image must already be present on this host.
func (a *Agent) stageRelease(ctx context.Context, manifest Manifest, commit, operationID string, archive *archivedRelease) (ReleasePayload, error) {
	payload := ReleasePayload{Version: manifest.Version, Commit: commit, OperationID: operationID}
	root := filepath.Join(a.config.StateDir, "staging", operationID)
	if err := os.MkdirAll(root, 0700); err != nil {
		return payload, err
	}
	stage := func(artifact Artifact) (string, error) {
		if archive != nil {
			return archive.stageArtifact(root, artifact)
		}
		return a.stageArtifact(ctx, root, artifact)
	}
	key := "walnutcms_linux_" + runtime.GOARCH
	if a.deploymentMode() != "native" {
		if !immutableImage.MatchString(manifest.Image) || !strings.HasPrefix(manifest.Image, a.config.Deployment.ImageRepository+"@sha256:") {
			return payload, errors.New("signed release has no immutable image from the registered repository")
		}
		payload.Image = manifest.Image
		if a.deploymentMode() == "compose" {
			bundle, found := manifest.Artifacts["walnutcms_deploy"]
			if !found {
				return payload, errors.New("signed release is missing walnutcms_deploy")
			}
			var err error
			if payload.DeployBundle, err = stage(bundle); err != nil {
				return payload, err
			}
			return payload, a.stageComposeImage(ctx, payload, archive != nil)
		}
		key = "helm_chart"
	}
	artifact, exists := manifest.Artifacts[key]
	if !exists {
		return payload, fmt.Errorf("signed release is missing %s", key)
	}
	if a.deploymentMode() == "kubernetes" {
		path, err := stage(artifact)
		if err != nil {
			return payload, err
		}
		payload.Chart = path
		payload.SHA256 = artifact.SHA256
		return payload, nil
	}
	payload.Binary = filepath.Join(root, "target-walnutcms")
	// Always derive the executable from the verified archive. A crash may have
	// left a truncated executable at the previous extraction checkpoint.
	if archive != nil {
		// Recovery archives keep the installed executable, not the release tarball;
		// the identity check below still binds it to the signed release.
		if err := archive.extract("artifacts/walnutcms", payload.Binary, 0700); err != nil {
			return payload, err
		}
	} else {
		path, err := stage(artifact)
		if err != nil {
			return payload, err
		}
		temporary := payload.Binary + ".extracting"
		if err := os.Remove(temporary); err != nil && !os.IsNotExist(err) {
			return payload, err
		}
		if err := extractRollbackBinary(path, temporary); err != nil {
			return payload, err
		}
		if err := os.Rename(temporary, payload.Binary); err != nil {
			return payload, err
		}
	}
	if err := syncStateDirectory(root); err != nil {
		return payload, err
	}
	version, build, err := installedApplicationIdentity(payload.Binary)
	if err != nil || version != payload.Version || build != commit {
		return payload, errors.New("binary identity differs from the signed release")
	}
	file, err := inspectRecoveryFile(root, payload.Binary)
	if err != nil {
		return payload, err
	}
	payload.SHA256 = file.SHA256
	// Older releases may lack a bundle; their binary still installs.
	if bundle, ok := manifest.Artifacts["walnutcms_deploy"]; ok {
		if payload.DeployBundle, err = stage(bundle); err != nil {
			return payload, err
		}
	}
	return payload, nil
}

// stageArtifact downloads a signed release artifact once and verifies its
// checksum on every call, so resumed transitions reuse the staged copy.
func (a *Agent) stageArtifact(ctx context.Context, root string, artifact Artifact) (string, error) {
	path := filepath.Join(root, artifact.Filename)
	if !fileIsRegular(path) {
		_ = os.Remove(path + ".partial")
		if err := a.downloadArtifact(ctx, artifact, path); err != nil {
			return "", err
		}
	}
	actual, err := inspectRecoveryFile(root, path)
	if err != nil || actual.SHA256 != artifact.SHA256 || actual.Size != artifact.Size {
		return "", errors.New("staged release artifact checksum changed")
	}
	return path, nil
}

func (a *Agent) deploymentIdentity(ctx context.Context) (DeploymentSnapshot, error) {
	if a.deploymentMode() == "native" {
		version, commit, err := installedApplicationIdentity(a.config.ApplicationBinaryPath)
		return DeploymentSnapshot{Mode: "native", Version: version, Commit: commit, APIReplicas: 1, WorkerReplicas: 1}, err
	}
	return a.containerIdentity(ctx)
}

func (a *Agent) stopDeployment(ctx context.Context) error {
	switch a.deploymentMode() {
	case "native":
		_, err := a.command(ctx, nil, nil, "systemctl", "stop", "walnutcms-api.service", "walnutcms-worker.service")
		return err
	case "compose":
		_, err := a.compose(ctx, nil, "stop", "--timeout", "60", "api", "worker")
		return err
	default:
		return a.stopKubernetes(ctx)
	}
}

func (a *Agent) migrateDeployment(ctx context.Context, payload ReleasePayload, operationID string) error {
	switch a.deploymentMode() {
	case "native":
		env, err := environmentFile(a.config.NativeEnvFile)
		if err != nil {
			return err
		}
		env = append(env, "WALNUTCMS_OPERATION_ID="+operationID)
		_, err = a.command(ctx, env, nil, payload.Binary, "migrate")
		return err
	case "compose":
		return a.migrateCompose(ctx, payload, operationID)
	default:
		return a.kubernetesMigration(ctx, payload, operationID)
	}
}

// activateDeployment runs while the caller holds the installer lock, which
// native and Compose activation hand to the deployment installer.
func (a *Agent) activateDeployment(ctx context.Context, payload ReleasePayload, snapshot DeploymentSnapshot, databaseURL string, lock *installerLock) error {
	switch a.deploymentMode() {
	case "native":
		if databaseURL != "" {
			if err := a.setEnvironmentValue("DATABASE_URL", databaseURL); err != nil {
				return err
			}
		}
		if err := atomicInstallBinary(payload.Binary, a.config.ApplicationBinaryPath); err != nil {
			return err
		}
		// After the binary swap, so an upgrade refreshes the controller copy
		// from it too.
		if err := a.syncDeployment(ctx, payload, snapshot.Version, lock); err != nil {
			return err
		}
		return restartNativeApplication(ctx)
	case "compose":
		return a.activateCompose(ctx, payload, snapshot, databaseURL, lock)
	default:
		return a.activateKubernetes(ctx, payload, snapshot, databaseURL)
	}
}

func (a *Agent) verifyDeployment(ctx context.Context, payload ReleasePayload, snapshot DeploymentSnapshot) error {
	if a.deploymentMode() == "native" {
		return a.waitNativeLive(ctx, payload.Version, payload.Commit)
	}
	return a.verifyContainers(ctx, payload, snapshot)
}

func environmentFile(path string) ([]string, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var env []string
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, _, ok := strings.Cut(line, "=")
		if !ok {
			return nil, errors.New("invalid controller environment file")
		}
		value, err := readEnvironmentValue(path, name)
		if err != nil {
			return nil, err
		}
		env = append(env, name+"="+value)
	}
	return env, nil
}

func (a *Agent) verifyPayload(record TransitionRecord) error {
	p := record.Payload
	if p.OperationID != record.Plan.ID || p.Version != record.Plan.TargetVersion || p.Commit != record.Plan.TargetCommit {
		return errors.New("staged payload differs from approved plan")
	}
	var manifest Manifest
	if err := json.Unmarshal(record.ManifestBody, &manifest); err != nil {
		return err
	}
	if a.deploymentMode() != "native" && (p.Image != manifest.Image || !immutableImage.MatchString(p.Image)) {
		return errors.New("staged image differs from signed release")
	}
	path := p.Binary
	if a.deploymentMode() == "kubernetes" {
		path = p.Chart
		if manifest.Artifacts["helm_chart"].SHA256 != p.SHA256 {
			return errors.New("staged chart differs from signed release")
		}
	}
	switch record.Phase {
	case "verifying", "verified", "restore_verifying", "restore_verified":
		// The files are installed; the running release is verified instead.
		return nil
	}
	staged := map[string]string{path: p.SHA256, p.DeployBundle: manifest.Artifacts["walnutcms_deploy"].SHA256}
	for path, checksum := range staged {
		if path == "" {
			continue
		}
		file, err := inspectRecoveryFile(filepath.Join(a.config.StateDir, "staging", record.Plan.ID), path)
		if err != nil || file.SHA256 != checksum {
			return errors.New("staged artifact changed; keep maintenance closed and recover the verified artifact")
		}
	}
	return nil
}
