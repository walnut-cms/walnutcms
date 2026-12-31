package systemupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/releaseversion"
)

// releaseService serves signed releases with the published file layout.
type releaseService struct {
	*httptest.Server
	files   map[string][]byte
	private ed25519.PrivateKey
	public  ed25519.PublicKey
}

func newReleaseService(t *testing.T) *releaseService {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	service := &releaseService{files: map[string][]byte{}, private: private, public: public}
	service.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, found := service.files[r.URL.Path]
		if !found {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(service.Close)
	return service
}

func (s *releaseService) publish(t *testing.T, version string, change func(*Manifest)) {
	t.Helper()
	manifest := validManifestVersion(s.URL, version)
	manifest.Artifacts["walnutcms_linux_"+runtime.GOARCH] = Artifact{
		Filename: "walnutcms_host.tar.gz", URL: s.URL + "/releases/" + version + "/walnutcms_host.tar.gz",
		Size: 10, SHA256: strings.Repeat("c", 64),
	}
	if change != nil {
		change(&manifest)
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	s.files["/releases/"+version+"/update.json"] = body
	s.files["/releases/"+version+"/update.json.sig"] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(s.private, body)))
}

func (s *releaseService) point(channel, version string) {
	s.files["/v1/"+channel+"/update.json"] = []byte(`{"version":"` + version + `"}`)
}

func (s *releaseService) agent(t *testing.T, version string) *Agent {
	t.Helper()
	return &Agent{
		config:  AgentConfig{CurrentVersion: version, StateDir: t.TempDir(), PublicKey: s.public},
		fetcher: ManifestFetcher{BaseURL: s.URL, PublicKey: s.public, AllowInsecure: true},
		status:  Status{Supported: true, CurrentVersion: version, Phase: PhaseIdle},
	}
}

func TestInstalledVersionSelectsReleaseChannel(t *testing.T) {
	service := newReleaseService(t)
	for _, version := range []string{"v1.0.0", "v1.1.0-beta.2"} {
		service.publish(t, version, func(manifest *Manifest) { manifest.Channel = releaseversion.Channel(version) })
	}
	service.point(releaseversion.ChannelStable, "v1.0.0")
	service.point(releaseversion.ChannelBeta, "v1.1.0-beta.2")

	for current, want := range map[string]struct {
		latest string
		update bool
	}{
		"v0.9.0":        {"v1.0.0", true},
		"v1.0.0":        {"v1.0.0", false},
		"v1.0.0-beta.4": {"v1.1.0-beta.2", true},
		"v1.1.0-beta.2": {"v1.1.0-beta.2", false},
	} {
		_, status, err := service.agent(t, current).check(context.Background())
		if err != nil {
			t.Fatalf("%s: %v", current, err)
		}
		if status.LatestVersion != want.latest || status.UpdateAvailable != want.update {
			t.Errorf("%s was offered %s (update %t), want %s (%t)", current, status.LatestVersion, status.UpdateAvailable, want.latest, want.update)
		}
	}

	// Once the stable release is out, the beta channel points at it and the
	// installation leaves the beta channel by installing it.
	service.publish(t, "v1.1.0", nil)
	service.point(releaseversion.ChannelBeta, "v1.1.0")
	service.point(releaseversion.ChannelStable, "v1.1.0")
	agent := service.agent(t, "v1.1.0-beta.2")
	if _, status, err := agent.check(context.Background()); err != nil || !status.UpdateAvailable || status.LatestVersion != "v1.1.0" {
		t.Fatalf("beta installation was not offered the stable release: %+v, %v", status, err)
	}
	agent.config.CurrentVersion = "v1.1.0"
	if agent.channel() != releaseversion.ChannelStable {
		t.Fatal("a stable installation still follows the beta channel")
	}
}

func TestReleaseChannelMustMatchVersion(t *testing.T) {
	service := newReleaseService(t)
	service.publish(t, "v1.0.0-beta.1", nil) // signed as a stable release
	service.point(releaseversion.ChannelBeta, "v1.0.0-beta.1")
	if _, err := service.agent(t, "v1.0.0-beta.1").fetcher.Fetch(context.Background(), releaseversion.ChannelBeta); err == nil || !strings.Contains(err.Error(), "channel") {
		t.Fatalf("mislabelled beta accepted: %v", err)
	}
	service.publish(t, "v1.0.0-beta.1", func(manifest *Manifest) { manifest.Channel = releaseversion.ChannelBeta })
	service.point(releaseversion.ChannelStable, "v1.0.0-beta.1")
	if _, err := service.agent(t, "v0.9.0").fetcher.Fetch(context.Background(), releaseversion.ChannelStable); err == nil {
		t.Fatal("the stable channel offered a beta")
	}
}

