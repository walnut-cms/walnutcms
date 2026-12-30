package systemupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/releasecompat"
	"github.com/walnut-cms/walnutcms/internal/releaseversion"
	"gorm.io/gorm"
)

type AgentConfig struct {
	Deployment            DeploymentConfig
	RunCommand            commandRunner
	CurrentVersion        string
	UpdateURL             string
	PublicKey             ed25519.PublicKey
	StateDir              string
	InstallerPath         string
	InstallModeFile       string
	NativeEnvFile         string
	InstallVersionFile    string
	InstallerLockPath     string
	ApplicationBinaryPath string
	HTTPClient            *http.Client
	AllowInsecure         bool
}

type Agent struct {
	config                  AgentConfig
	fetcher                 ManifestFetcher
	applicationVersionError string
	// controllerVersion is the release this process was built from. It differs
	// from the application's after a rollback.
	controllerVersion string
	mu                sync.Mutex
	status            Status
	manifest          *Manifest
	restart           chan struct{}
	restartOnce       sync.Once
	checkRequested    chan struct{}
	// controllerReplaced records that a release installed a new controller
	// binary on disk while this process keeps running the previous one.
	controllerReplaced atomic.Bool
}

func NewAgent(config AgentConfig) (*Agent, error) {
	if strings.TrimSpace(config.CurrentVersion) == "" {
		config.CurrentVersion = "dev"
	}
	if strings.TrimSpace(config.UpdateURL) == "" {
		config.UpdateURL = DefaultUpdateURL
	}
	if strings.TrimSpace(config.StateDir) == "" {
		config.StateDir = DefaultStateDir
	}
	if strings.TrimSpace(config.InstallerPath) == "" {
		config.InstallerPath = DefaultInstaller
	}
	if strings.TrimSpace(config.InstallModeFile) == "" {
		config.InstallModeFile = "/etc/walnutcms/install-mode"
	}
	if strings.TrimSpace(config.NativeEnvFile) == "" {
		config.NativeEnvFile = "/etc/walnutcms/walnutcms.env"
	}
	if strings.TrimSpace(config.InstallVersionFile) == "" {
		config.InstallVersionFile = "/etc/walnutcms/install-version"
	}
	if strings.TrimSpace(config.InstallerLockPath) == "" {
		config.InstallerLockPath = "/run/lock/walnutcms-install.lock"
	}
	if strings.TrimSpace(config.ApplicationBinaryPath) == "" {
		config.ApplicationBinaryPath = "/usr/local/bin/walnutcms"
	}
	controllerVersion := config.CurrentVersion
	applicationVersionError := ""
	if config.Deployment.Mode == "" || config.Deployment.Mode == "native" {
		if fileIsRegular(config.ApplicationBinaryPath) {
			version, _, err := installedApplicationIdentity(config.ApplicationBinaryPath)
			if err != nil {
				applicationVersionError = fmt.Sprintf("Cannot read the installed application version: %v", err)
			} else {
				config.CurrentVersion = version
			}
		} else if fileIsRegular(config.InstallModeFile) {
			applicationVersionError = "The installed application binary is missing"
		}
	}
	if err := os.MkdirAll(config.StateDir, 0700); err != nil {
		return nil, fmt.Errorf("create updater state directory: %w", err)
	}
	agent := &Agent{
		config: config, applicationVersionError: applicationVersionError, controllerVersion: controllerVersion,
		fetcher: ManifestFetcher{
			BaseURL: config.UpdateURL, PublicKey: config.PublicKey,
			HTTPClient: config.HTTPClient, AllowInsecure: config.AllowInsecure,
		},
		status:         Status{CurrentVersion: config.CurrentVersion, Phase: PhaseIdle},
		restart:        make(chan struct{}),
		checkRequested: make(chan struct{}, 1),
	}
	if agent.deploymentMode() != "native" {
		// Controller and CMS releases evolve independently. Discover the actual
		// workloads; during interrupted transitions the durable status takes over.
		installed := ""
		if agent.deploymentMode() == "compose" {
			installed = agent.composeInstalledVersion()
		}
		if installed == "" {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			identity, err := agent.containerIdentity(ctx)
			cancel()
			if err == nil {
				installed = identity.Version
			}
		}
		if installed != "" {
			agent.config.CurrentVersion = installed
			agent.status.CurrentVersion = installed
		}
	}
	agent.initializeStatus()
	return agent, nil
}

