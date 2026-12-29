package systemupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/walnut-cms/walnutcms/internal/releaseversion"
)

var runtimeBuild = struct {
	sync.RWMutex
	version string
	commit  string
}{version: "dev", commit: "unknown"}

func SetApplicationVersion(version string) {
	runtimeBuild.Lock()
	defer runtimeBuild.Unlock()
	if strings.TrimSpace(version) == "" {
		version = "dev"
	}
	runtimeBuild.version = version
}

func ApplicationVersion() string {
	runtimeBuild.RLock()
	defer runtimeBuild.RUnlock()
	return runtimeBuild.version
}

func SetApplicationCommit(commit string) {
	runtimeBuild.Lock()
	defer runtimeBuild.Unlock()
	runtimeBuild.commit = commit
}

func ApplicationCommit() string {
	runtimeBuild.RLock()
	defer runtimeBuild.RUnlock()
	return runtimeBuild.commit
}

// WriteProbeIdentity adds the build identity headers the release controller
// checks after switching releases. Its probes connect directly over loopback.
// Requests relayed by a reverse proxy carry forwarding headers and never
// receive them, so public clients cannot fingerprint the exact build.
func WriteProbeIdentity(w http.ResponseWriter, r *http.Request, role string) {
	if !isDirectLoopbackRequest(r) {
		return
	}
	w.Header().Set("X-WalnutCMS-Version", ApplicationVersion())
	w.Header().Set("X-WalnutCMS-Commit", ApplicationCommit())
	w.Header().Set("X-WalnutCMS-Role", role)
}

