package systemupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// The services that run sidecar plugins are optional and take memory, so an
// administrator can turn them off. Compose records the choice as a profile in
// .env, systemd as the enabled state of the units. Updates follow it.

const (
	composeProfilesKey   = "COMPOSE_PROFILES"
	composePluginProfile = "plugins"
	// pluginServicesTimeout leaves the client time to receive the answer.
	pluginServicesTimeout        = 55 * time.Second
	pluginServicesCleanupTimeout = 30 * time.Second
)

var composePluginServices = []string{"plugin-egress", "plugin-runner"}

// PluginServices is the state of the services that run sidecar plugins.
type PluginServices struct {
	Enabled bool `json:"enabled"`
}

type pluginServicesEnvelope struct {
	PluginServices *PluginServices `json:"plugin_services,omitempty"`
	Error          *agentError     `json:"error,omitempty"`
}

func (a *Agent) handlePluginServices(w http.ResponseWriter, r *http.Request) {
	if !a.managesPluginServices(w) {
		return
	}
	enabled, err := a.pluginServicesEnabled(r.Context())
	writePluginServices(w, enabled, err)
}

func (a *Agent) handleSetPluginServices(w http.ResponseWriter, r *http.Request) {
	if !a.managesPluginServices(w) {
		return
	}
	var request struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxAgentRequestBody)).Decode(&request); err != nil || request.Enabled == nil {
		writeAgentError(w, http.StatusBadRequest, "invalid_request", "Choose whether plugins are on or off")
		return
	}
	// A change that has started should finish even when the browser is closed.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), pluginServicesTimeout)
	defer cancel()
	lockCtx, cancelLock := context.WithTimeout(ctx, 2*time.Second)
	defer cancelLock()
	lock, err := acquireInstallerLock(lockCtx, a.config.InstallerLockPath)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		writePluginServices(w, false, err)
		return
	}
	if err != nil {
		writeAgentError(w, http.StatusConflict, "update_in_progress", "An update is running on this server. Try again when it has finished")
		return
	}
	defer lock.Close()
	err = a.setPluginServices(ctx, *request.Enabled)
	writePluginServices(w, *request.Enabled, err)
}

func (a *Agent) managesPluginServices(w http.ResponseWriter) bool {
	if a.deploymentMode() == "kubernetes" || a.validateDeployment() != nil {
		writeAgentError(w, http.StatusUnprocessableEntity, "plugin_services_unsupported", "This installation does not manage its plugin services from the dashboard")
		return false
	}
	return true
}

func writePluginServices(w http.ResponseWriter, enabled bool, err error) {
	if err != nil {
		writeAgentError(w, http.StatusInternalServerError, "plugin_services_failed", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(pluginServicesEnvelope{PluginServices: &PluginServices{Enabled: enabled}})
}

func (a *Agent) pluginServicesEnabled(ctx context.Context) (bool, error) {
	if a.deploymentMode() == "compose" {
		return slices.Contains(a.composeProfiles(), composePluginProfile), nil
	}
	state, err := a.command(ctx, nil, nil, "systemctl", "show", "--property=UnitFileState", "--value", nativePluginUnits[0])
	return strings.TrimSpace(string(state)) == "enabled", err
}

func (a *Agent) setPluginServices(ctx context.Context, enabled bool) error {
	if a.deploymentMode() == "compose" {
		return a.setComposePluginServices(ctx, enabled)
	}
	return a.setNativePluginServices(ctx, enabled)
}

func (a *Agent) setNativePluginServices(ctx context.Context, enabled bool) error {
	if !enabled {
		return a.switchNativePluginUnits(ctx, "disable")
	}
	previous, err := a.pluginServicesEnabled(ctx)
	if err != nil {
		return err
	}
	err = a.switchNativePluginUnits(ctx, "enable")
	if err == nil || previous {
		return err
	}
	// systemd enables units before it starts them, and keeps retrying.
	cleanup, cancel := pluginServicesCleanup(ctx)
	defer cancel()
	return errors.Join(err, a.switchNativePluginUnits(cleanup, "disable"))
}

func (a *Agent) switchNativePluginUnits(ctx context.Context, action string) error {
	_, err := a.command(ctx, nil, nil, "systemctl", append([]string{action, "--now"}, nativePluginUnits...)...)
	return err
}

// pluginServicesCleanup allows for a change that has used up its own time.
func pluginServicesCleanup(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), pluginServicesCleanupTimeout)
}

func (a *Agent) setComposePluginServices(ctx context.Context, enabled bool) error {
	previous := a.composeProfiles()
	others := slices.DeleteFunc(slices.Clone(previous), func(name string) bool { return name == composePluginProfile })
	if !enabled {
		if err := a.removeComposePluginServices(ctx); err != nil {
			return err
		}
		return a.setComposeProfiles(others)
	}
	if err := a.setComposeProfiles(append(others, composePluginProfile)); err != nil {
		return err
	}
	_, err := a.compose(ctx, nil, append([]string{"up", "--detach", "--no-deps"}, composePluginServices...)...)
	if err == nil || slices.Contains(previous, composePluginProfile) {
		return err
	}
	// One of the two may be running.
	cleanup, cancel := pluginServicesCleanup(ctx)
	defer cancel()
	return errors.Join(err, a.removeComposePluginServices(cleanup), a.setComposeProfiles(others))
}

func (a *Agent) removeComposePluginServices(ctx context.Context) error {
	// Compose sees the services only while their profile is active.
	_, err := a.compose(ctx, []string{composeProfilesKey + "=" + composePluginProfile},
		append([]string{"rm", "--stop", "--force"}, composePluginServices...)...)
	return err
}

// composeProfiles lists the active profiles. An operator can have added their
// own for services in their own manifests.
func (a *Agent) composeProfiles() []string {
	value, _ := readEnvironmentValue(a.config.Deployment.ComposeEnvFile, composeProfilesKey)
	var profiles []string
	for _, name := range strings.Split(value, ",") {
		if name = strings.TrimSpace(name); name != "" {
			profiles = append(profiles, name)
		}
	}
	return profiles
}

func (a *Agent) setComposeProfiles(profiles []string) error {
	return a.setEnvironmentValue(composeProfilesKey, strings.Join(profiles, ","))
}

func (c Client) PluginServices(ctx context.Context) (PluginServices, error) {
	return c.requestPluginServices(ctx, http.MethodGet, nil)
}

func (c Client) SetPluginServices(ctx context.Context, enabled bool) (PluginServices, error) {
	body, err := json.Marshal(PluginServices{Enabled: enabled})
	if err != nil {
		return PluginServices{}, err
	}
	return c.requestPluginServices(ctx, http.MethodPut, body)
}

func (c Client) requestPluginServices(ctx context.Context, method string, requestBody []byte) (PluginServices, error) {
	statusCode, body, err := c.requestRaw(ctx, method, "/v1/plugin-services", requestBody)
	if err != nil {
		return PluginServices{}, err
	}
	var envelope pluginServicesEnvelope
	// An updater from before this setting answers with plain text.
	if err := json.Unmarshal(body, &envelope); err != nil {
		return PluginServices{}, fmt.Errorf("decode host updater response: %w", err)
	}
	if envelope.PluginServices == nil {
		return PluginServices{}, envelopeClientError(statusCode, envelope.Error)
	}
	return *envelope.PluginServices, nil
}