func installedApplicationIdentity(path string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return "", "", err
	}
	return parseInstalledApplicationIdentity(output)
}

func parseInstalledApplicationIdentity(output []byte) (string, string, error) {
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) == 0 {
		return "", "", errors.New("application reported no version")
	}
	fields := strings.Fields(strings.TrimSpace(lines[0]))
	if len(fields) != 2 || fields[0] != "WalnutCMS" {
		return "", "", errors.New("application reported an invalid version")
	}
	if _, err := releaseversion.Parse(fields[1]); err != nil {
		return "", "", err
	}
	commit := ""
	for _, line := range lines[1:] {
		if value, found := strings.CutPrefix(strings.TrimSpace(line), "commit:"); found {
			commit = strings.TrimSpace(value)
			break
		}
	}
	return fields[1], commit, nil
}

func (a *Agent) initializeStatus() {
	modeBytes, modeErr := os.ReadFile(a.config.InstallModeFile)
	mode := strings.TrimSpace(string(modeBytes))
	if a.config.Deployment.Mode != "" {
		mode = a.config.Deployment.Mode
		modeErr = nil
	}
	a.status.InstallationMode = mode
	switch {
	case a.applicationVersionError != "":
		a.status.UnsupportedReason = a.applicationVersionError
	case modeErr != nil:
		a.status.UnsupportedReason = "This installation is not managed by the official WalnutCMS installer."
	case a.validateDeployment() != nil:
		a.status.UnsupportedReason = a.validateDeployment().Error()
	case runtime.GOOS != "linux":
		a.status.UnsupportedReason = "One-click updates are supported only on Linux."
	case runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64":
		a.status.UnsupportedReason = "This CPU architecture is not supported by one-click updates."
	case strings.TrimSpace(a.config.CurrentVersion) == "dev":
		a.status.UnsupportedReason = "Development builds cannot use production updates."
	case len(a.config.PublicKey) != ed25519.PublicKeySize:
		a.status.UnsupportedReason = "The update signing public key is not installed."
	case mode == "native" && !fileIsRegular(a.config.InstallerPath):
		a.status.UnsupportedReason = "The managed updater installer is missing. Run installer repair once."
	default:
		a.status.Supported = true
		a.status.DatabaseBackupRequired = true
	}

	statePath := filepath.Join(a.config.StateDir, "current.json")
	if persisted, err := os.ReadFile(statePath); err == nil {
		var status Status
		// A finished operation says nothing about a version the operator has
		// installed since. An unfinished one stays until it is resolved.
		if json.Unmarshal(persisted, &status) == nil &&
			(status.CurrentVersion == a.config.CurrentVersion || (status.OperationID != "" && status.Phase != PhaseComplete && a.holdsInstallation(status.OperationID))) {
			if a.deploymentMode() != "native" {
				a.config.CurrentVersion = status.CurrentVersion
			}
			if status.Phase == PhaseChecking {
				status.Phase = PhaseFailed
				status.Error = "The updater restarted before the previous update check completed. Check again."
				now := time.Now().UTC()
				status.CompletedAt = &now
			} else if status.Active() {
				status.Phase = PhaseFailed
				if status.Action == "rollback" {
					status.Error = "Rollback was interrupted. The controller-owned recovery marker remains in effect until the operation is verified by an operator."
				} else {
					status.Error = "The updater stopped before the previous operation completed. Check the preserved upgrade checkpoint and retry."
				}
				now := time.Now().UTC()
				status.CompletedAt = &now
			}
			status.Supported = a.status.Supported
			status.UnsupportedReason = a.status.UnsupportedReason
			status.InstallationMode = a.status.InstallationMode
			status.CurrentVersion = a.config.CurrentVersion
			a.status = status
		}
	}
	_ = a.persistLocked()
}

