package systemupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/releaseversion"
)

// In a Compose installation the controller runs as the updater service. The
// installation directory records which release runs: the controller edits its
// .env and manifests, then asks Docker Compose to apply them. Running
// `docker compose up` or the installer by hand later gives the same deployment.

const (
	defaultImageRepository = "registry.walnutcms.com/walnutcms"
	dockerSocket           = "/var/run/docker.sock"

	composeVersionKey = "WALNUTCMS_VERSION"
	// composeUpdaterVersionKey keeps the updater on its release during an
	// operation and while the application is rolled back. It is empty when both
	// run the same release.
	composeUpdaterVersionKey = "WALNUTCMS_UPDATER_VERSION"
	composeUpdaterService    = "updater"
	composeProxyService      = "caddy"
)

// composeCoreServices are never started as a side effect of switching the
// application: the controller handles each of them itself, or leaves it alone.
var composeCoreServices = []string{"api", "worker", "migrate", "postgres", composeProxyService, composeUpdaterService}

// ComposeDeployment describes the installation in directory, laid out by the
// installer. The directory must have the same path here as on the host, because
// Docker resolves the manifests' relative mounts on the host.
func ComposeDeployment(directory string) DeploymentConfig {
	config := DeploymentConfig{
		Mode: "compose", ComposeProject: "walnutcms",
		ComposeEnvFile:  filepath.Join(directory, ".env"),
		ImageRepository: defaultImageRepository,
		PluginDirectory: "/var/lib/walnutcms/plugins",
		MediaDirectory:  "/var/lib/walnutcms/media",
	}
	if image, err := readEnvironmentValue(config.ComposeEnvFile, "WALNUTCMS_IMAGE"); err == nil {
		config.ImageRepository = image
	}
	// The status page needs HTTPS, because its link carries a credential.
	if appURL, err := readEnvironmentValue(config.ComposeEnvFile, "APP_URL"); err == nil && strings.HasPrefix(appURL, "https://") {
		config.PublicStatusURL = strings.TrimRight(appURL, "/") + "/_release"
	}
	return config
}

// composeFiles lists the manifests that COMPOSE_FILE in .env names. It is read
// on every use, because an operator can add their own manifests at any time and
// an update must not drop them.
func (a *Agent) composeFiles() []string {
	environmentFile := a.config.Deployment.ComposeEnvFile
	names, err := readEnvironmentValue(environmentFile, "COMPOSE_FILE")
	if err != nil {
		return nil
	}
	files := strings.Split(names, ":")
	for index, file := range files {
		if !path.IsAbs(file) {
			files[index] = path.Join(filepath.Dir(environmentFile), file)
		}
	}
	return files
}

func (a *Agent) composeArguments(args ...string) []string {
	c := a.config.Deployment
	base := []string{"compose", "--project-name", c.ComposeProject, "--env-file", c.ComposeEnvFile}
	for _, file := range a.composeFiles() {
		base = append(base, "--file", file)
	}
	return append(base, args...)
}

func (a *Agent) compose(ctx context.Context, env []string, args ...string) ([]byte, error) {
	return a.command(ctx, env, nil, "docker", a.composeArguments(args...)...)
}

func (a *Agent) composeReleaseTag(version string) string {
	return a.config.Deployment.ImageRepository + ":" + version
}

func (a *Agent) composeProcesses(ctx context.Context) ([]managedProcess, error) {
	var processes []managedProcess
	for _, role := range []string{"api", "worker"} {
		body, err := a.compose(ctx, nil, "ps", "--all", "--quiet", role)
		if err != nil {
			return nil, err
		}
		for _, id := range strings.Fields(string(body)) {
			body, err = a.command(ctx, nil, nil, "docker", "inspect", id)
			if err != nil {
				return nil, err
			}
			var containers []struct {
				Image  string
				Config struct {
					Image  string
					Labels map[string]string
				}
				State struct{ Running bool }
			}
			if err := json.Unmarshal(body, &containers); err != nil || len(containers) != 1 {
				return nil, errors.New("invalid Docker inspection response")
			}
			c := containers[0]
			if c.Config.Labels["com.docker.compose.project"] != a.config.Deployment.ComposeProject || c.Config.Labels["com.docker.compose.service"] != role || !c.State.Running {
				return nil, errors.New("registered Compose workloads are missing, stopped, or owned by another project")
			}
			image, err := a.composeImage(ctx, c.Image, c.Config.Image)
			if err != nil {
				return nil, err
			}
			processes = append(processes, managedProcess{ID: id, Role: role, Image: image})
		}
	}
	return processes, nil
}