func TestBetaInstallationHonorsRevocationsFromBothChannels(t *testing.T) {
	service := newReleaseService(t)
	beta := func(manifest *Manifest) { manifest.Channel = releaseversion.ChannelBeta }
	service.publish(t, "v1.1.0-beta.1", beta)
	service.publish(t, "v1.1.0-beta.2", beta)
	service.point(releaseversion.ChannelBeta, "v1.1.0-beta.2")
	agent := service.agent(t, "v1.1.0-beta.2")
	target := Manifest{Version: "v1.1.0-beta.1"}

	if err := agent.checkReleasePolicy(context.Background(), target, "commit"); err != nil {
		t.Fatalf("beta blocked before the first stable release: %v", err)
	}
	service.publish(t, "v1.0.1", func(manifest *Manifest) {
		manifest.RevokedBuilds = []RevokedBuild{{Version: "v1.1.0-beta.1", Reason: "security"}}
	})
	service.point(releaseversion.ChannelStable, "v1.0.1")
	if err := agent.checkReleasePolicy(context.Background(), target, "commit"); err == nil || !strings.Contains(err.Error(), "release revoked") {
		t.Fatalf("revocation in a stable hotfix was ignored: %v", err)
	}
	// A missing signature is a broken release, not a missing stable channel.
	signature := service.files["/releases/v1.0.1/update.json.sig"]
	delete(service.files, "/releases/v1.0.1/update.json.sig")
	if err := service.agent(t, "v1.1.0-beta.2").checkReleasePolicy(context.Background(), target, "commit"); err == nil {
		t.Fatal("an unreadable stable policy was treated as unpublished")
	}
	service.files["/releases/v1.0.1/update.json.sig"] = signature
	// A stable installation cannot skip a missing stable policy.
	delete(service.files, "/v1/stable/update.json")
	if err := service.agent(t, "v1.0.0").checkReleasePolicy(context.Background(), target, "commit"); err == nil {
		t.Fatal("missing stable policy was accepted")
	}
}

func TestStableInstallationHonorsBetaRevocationsForBetaTargets(t *testing.T) {
	service := newReleaseService(t)
	service.publish(t, "v1.1.0", nil)
	service.point(releaseversion.ChannelStable, "v1.1.0")
	service.publish(t, "v1.2.0-beta.1", func(manifest *Manifest) {
		manifest.Channel = releaseversion.ChannelBeta
		manifest.RevokedBuilds = []RevokedBuild{{Version: "v1.1.0-beta.1", Reason: "security"}}
	})
	service.point(releaseversion.ChannelBeta, "v1.2.0-beta.1")
	err := service.agent(t, "v1.1.0").checkReleasePolicy(context.Background(), Manifest{Version: "v1.1.0-beta.1"}, "commit")
	if err == nil || !strings.Contains(err.Error(), "release revoked") {
		t.Fatalf("beta revocation was ignored: %v", err)
	}
}

func TestEarlierReleasesListsOnlyOlderVersions(t *testing.T) {
	service := newReleaseService(t)
	service.files["/v1/releases.json"] = []byte(`{"schema_version":1,"releases":[
		{"version":"v1.0.0","channel":"stable","published_at":"2027-01-02T00:00:00Z"},
		{"version":"v1.1.0","channel":"stable","published_at":"2027-02-02T00:00:00Z"},
		{"version":"v1.1.0-beta.1","channel":"beta","published_at":"2027-01-20T00:00:00Z"},
		{"version":"v1.2.0","channel":"stable","published_at":"2027-03-02T00:00:00Z"}]}`)
	response := httptest.NewRecorder()
	service.agent(t, "v1.1.0").Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/rollback/releases", nil))
	var index ReleaseIndex
	if err := json.Unmarshal(response.Body.Bytes(), &index); err != nil {
		t.Fatal(err)
	}
	var versions []string
	for _, release := range index.Releases {
		versions = append(versions, release.Version)
	}
	if want := []string{"v1.1.0-beta.1", "v1.0.0"}; !slices.Equal(versions, want) {
		t.Fatalf("versions = %v, want %v", versions, want)
	}
}