func (a *Agent) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", a.handleStatus)
	mux.HandleFunc("POST /v1/check", a.handleCheck)
	mux.HandleFunc("POST /v1/apply", a.handleApply)
	mux.HandleFunc("GET /v1/rollback/targets", a.handleRollbackTargets)
	mux.HandleFunc("GET /v1/rollback/releases", a.handleEarlierReleases)
	mux.HandleFunc("POST /v1/rollback/plan", a.handleRollbackPlan)
	mux.HandleFunc("POST /v1/rollback/apply", a.handleRollbackApply)
	mux.HandleFunc("GET /v1/release/options", a.handleReleaseOptions)
	mux.HandleFunc("POST /v1/release/resume", a.handleResume)
	mux.HandleFunc("POST /v1/recovery/confirm", a.handleRestoreConfirm)
	mux.HandleFunc("POST /v1/recovery/cancel", a.handleRestoreCancel)
	mux.HandleFunc("GET /v1/plugin-services", a.handlePluginServices)
	mux.HandleFunc("PUT /v1/plugin-services", a.handleSetPluginServices)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > MaxAgentRequestBody {
			writeAgentError(w, http.StatusRequestEntityTooLarge, "request_too_large", "Updater request is too large")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

func (a *Agent) CurrentStatus() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status
}

func (a *Agent) Serve(listener net.Listener) error {
	server := &http.Server{
		Handler: a.Handler(), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 70 * time.Second, IdleTimeout: 30 * time.Second,
	}
	serveDone := make(chan struct{})
	defer close(serveDone)
	background, stopBackground := context.WithCancel(context.Background())
	defer stopBackground()
	go a.checkForUpdatesHourly(background)
	go func() {
		select {
		case <-a.restart:
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = server.Shutdown(ctx)
		case <-serveDone:
		}
	}()
	err := server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (a *Agent) handleStatus(w http.ResponseWriter, _ *http.Request) {
	a.mu.Lock()
	status := a.status
	a.mu.Unlock()
	writeAgentStatus(w, http.StatusOK, status)
}

func (a *Agent) handleCheck(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	if !a.status.Supported {
		reason := a.status.UnsupportedReason
		a.mu.Unlock()
		writeAgentError(w, http.StatusUnprocessableEntity, "updates_unsupported", reason)
		return
	}
	if a.status.Active() || a.status.Phase == PhaseChecking || a.status.Phase == PhaseRestoreReview {
		a.mu.Unlock()
		writeAgentError(w, http.StatusConflict, "update_in_progress", "An update operation is already in progress")
		return
	}
	a.status.Phase = PhaseChecking
	a.status.Message = "Checking for a newer signed release"
	a.status.Error = ""
	_ = a.persistLocked()
	a.mu.Unlock()

	manifest, status, err := a.check(r.Context())
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.status.Phase = PhaseFailed
		a.status.Message = "Update check failed"
		a.status.Error = err.Error()
		_ = a.persistLocked()
		writeAgentError(w, http.StatusBadGateway, "update_check_failed", err.Error())
		return
	}
	a.manifest = &manifest
	a.status = status
	_ = a.persistLocked()
	writeAgentStatus(w, http.StatusOK, a.status)
}

func (a *Agent) handleApply(w http.ResponseWriter, r *http.Request) {
	writeAgentError(w, http.StatusConflict, "release_plan_required", "Review a release plan before installing an update")
}

// channel follows the installed release: a beta installation tracks the beta
// channel until it moves to a stable release.
//
// TODO(join-beta): before the first beta that follows a stable release, let a
// stable installation opt in to betas. Store the choice in the agent's state and
// return ChannelBeta here when it is on; checks and revocations already follow
// this method. Add an agent route and a super-admin API route to change it.
// Leaving the beta channel must also reset the highest version seen, or
// statusForManifest rejects the older stable release. The switch belongs in
// web/src/components/settings/SystemUpdateSettings.tsx.
func (a *Agent) channel() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return releaseversion.Channel(a.config.CurrentVersion)
}