// composeImage names a container's image by the digest it was pulled with.
// The manifests select images by release tag, which a signed release is not
// identified by. An image that never came from the registered repository, such
// as a local build, keeps its configured name.
func (a *Agent) composeImage(ctx context.Context, id, configured string) (string, error) {
	body, err := a.command(ctx, nil, nil, "docker", "image", "inspect", "--format", "{{json .RepoDigests}}", id)
	if err != nil {
		return "", err
	}
	var digests []string
	if err := json.Unmarshal(body, &digests); err != nil {
		return "", errors.New("invalid Docker image inspection response")
	}
	for _, digest := range digests {
		if strings.HasPrefix(digest, a.config.Deployment.ImageRepository+"@") {
			return digest, nil
		}
	}
	return configured, nil
}

// composeInstalledVersion reads the running release from the installation's
// own record, which is available even while Docker or the API is starting.
func (a *Agent) composeInstalledVersion() string {
	version, err := readEnvironmentValue(a.config.Deployment.ComposeEnvFile, composeVersionKey)
	if err != nil {
		return ""
	}
	if _, err := releaseversion.Parse(version); err != nil {
		return ""
	}
	return version
}

// stageComposeImage pulls the signed image by digest and checks that it is the
// release it claims to be.
func (a *Agent) stageComposeImage(ctx context.Context, payload ReleasePayload, offline bool) error {
	if offline {
		if _, err := a.command(ctx, nil, nil, "docker", "image", "inspect", payload.Image); err != nil {
			return fmt.Errorf("image %s is not on this server and the registry is unreachable; pull or load it, then resume", payload.Image)
		}
	} else if _, err := a.command(ctx, nil, nil, "docker", "pull", payload.Image); err != nil {
		return fmt.Errorf("%w: %v", errReleaseSourceUnavailable, err)
	}
	body, err := a.command(ctx, nil, nil, "docker", "run", "--rm", "--network=none", "--read-only", "--cap-drop=ALL", payload.Image, "version")
	if err != nil {
		return err
	}
	version, build, err := parseInstalledApplicationIdentity(body)
	if err != nil || version != payload.Version || build != payload.Commit {
		return errors.New("image identity differs from the signed release")
	}
	return nil
}

// tagComposeImage gives the verified image the release tag that the manifests
// use. It runs right before each use, because a tag can be moved or removed
// while an operation is interrupted.
func (a *Agent) tagComposeImage(ctx context.Context, payload ReleasePayload) error {
	tag := func() error {
		_, err := a.command(ctx, nil, nil, "docker", "tag", payload.Image, a.composeReleaseTag(payload.Version))
		return err
	}
	if tag() == nil {
		return nil
	}
	// A cleanup removed the image, which no container used yet.
	if _, err := a.command(ctx, nil, nil, "docker", "pull", payload.Image); err != nil {
		return fmt.Errorf("image %s is no longer on this server: %w", payload.Image, err)
	}
	return tag()
}

func (a *Agent) migrateCompose(ctx context.Context, payload ReleasePayload, operationID string) error {
	if err := a.tagComposeImage(ctx, payload); err != nil {
		return err
	}
	// .env still names the running release here. Until activation, only this
	// command uses the new one.
	_, err := a.compose(ctx, []string{composeVersionKey + "=" + payload.Version},
		"run", "--rm", "--no-deps", "-e", "WALNUTCMS_OPERATION_ID="+operationID, "migrate", "migrate")
	return err
}

func (a *Agent) activateCompose(ctx context.Context, payload ReleasePayload, snapshot DeploymentSnapshot, databaseURL string, lock *installerLock) error {
	if err := a.tagComposeImage(ctx, payload); err != nil {
		return err
	}
	if databaseURL != "" {
		if err := a.setEnvironmentValue("DATABASE_URL", databaseURL); err != nil {
			return err
		}
	}
	if err := a.syncDeployment(ctx, payload, snapshot.Version, lock); err != nil {
		return err
	}
	// Recovering from a release that does not start takes a working updater.
	if err := a.setEnvironmentValue(composeUpdaterVersionKey, a.controllerVersion); err != nil {
		return err
	}
	if err := a.setEnvironmentValue(composeVersionKey, payload.Version); err != nil {
		return err
	}
	if _, err := a.compose(ctx, nil, "up", "--detach", "--no-deps", "--force-recreate",
		"--scale", fmt.Sprintf("api=%d", snapshot.APIReplicas), "--scale", fmt.Sprintf("worker=%d", snapshot.WorkerReplicas), "api", "worker"); err != nil {
		return err
	}
	// The remaining services follow the release: the plugin runner's protocol
	// and sandbox shim must match the API. They are optional, so a failure here
	// never fails the core update.
	if err := a.updateOptionalComposeServices(ctx); err != nil {
		slog.Warn("Optional services were not updated to the new release", "error", err)
	}
	if err := a.updateComposeProxy(ctx); err != nil {
		slog.Warn("The proxy was not updated to the new release", "error", err)
	}
	return nil
}