func isDirectLoopbackRequest(r *http.Request) bool {
	for _, header := range []string{"Forwarded", "X-Forwarded-For", "X-Real-Ip"} {
		if r.Header.Get(header) != "" {
			return false
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func ApplicationClient() Client {
	return Client{
		Endpoint:       os.Getenv("WALNUTCMS_CONTROLLER_URL"),
		CAFile:         os.Getenv("WALNUTCMS_CONTROLLER_CA_FILE"),
		CertFile:       os.Getenv("WALNUTCMS_CONTROLLER_CERT_FILE"),
		KeyFile:        os.Getenv("WALNUTCMS_CONTROLLER_KEY_FILE"),
		SocketPath:     envValue("WALNUTCMS_UPDATE_SOCKET", DefaultSocketPath),
		CurrentVersion: ApplicationVersion(),
	}
}

// InstallationMode is how this server was set up: compose, native, kubernetes,
// or empty when nothing recorded it.
func InstallationMode() string {
	return envValue("WALNUTCMS_INSTALLATION_MODE", "")
}

type Client struct {
	Endpoint       string
	CAFile         string
	CertFile       string
	KeyFile        string
	SocketPath     string
	CurrentVersion string
	Timeout        time.Duration
}

type ClientError struct {
	Code    string
	Message string
}

func (e *ClientError) Error() string { return e.Message }

func (c Client) Status(ctx context.Context) (Status, error) {
	return c.request(ctx, http.MethodGet, "/v1/status", nil)
}

func (c Client) Check(ctx context.Context) (Status, error) {
	return c.request(ctx, http.MethodPost, "/v1/check", nil)
}

func (c Client) Apply(ctx context.Context, expectedVersion string) (Status, error) {
	expectedVersion = strings.TrimSpace(expectedVersion)
	if _, err := releaseversion.Parse(expectedVersion); err != nil {
		return Status{}, fmt.Errorf("invalid expected update version: %w", err)
	}
	body, err := json.Marshal(ApplyRequest{ExpectedVersion: expectedVersion})
	if err != nil {
		return Status{}, fmt.Errorf("encode update request: %w", err)
	}
	return c.request(ctx, http.MethodPost, "/v1/apply", body)
}

func (c Client) RollbackTargets(ctx context.Context) (RollbackTargets, error) {
	statusCode, body, err := c.requestRaw(ctx, http.MethodGet, "/v1/rollback/targets", nil)
	if err != nil {
		return RollbackTargets{}, err
	}
	var envelope rollbackTargetsEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return RollbackTargets{}, err
	}
	if statusCode < 200 || statusCode >= 300 {
		return RollbackTargets{}, envelopeClientError(statusCode, envelope.Error)
	}
	if envelope.Targets == nil {
		return RollbackTargets{}, errors.New("controller returned no rollback targets")
	}
	return *envelope.Targets, nil
}

func (c Client) EarlierReleases(ctx context.Context) (ReleaseIndex, error) {
	statusCode, body, err := c.requestRaw(ctx, http.MethodGet, "/v1/rollback/releases", nil)
	if err != nil {
		return ReleaseIndex{}, err
	}
	if statusCode != http.StatusOK {
		var envelope agentEnvelope
		_ = json.Unmarshal(body, &envelope)
		return ReleaseIndex{}, envelopeClientError(statusCode, envelope.Error)
	}
	var index ReleaseIndex
	err = json.Unmarshal(body, &index)
	return index, err
}

func (c Client) ApplyRollback(ctx context.Context, planID, digest, actorID string) (Status, error) {
	request, _ := json.Marshal(rollbackApplyRequest{PlanID: planID, Digest: digest, ActorID: actorID})
	return c.request(ctx, http.MethodPost, "/v1/rollback/apply", request)
}

func (c Client) UnavailableStatus(reason string) Status {
	mode := InstallationMode()
	switch mode {
	case "compose":
		reason = "The updater service cannot be reached. Run \"sudo bash install.sh repair\" on the server, or upgrade with \"sudo bash install.sh upgrade\"."
	case "kubernetes":
		reason = "Updating from the dashboard needs a separate release controller, which is not set up or cannot be reached. Without it, upgrade with your install method."
	}
	return Status{
		Supported:         false,
		UnsupportedReason: reason,
		InstallationMode:  mode,
		CurrentVersion:    c.CurrentVersion,
		Phase:             PhaseIdle,
	}
}

func (c Client) request(ctx context.Context, method, path string, requestBody []byte) (Status, error) {
	statusCode, body, err := c.requestRaw(ctx, method, path, requestBody)
	if err != nil {
		return Status{}, err
	}
	var envelope agentEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return Status{}, fmt.Errorf("decode host updater response: %w", err)
	}
	if statusCode < 200 || statusCode >= 300 {
		return Status{}, envelopeClientError(statusCode, envelope.Error)
	}
	if envelope.Status == nil {
		return Status{}, errors.New("host updater returned no status")
	}
	return *envelope.Status, nil
}

func envelopeClientError(statusCode int, detail *agentError) error {
	if detail != nil {
		return &ClientError{Code: detail.Code, Message: detail.Message}
	}
	return fmt.Errorf("host updater returned HTTP %d", statusCode)
}

func (c Client) requestRaw(ctx context.Context, method, path string, requestBody []byte) (int, []byte, error) {
	socketPath := strings.TrimSpace(c.SocketPath)
	if socketPath == "" {
		socketPath = DefaultSocketPath
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 65 * time.Second
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", socketPath)
		},
	}
	origin := "http://unix"
	if c.Endpoint != "" {
		var err error
		transport, origin, err = controllerTransport(c.Endpoint, c.CAFile, c.CertFile, c.KeyFile)
		if err != nil {
			return 0, nil, err
		}
	}
	defer transport.CloseIdleConnections()
	httpClient := &http.Client{Transport: transport, Timeout: timeout}
	req, err := http.NewRequestWithContext(ctx, method, origin+path, bytes.NewReader(requestBody))
	if err != nil {
		return 0, nil, err
	}
	if len(requestBody) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("connect to host updater: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxManifestBytes+1))
	if err != nil {
		return 0, nil, fmt.Errorf("read host updater response: %w", err)
	}
	if len(body) > MaxManifestBytes {
		return 0, nil, errors.New("host updater response is too large")
	}
	return resp.StatusCode, body, nil
}

func envValue(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