func TestAutomaticCheckReportsUpdatesWithoutDisturbingOperations(t *testing.T) {
	service := newReleaseService(t)
	service.publish(t, "v1.2.3", nil)
	service.point(releaseversion.ChannelStable, "v1.2.3")
	now := time.Now()

	agent := service.agent(t, "v1.0.0")
	agent.checkAutomatically(context.Background(), now)
	if status := agent.CurrentStatus(); !status.UpdateAvailable || status.LatestVersion != "v1.2.3" {
		t.Fatalf("automatic check did not report the update: %+v", status)
	}

	recent := now.Add(-time.Hour)
	for name, test := range map[string]struct {
		status  Status
		allowed bool
	}{
		"checked an hour ago": {Status{Supported: true, Phase: PhaseIdle, CheckedAt: &recent}, true},
		"update available":    {Status{Supported: true, Phase: PhaseAvailable, CheckedAt: &recent}, true},
		"just updated":        {Status{Supported: true, Phase: PhaseComplete, OperationID: "operation", CompletedAt: &recent}, true},
		"running operation":   {Status{Supported: true, Phase: PhaseStaging}, false},
		"restore review":      {Status{Supported: true, Phase: PhaseRestoreReview}, false},
		"resumable operation": {Status{Supported: true, Phase: PhaseFailed, OperationID: "operation"}, false},
		"failed check":        {Status{Supported: true, Phase: PhaseFailed}, true},
		"unsupported":         {Status{Phase: PhaseIdle}, false},
	} {
		if allowed := automaticCheckAllowed(test.status); allowed != test.allowed {
			t.Errorf("%s: allowed = %t, want %t", name, allowed, test.allowed)
		}
	}

	// An unreachable service must not surface as a failed update.
	service.Close()
	offline := service.agent(t, "v1.0.0")
	before := offline.CurrentStatus()
	offline.checkAutomatically(context.Background(), now)
	if offline.CurrentStatus() != before {
		t.Fatalf("failed automatic check changed the status: %+v", offline.CurrentStatus())
	}
}

func TestAutomaticCheckKeepsTheFinishedOperation(t *testing.T) {
	service := newReleaseService(t)
	service.publish(t, "v1.2.3", nil)
	service.point(releaseversion.ChannelStable, "v1.2.3")
	now := time.Now()

	for name, test := range map[string]struct {
		installed, action string
		completed         time.Duration
		phase             Phase
	}{
		"upgraded to the newest release": {"v1.2.3", "upgrade", time.Minute, PhaseComplete},
		"upgraded, newer release out":    {"v1.1.0", "upgrade", time.Minute, PhaseAvailable},
		"rolled back":                    {"v1.1.0", "rollback", time.Minute, PhaseComplete},
		"upgraded days ago":              {"v1.2.3", "upgrade", 48 * time.Hour, PhaseIdle},
		"rolled back days ago":           {"v1.1.0", "rollback", 48 * time.Hour, PhaseAvailable},
	} {
		completed := now.Add(-test.completed)
		agent := service.agent(t, test.installed)
		agent.status = Status{Supported: true, CurrentVersion: test.installed, Action: test.action, Phase: PhaseComplete,
			OperationID: "operation", JobID: "job", Message: "verified", RecoveryPointPath: "point", CompletedAt: &completed}
		before := agent.status
		agent.checkAutomatically(context.Background(), now)
		status := agent.CurrentStatus()
		if status.Phase != test.phase || status.LatestVersion != "v1.2.3" || status.CheckedAt == nil || status.UpdateAvailable != (test.installed != "v1.2.3") {
			t.Errorf("%s: unexpected status %+v", name, status)
		}
		if test.phase == PhaseComplete && status != withOperationResult(status, before) {
			t.Errorf("%s: the operation result was lost: %+v", name, status)
		}
	}
}

func TestFinishedOperationRequestsAnUpdateCheck(t *testing.T) {
	service := newReleaseService(t)
	service.publish(t, "v1.2.3", nil)
	service.point(releaseversion.ChannelStable, "v1.2.3")
	agent := service.agent(t, "v1.0.0")
	agent.checkRequested = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		agent.checkForUpdatesHourly(ctx)
	}()
	defer func() {
		cancel()
		<-stopped
	}()

	if err := agent.completeTransition(TransitionRecord{Plan: RollbackPlan{ID: "operation", Action: "upgrade", TargetVersion: "v1.2.3"}}, "job"); err != nil {
		t.Fatal(err)
	}
	// Well before the first scheduled check.
	for deadline := time.Now().Add(automaticCheckDelay / 2); agent.CurrentStatus().LatestVersion == ""; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the finished operation did not start a check")
		}
	}
	if status := agent.CurrentStatus(); status.Phase != PhaseComplete || status.OperationID != "operation" || status.LatestVersion != "v1.2.3" {
		t.Fatalf("unexpected status: %+v", status)
	}
}