func (a *Agent) updateOptionalComposeServices(ctx context.Context) error {
	body, err := a.compose(ctx, nil, "config", "--services")
	if err != nil {
		return err
	}
	optional := slices.DeleteFunc(strings.Fields(string(body)), func(service string) bool {
		return slices.Contains(composeCoreServices, service)
	})
	if len(optional) == 0 {
		return nil
	}
	_, err = a.compose(ctx, nil, append([]string{"up", "--detach", "--no-deps"}, optional...)...)
	return err
}

// updateComposeProxy applies a release's proxy image and routes. An operator
// who stopped the bundled proxy to use another one keeps it stopped.
func (a *Agent) updateComposeProxy(ctx context.Context) error {
	running, err := a.compose(ctx, nil, "ps", "--quiet", "--status", "running", composeProxyService)
	if err != nil || len(strings.Fields(string(running))) == 0 {
		return err
	}
	if _, err := a.compose(ctx, nil, "up", "--detach", "--no-deps", composeProxyService); err != nil {
		return err
	}
	// Compose does not notice a change in the mounted Caddyfile. Caddy checks
	// the new routes first and otherwise keeps serving the previous ones.
	_, err = a.compose(ctx, nil, "exec", "-T", composeProxyService, "caddy", "reload", "--config", "/etc/caddy/Caddyfile")
	return err
}

// unpinComposeUpdater lets the updater follow the release it has verified,
// unless that is an older one.
func (a *Agent) unpinComposeUpdater() error {
	if deploymentSyncScope(a.composeInstalledVersion(), a.controllerVersion) == syncScopeApplication {
		return nil
	}
	return a.setEnvironmentValue(composeUpdaterVersionKey, "")
}

// replaceComposeUpdater moves this service to the release that .env gives it.
// Docker stops this container on the way, so a short-lived one does the work.
func (a *Agent) replaceComposeUpdater(ctx context.Context) error {
	version := a.composeInstalledVersion()
	pinned, _ := readEnvironmentValue(a.config.Deployment.ComposeEnvFile, composeUpdaterVersionKey)
	if version == "" || version == a.controllerVersion || pinned != "" {
		return nil
	}
	directory := filepath.Dir(a.config.Deployment.ComposeEnvFile)
	args := []string{"run", "--detach", "--rm", "--network=none", "--user=0:0", "--entrypoint=docker",
		"--volume=" + dockerSocket + ":" + dockerSocket, "--volume=" + directory + ":" + directory + ":ro", a.composeReleaseTag(version)}
	_, err := a.command(ctx, nil, nil, "docker", append(args, a.composeArguments("up", "--detach", "--no-deps", composeUpdaterService)...)...)
	return err
}

// setEnvironmentValue changes one value of the installation's environment file.
func (a *Agent) setEnvironmentValue(key, value string) error {
	quote := quoteNativeEnvironmentValue
	if a.deploymentMode() == "compose" {
		quote = quoteComposeEnvironmentValue
	}
	encoded, err := quote(value)
	if err != nil {
		return err
	}
	body, err := os.ReadFile(a.config.NativeEnvFile)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(string(body), "\n"), "\n")
	found := false
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), key+"=") {
			lines[i] = key + "=" + encoded
			found = true
		}
	}
	if !found {
		lines = append(lines, key+"="+encoded)
	}
	return writePrivateState(a.config.NativeEnvFile, []byte(strings.Join(lines, "\n")+"\n"))
}

// quoteComposeEnvironmentValue uses single quotes, where Compose expands no
// variables and only the quote itself is escaped.
func quoteComposeEnvironmentValue(value string) (string, error) {
	if strings.ContainsAny(value, "\n\r\x00\\") {
		return "", errors.New("invalid environment value")
	}
	return "'" + strings.ReplaceAll(value, "'", `\'`) + "'", nil
}

func quoteNativeEnvironmentValue(value string) (string, error) {
	if strings.ContainsAny(value, "\n\r\x00") {
		return "", errors.New("invalid environment value")
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`, nil
}