func (a *Agent) check(ctx context.Context) (Manifest, Status, error) {
	manifest, err := a.fetcher.Fetch(ctx, a.channel())
	if err != nil {
		return Manifest{}, Status{}, err
	}
	status, err := a.statusForManifest(manifest)
	return manifest, status, err
}

func (a *Agent) statusForManifest(manifest Manifest) (Status, error) {
	a.mu.Lock()
	highestSeen, installed := a.status.LatestVersion, a.config.CurrentVersion
	a.mu.Unlock()
	if highestSeen != "" {
		comparison, compareErr := releaseversion.Compare(manifest.Version, highestSeen)
		if compareErr != nil {
			return Status{}, compareErr
		}
		if comparison < 0 {
			return Status{}, fmt.Errorf("signed update manifest version %s is older than the previously observed release %s", manifest.Version, highestSeen)
		}
	}
	comparison, err := releaseversion.Compare(installed, manifest.Version)
	if err != nil {
		return Status{}, fmt.Errorf("compare installed version: %w", err)
	}
	if manifest.MinimumSourceVersion != "" {
		minimumComparison, err := releaseversion.Compare(installed, manifest.MinimumSourceVersion)
		if err != nil {
			return Status{}, err
		}
		if minimumComparison < 0 {
			return Status{}, fmt.Errorf("version %s cannot update directly to %s; first install at least %s", installed, manifest.Version, manifest.MinimumSourceVersion)
		}
	}
	if _, ok := manifest.Artifacts["walnutcms_linux_"+runtime.GOARCH]; !ok {
		return Status{}, fmt.Errorf("release %s has no artifact for linux/%s", manifest.Version, runtime.GOARCH)
	}
	if _, ok := manifest.Artifacts["walnutcms_deploy"]; !ok {
		return Status{}, fmt.Errorf("release %s has no deployment bundle", manifest.Version)
	}
	now := time.Now().UTC()
	phase := PhaseIdle
	message := "WalnutCMS is up to date"
	updateAvailable := comparison < 0
	if updateAvailable {
		phase = PhaseAvailable
		message = "A signed update is available"
	}
	return Status{
		Supported: true, InstallationMode: a.deploymentMode(), CurrentVersion: installed,
		LatestVersion: manifest.Version, UpdateAvailable: updateAvailable, Phase: phase,
		Message: message, CheckedAt: &now, PublishedAt: &manifest.PublishedAt,
		ReleaseNotesURL:          manifest.ReleaseNotesURL,
		EstimatedDowntimeSeconds: manifest.EstimatedDowntimeSeconds,
		DatabaseBackupRequired:   true,
	}, nil
}

func (a *Agent) checkControllerActivation(db *gorm.DB, bundle releasecompat.Bundle, operationID string) error {
	var activation models.SchemaCompatibilityState
	if err := db.First(&activation, "id = 'global'").Error; err != nil {
		return err
	}
	if activation.ControllerReleaseVersion != bundle.SourceVersion ||
		activation.ControllerBuildCommit != bundle.SourceBuildCommit || activation.ControllerOperationID != operationID {
		return errors.New("installed release does not match the controller activation")
	}
	return nil
}

func (a *Agent) downloadArtifact(ctx context.Context, artifact Artifact, destination string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, artifact.URL, nil)
	if err != nil {
		return err
	}
	client := a.config.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w: %v", artifact.Filename, errReleaseSourceUnavailable, err)
	}
	defer resp.Body.Close()
	expectedURL, urlErr := a.fetcher.validURL(artifact.URL)
	if urlErr != nil || resp.Request == nil || resp.Request.URL == nil || !sameAuthority(expectedURL, resp.Request.URL) {
		return fmt.Errorf("download %s redirected to an untrusted authority", artifact.Filename)
	}
	if unavailableStatus(resp.StatusCode) {
		return fmt.Errorf("download %s: %w: HTTP %d", artifact.Filename, errReleaseSourceUnavailable, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s returned HTTP %d", artifact.Filename, resp.StatusCode)
	}
	temporary := destination + ".partial"
	file, err := os.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("stage %s: %w", artifact.Filename, err)
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(resp.Body, artifact.Size+1))
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("write %s: %w", artifact.Filename, errors.Join(copyErr, closeErr))
	}
	if written != artifact.Size {
		_ = os.Remove(temporary)
		return fmt.Errorf("artifact %s size mismatch", artifact.Filename)
	}
	if hex.EncodeToString(hash.Sum(nil)) != artifact.SHA256 {
		_ = os.Remove(temporary)
		return fmt.Errorf("artifact %s checksum verification failed", artifact.Filename)
	}
	if err := os.Rename(temporary, destination); err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("commit %s: %w", artifact.Filename, err)
	}
	return nil
}

func (a *Agent) setPhase(jobID string, phase Phase, message string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.status.JobID != jobID {
		return
	}
	a.status.Phase = phase
	a.status.Message = message
	_ = a.persistLocked()
}

// noteJob replaces the operator-visible message without changing the phase.
func (a *Agent) noteJob(jobID string, message string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.status.JobID != jobID {
		return
	}
	a.status.Message = message
	_ = a.persistLocked()
}

func (a *Agent) fail(jobID string, err error) {
	now := time.Now().UTC()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.status.JobID != jobID {
		return
	}
	a.status.Phase = PhaseFailed
	a.status.Message = "Release operation stopped. Inspect the preserved checkpoint before resuming."
	a.status.Error = err.Error()
	a.status.CompletedAt = &now
	_ = a.persistLocked()
}

func (a *Agent) persistLocked() error {
	body, err := json.MarshalIndent(a.status, "", "  ")
	if err != nil {
		return err
	}
	return writePrivateState(filepath.Join(a.config.StateDir, "current.json"), body)
}

func writePrivateState(target string, body []byte) error {
	temporary, err := os.CreateTemp(filepath.Dir(target), ".state-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(body); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, target); err != nil {
		return err
	}
	return syncStateDirectory(filepath.Dir(target))
}

func readEnvironmentValue(path, key string) (string, error) {
	return readEnvironmentValueOrDefault(path, key, "")
}

func readEnvironmentValueOrDefault(path, key, fallback string) (string, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read native environment: %w", err)
	}
	// Like systemd's EnvironmentFile, the last assignment of a key wins.
	value, found := "", false
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, assigned, ok := strings.Cut(line, "=")
		if ok && name == key {
			value, found = strings.TrimSpace(assigned), true
		}
	}
	// Compose reads a single-quoted value literally, except for the quote.
	if len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'' {
		value = strings.ReplaceAll(value[1:len(value)-1], `\'`, "'")
	}
	if !found {
		if fallback != "" {
			return fallback, nil
		}
		return "", fmt.Errorf("%s is missing from the native environment", key)
	}
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		var decoded string
		if err := json.Unmarshal([]byte(value), &decoded); err != nil {
			return "", fmt.Errorf("decode %s from native environment: %w", key, err)
		}
		value = decoded
	}
	if value == "" || strings.ContainsAny(value, "\r\n\x00") {
		return "", fmt.Errorf("%s is missing or invalid in the native environment", key)
	}
	return value, nil
}

func writeAgentStatus(w http.ResponseWriter, statusCode int, status Status) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(agentEnvelope{Status: &status})
}

func writeAgentError(w http.ResponseWriter, statusCode int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(agentEnvelope{Error: &agentError{Code: code, Message: message}})
}

func randomID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

func fileIsRegular(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func tailOutput(body []byte, limit int) string {
	if len(body) > limit {
		body = body[len(body)-limit:]
	}
	return strings.TrimSpace(string(body))
}
