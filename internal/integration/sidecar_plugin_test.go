package integration

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/handlers/admin"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

const testRunnerSecret = "test-plugin-runner-secret-0123456789abcdef"

func pluginRequest(t *testing.T, env *testsupport.TestEnv, method, path, token string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()

	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}

	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	rr := httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	testsupport.AssertOpenAPIResponse(t, req, rr)
	return rr
}

// testRunner is a fake plugin runner that drives the real runner API.
type testRunner struct {
	info    runnerproto.RunnerInfo
	reports map[string]runnerproto.RunReport
	// draining marks the syncs of a runner that is shutting down.
	draining bool
}

func newTestRunner(id string) *testRunner {
	return &testRunner{
		info: runnerproto.RunnerInfo{
			ID:        id,
			Name:      "test runner",
			Version:   "test",
			Platform:  pluginmanifest.CurrentPlatform(),
			Mode:      runnerproto.ModeContainer,
			Isolation: runnerproto.Isolation{FilesystemFence: true, LandlockABI: 6, NetworkFence: runnerproto.NetworkFenceDeployment, ProcessFence: true, SecretsFenced: true},
			MemoryMB:  512,
			MaxRuns:   4,
			Egress:    true,
			StartedAt: time.Now().UTC(),
		},
		reports: map[string]runnerproto.RunReport{},
	}
}

func (r *testRunner) request(t *testing.T, env *testsupport.TestEnv, method, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal runner body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testRunnerSecret)
	req.Header.Set(runnerproto.HeaderRunnerID, r.info.ID)
	rr := httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	testsupport.AssertOpenAPIResponse(t, req, rr)
	return rr
}

// sync reports the runner's runs and returns the CMS's orders. Reports of
// runs the CMS forgets are dropped, as a real runner does.
func (r *testRunner) sync(t *testing.T, env *testsupport.TestEnv) runnerproto.SyncResponse {
	t.Helper()
	runs := make([]runnerproto.RunReport, 0, len(r.reports))
	for _, report := range r.reports {
		runs = append(runs, report)
	}
	rr := r.request(t, env, http.MethodPost, runnerproto.SyncPath, runnerproto.SyncRequest{Runner: r.info, Runs: runs, Draining: r.draining})
	if rr.Code != http.StatusOK {
		t.Fatalf("runner sync: %d: %s", rr.Code, rr.Body.String())
	}
	var resp runnerproto.SyncResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode sync response: %v", err)
	}
	for _, runID := range resp.Forget {
		delete(r.reports, runID)
	}
	return resp
}

func (r *testRunner) running(runID string) {
	now := time.Now().UTC()
	r.reports[runID] = runnerproto.RunReport{RunID: runID, State: runnerproto.RunStateRunning, StartedAt: &now}
}

func (r *testRunner) exited(runID string, code int, message string) {
	now := time.Now().UTC()
	report := r.reports[runID]
	report.RunID = runID
	report.State = runnerproto.RunStateExited
	report.ExitedAt = &now
	report.ExitCode = &code
	report.Error = message
	report.LogTail = "last lines of plugin output\n"
	r.reports[runID] = report
}

func startFor(t *testing.T, resp runnerproto.SyncResponse, pluginID string) runnerproto.LaunchSpec {
	t.Helper()
	for _, spec := range resp.Start {
		if spec.PluginID == pluginID {
			return spec
		}
	}
	t.Fatalf("runner was not asked to start %s; starts=%+v", pluginID, resp.Start)
	return runnerproto.LaunchSpec{}
}

func hasStop(resp runnerproto.SyncResponse, runID string) bool {
	for _, stop := range resp.Stop {
		if stop.RunID == runID {
			return true
		}
	}
	return false
}

var pngBytes = testPNGBytes()

func testManifest(id, version string, lifecycle pluginmanifest.Lifecycle, permissions ...string) pluginmanifest.Manifest {
	manifest := pluginmanifest.Manifest{
		ID:          id,
		Name:        "Test " + id,
		Description: "Test sidecar",
		Publisher:   "Walnut tests",
		Version:     version,
		APIVersion:  pluginmanifest.APIVersion,
		Lifecycle:   lifecycle,
		Permissions: permissions,
		Entrypoints: map[string]string{pluginmanifest.CurrentPlatform(): "bin/plugin"},
		Args:        []string{"serve"},
	}
	if lifecycle == pluginmanifest.LifecycleJob {
		manifest.ImportJob = &pluginmanifest.ImportJobSpec{
			Kind:        "wordpress_import",
			Title:       "WordPress import",
			Description: "Import a WordPress export",
			File:        pluginmanifest.ImportFileSpec{Field: "wxr", Label: "WordPress export", Accept: []string{".xml"}},
			Options: []pluginmanifest.ImportOptionSpec{
				{Key: "include_pages", Type: "boolean", Label: "Include pages"},
				{Key: "author_map", Type: "text", Label: "Author map"},
				{Key: "default_author", Type: "text", Label: "Default author"},
				{Key: "media_base_url", Type: "url", Label: "Media base URL"},
			},
		}
	}
	return manifest
}

func sidecarPackage(t *testing.T, manifest pluginmanifest.Manifest) []byte {
	t.Helper()
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	entry, err := archive.Create("plugin.json")
	if err != nil {
		t.Fatalf("create manifest: %v", err)
	}
	_, _ = entry.Write(data)
	binary, err := archive.Create("bin/plugin")
	if err != nil {
		t.Fatalf("create entrypoint: %v", err)
	}
	_, _ = binary.Write([]byte("not executed by this test"))
	if err := archive.Close(); err != nil {
		t.Fatalf("close package: %v", err)
	}
	return buf.Bytes()
}

func installSidecar(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures, manifest pluginmanifest.Manifest) *httptest.ResponseRecorder {
	t.Helper()
	return env.MultipartRequest(t, http.MethodPost, "/api/admin/plugins/sidecars/install",
		"package", "plugin.cms-plugin.zip", "application/zip", sidecarPackage(t, manifest),
		map[string]string{"site_id": fixtures.Site.ID}, &fixtures.SuperAdmin)
}

func approveSidecar(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures, pluginID string, permissions []string, enable bool) *httptest.ResponseRecorder {
	t.Helper()
	if permissions == nil {
		permissions = []string{}
	}
	return env.Request(t, http.MethodPost, "/api/admin/plugins/"+pluginID+"/approve",
		map[string]interface{}{"permissions": permissions, "enable": enable}, &fixtures.SuperAdmin)
}

// registerSidecar installs, approves, and enables a service sidecar with
// import permissions, then lets a runner start it. It returns the run's
// token exactly as a real plugin process receives it.
func registerSidecar(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures) (pluginID, token string) {
	t.Helper()
	manifest := testManifest("sidecar.wp-migration", "1.0.0", pluginmanifest.LifecycleService,
		pluginmanifest.PermissionContentImport, pluginmanifest.PermissionMediaImport)
	if rr := installSidecar(t, env, fixtures, manifest); rr.Code != http.StatusCreated {
		t.Fatalf("install sidecar: %d: %s", rr.Code, rr.Body.String())
	}
	if rr := approveSidecar(t, env, fixtures, manifest.ID, manifest.Permissions, true); rr.Code != http.StatusOK {
		t.Fatalf("approve sidecar: %d: %s", rr.Code, rr.Body.String())
	}
	runner := newTestRunner("runner-register-0001")
	spec := startFor(t, runner.sync(t, env), manifest.ID)
	if !strings.HasPrefix(spec.Token, models.PluginTokenPrefix) {
		t.Fatalf("token prefix wrong: %q", spec.Token)
	}
	return manifest.ID, spec.Token
}

func TestSidecarInstallRequiresPermissionApproval(t *testing.T) {
	env, fixtures := setupSeed(t)
	manifest := testManifest("sidecar.test-managed", "1.0.0", pluginmanifest.LifecycleService, pluginmanifest.PermissionContentImport)

	install := installSidecar(t, env, fixtures, manifest)
	if install.Code != http.StatusCreated {
		t.Fatalf("install package: %d: %s", install.Code, install.Body.String())
	}
	var installed struct {
		Data struct {
			ID                   string `json:"id"`
			ApprovalState        string `json:"approval_state"`
			Enabled              bool   `json:"enabled"`
			PackageChecksum      string `json:"package_checksum"`
			RequestedPermissions []struct {
				ID   string `json:"id"`
				Risk string `json:"risk"`
			} `json:"requested_permissions"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, install, &installed)
	if installed.Data.ApprovalState != models.PluginApprovalPending || installed.Data.Enabled {
		t.Fatalf("new sidecar must wait for approval disabled, got %+v", installed.Data)
	}
	if len(installed.Data.RequestedPermissions) != 1 || installed.Data.RequestedPermissions[0].ID != pluginmanifest.PermissionContentImport {
		t.Fatalf("requested permissions = %+v", installed.Data.RequestedPermissions)
	}

	enable := env.Request(t, http.MethodPut, "/api/admin/plugins/"+manifest.ID, map[string]bool{"enabled": true}, &fixtures.SuperAdmin)
	if enable.Code != http.StatusConflict {
		t.Fatalf("enable before approval: %d: %s", enable.Code, enable.Body.String())
	}
	// A runner never starts an unapproved plugin.
	runner := newTestRunner("runner-approval-0001")
	if resp := runner.sync(t, env); len(resp.Start) != 0 {
		t.Fatalf("unapproved plugin was started: %+v", resp.Start)
	}
	// Approval must cover exactly the request.
	mismatch := approveSidecar(t, env, fixtures, manifest.ID, []string{pluginmanifest.PermissionContentImport, pluginmanifest.PermissionNetworkPublic}, true)
	if mismatch.Code != http.StatusConflict {
		t.Fatalf("mismatched approval: %d: %s", mismatch.Code, mismatch.Body.String())
	}
	if rr := env.Request(t, http.MethodPost, "/api/admin/plugins/"+manifest.ID+"/approve",
		map[string]interface{}{"permissions": manifest.Permissions}, &fixtures.Admin); rr.Code != http.StatusForbidden {
		t.Fatalf("admin approval: %d: %s", rr.Code, rr.Body.String())
	}
	approve := approveSidecar(t, env, fixtures, manifest.ID, manifest.Permissions, true)
	if approve.Code != http.StatusOK {
		t.Fatalf("approve: %d: %s", approve.Code, approve.Body.String())
	}

	spec := startFor(t, runner.sync(t, env), manifest.ID)
	if strings.Join(spec.Permissions, ",") != pluginmanifest.PermissionContentImport || spec.JobID != "" || spec.Deadline != nil {
		t.Fatalf("service launch = %+v", spec)
	}

	// The runner downloads the package it was assigned, and only that one.
	download := runner.request(t, env, http.MethodGet, runnerproto.PackagePath(spec.RunID), nil)
	if download.Code != http.StatusOK || download.Header().Get(runnerproto.HeaderPackageChecksum) != installed.Data.PackageChecksum {
		t.Fatalf("package download: %d checksum=%q", download.Code, download.Header().Get(runnerproto.HeaderPackageChecksum))
	}
	stranger := newTestRunner("runner-stranger-0001")
	if rr := stranger.request(t, env, http.MethodGet, runnerproto.PackagePath(spec.RunID), nil); rr.Code != http.StatusNotFound {
		t.Fatalf("foreign runner package download: %d", rr.Code)
	}

	// The run token only reaches what was granted.
	if rr := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/run", spec.Token, nil); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), spec.RunID) {
		t.Fatalf("run context: %d: %s", rr.Code, rr.Body.String())
	}
	if rr := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/egress/authorize", spec.Token, map[string]string{}); rr.Code != http.StatusForbidden {
		t.Fatalf("egress without network:public: %d: %s", rr.Code, rr.Body.String())
	}

	// Revoking stops the run and kills its token at once.
	revoke := env.Request(t, http.MethodPost, "/api/admin/plugins/"+manifest.ID+"/revoke", nil, &fixtures.SuperAdmin)
	if revoke.Code != http.StatusOK {
		t.Fatalf("revoke: %d: %s", revoke.Code, revoke.Body.String())
	}
	if rr := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/run", spec.Token, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("token after revoke: %d", rr.Code)
	}
	runner.running(spec.RunID)
	if resp := runner.sync(t, env); !hasStop(resp, spec.RunID) {
		t.Fatalf("revoked plugin's run was not stopped: %+v", resp.Stop)
	}
	runner.exited(spec.RunID, 143, "")
	runner.sync(t, env)
	var run models.PluginRun
	if err := env.DB.First(&run, "id = ?", spec.RunID).Error; err != nil {
		t.Fatalf("load run: %v", err)
	}
	if run.Status != models.PluginRunStatusStopped || run.LogTail == "" {
		t.Fatalf("revoked run = status %s log %q", run.Status, run.LogTail)
	}
}

func TestSidecarUpdateAskingForMorePermissionsNeedsApprovalAgain(t *testing.T) {
	env, fixtures := setupSeed(t)
	id := "sidecar.test-managed"
	base := testManifest(id, "1.0.0", pluginmanifest.LifecycleService, pluginmanifest.PermissionContentImport)
	if rr := installSidecar(t, env, fixtures, base); rr.Code != http.StatusCreated {
		t.Fatalf("install: %d: %s", rr.Code, rr.Body.String())
	}
	if rr := approveSidecar(t, env, fixtures, id, base.Permissions, true); rr.Code != http.StatusOK {
		t.Fatalf("approve: %d: %s", rr.Code, rr.Body.String())
	}
	if rr := installSidecar(t, env, fixtures, base); rr.Code != http.StatusConflict {
		t.Fatalf("same version should conflict: %d: %s", rr.Code, rr.Body.String())
	}

	runner := newTestRunner("runner-update-0001")
	first := startFor(t, runner.sync(t, env), id)
	runner.running(first.RunID)
	runner.sync(t, env)

	// Same permissions: approval carries over, the old run is replaced.
	same := base
	same.Version = "1.0.1"
	if rr := installSidecar(t, env, fixtures, same); rr.Code != http.StatusCreated {
		t.Fatalf("update: %d: %s", rr.Code, rr.Body.String())
	}
	var record models.Plugin
	env.DB.First(&record, "id = ?", id)
	if record.ApprovalState != models.PluginApprovalApproved || record.Version != "1.0.1" {
		t.Fatalf("update with same permissions: approval=%s version=%s", record.ApprovalState, record.Version)
	}
	if resp := runner.sync(t, env); !hasStop(resp, first.RunID) {
		t.Fatalf("old version run was not stopped: %+v", resp.Stop)
	}
	runner.exited(first.RunID, 143, "")
	second := startFor(t, runner.sync(t, env), id)
	if second.PluginVersion != "1.0.1" {
		t.Fatalf("new run version = %s", second.PluginVersion)
	}

	// A new permission: back to pending, nothing runs until approved.
	wider := base
	wider.Version = "1.1.0"
	wider.Permissions = []string{pluginmanifest.PermissionContentImport, pluginmanifest.PermissionNetworkPublic}
	if rr := installSidecar(t, env, fixtures, wider); rr.Code != http.StatusCreated {
		t.Fatalf("wider update: %d: %s", rr.Code, rr.Body.String())
	}
	env.DB.First(&record, "id = ?", id)
	if record.ApprovalState != models.PluginApprovalPending || record.Enabled {
		t.Fatalf("new permission must need approval with the plugin off, got approval=%s enabled=%v", record.ApprovalState, record.Enabled)
	}
	if rr := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/run", second.Token, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("token of a plugin awaiting approval: %d", rr.Code)
	}
	runner.running(second.RunID)
	resp := runner.sync(t, env)
	if !hasStop(resp, second.RunID) || len(resp.Start) != 0 {
		t.Fatalf("pending plugin must stop and not restart: stops=%+v starts=%+v", resp.Stop, resp.Start)
	}
	runner.exited(second.RunID, 143, "")
	runner.sync(t, env)

	// Approving without "enable" grants the permissions but starts nothing.
	if rr := approveSidecar(t, env, fixtures, id, wider.Permissions, false); rr.Code != http.StatusOK {
		t.Fatalf("approve wider: %d: %s", rr.Code, rr.Body.String())
	}
	if resp := runner.sync(t, env); len(resp.Start) != 0 {
		t.Fatalf("plugin approved without enable was started: %+v", resp.Start)
	}
	if rr := env.Request(t, http.MethodPut, "/api/admin/plugins/"+id, map[string]bool{"enabled": true}, &fixtures.SuperAdmin); rr.Code != http.StatusOK {
		t.Fatalf("enable: %d: %s", rr.Code, rr.Body.String())
	}
	third := startFor(t, runner.sync(t, env), id)
	if rr := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/egress/authorize", third.Token, map[string]string{}); rr.Code != http.StatusOK {
		t.Fatalf("egress with network:public: %d: %s", rr.Code, rr.Body.String())
	}

	// A runner without an egress proxy never gets a network plugin.
	runner.running(third.RunID)
	runner.exited(third.RunID, 1, "crashed")
	runner.sync(t, env)
	env.DB.Model(&models.Plugin{}).Where("id = ?", id).Update("next_retry_at", nil)
	offline := newTestRunner("runner-noegress-01")
	offline.info.Egress = false
	if resp := offline.sync(t, env); len(resp.Start) != 0 {
		t.Fatalf("network plugin assigned to a runner without egress: %+v", resp.Start)
	}
}

func TestSidecarConcurrentInstallsKeepNewestPackage(t *testing.T) {
	env, fixtures := setupSeed(t)
	id := "sidecar.test-managed"
	packageDir := t.TempDir()
	paths := map[string]string{}
	for _, version := range []string{"1.0.2", "1.0.3"} {
		path := filepath.Join(packageDir, version+".zip")
		if err := os.WriteFile(path, sidecarPackage(t, testManifest(id, version, pluginmanifest.LifecycleService)), 0o600); err != nil {
			t.Fatalf("write package %s: %v", version, err)
		}
		paths[version] = path
	}
	type result struct {
		version string
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, version := range []string{"1.0.2", "1.0.3"} {
		version := version
		go func() {
			<-start
			_, err := plugins.Get().InstallSidecarPackage(context.Background(), plugins.InstallSidecarPackageInput{
				PackagePath: paths[version],
				SiteID:      fixtures.Site.ID,
			})
			results <- result{version: version, err: err}
		}()
	}
	close(start)
	for range 2 {
		r := <-results
		if r.version == "1.0.3" && r.err != nil {
			t.Fatalf("newest concurrent package failed: %v", r.err)
		}
		if r.version == "1.0.2" && r.err != nil && !errors.Is(r.err, plugins.ErrVersionNotNewer) {
			t.Fatalf("older concurrent package failed unexpectedly: %v", r.err)
		}
	}
	var record models.Plugin
	if err := env.DB.First(&record, "id = ?", id).Error; err != nil {
		t.Fatalf("load plugin: %v", err)
	}
	if record.Version != "1.0.3" || filepath.Base(record.PackagePath) != record.PackageChecksum+".cms-plugin.zip" {
		t.Fatalf("package publication diverged: version=%s path=%s", record.Version, record.PackagePath)
	}
	if _, err := os.Stat(record.PackagePath); err != nil {
		t.Fatalf("current package missing: %v", err)
	}
	if err := plugins.Get().PruneSupersededPackages(context.Background()); err != nil {
		t.Fatalf("prune: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(record.PackagePath))
	if err != nil || len(entries) != 1 {
		t.Fatalf("superseded packages not pruned: %d entries, err=%v", len(entries), err)
	}
}

func TestSidecarRunTokenAuthAndHeartbeat(t *testing.T) {
	env, fixtures := setupSeed(t)
	pluginID, token := registerSidecar(t, env, fixtures)

	list := env.Request(t, http.MethodGet, "/api/admin/plugins", nil, &fixtures.SuperAdmin)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), pluginID) {
		t.Fatalf("plugins list: %d: %s", list.Code, list.Body.String())
	}

	if rr := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/heartbeat", "", map[string]string{}); rr.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d", rr.Code)
	}
	if rr := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/heartbeat", "cmsp_deadbeef", map[string]string{}); rr.Code != http.StatusUnauthorized {
		t.Errorf("bad token: %d", rr.Code)
	}
	wrongSite := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/site-2/import/terms:batch", token, map[string]interface{}{
		"source": "wordpress", "taxonomy": "categories",
		"terms": []map[string]string{{"external_id": "category:1", "name": "A"}},
	})
	if wrongSite.Code != http.StatusForbidden {
		t.Errorf("wrong site: %d: %s", wrongSite.Code, wrongSite.Body.String())
	}
	limits := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/site-1/limits", token, nil)
	if limits.Code != http.StatusOK {
		t.Fatalf("plugin limits: %d: %s", limits.Code, limits.Body.String())
	}
	assertOpenAPIResponseSchema(t, "PluginLimits", limits.Body.Bytes())

	hb := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/heartbeat", token, map[string]interface{}{
		"progress": map[string]interface{}{"phase": "terms", "done": 10, "total": 50},
		"message":  "Importing terms",
	})
	if hb.Code != http.StatusOK {
		t.Fatalf("heartbeat: %d: %s", hb.Code, hb.Body.String())
	}
	var plugin models.Plugin
	if err := env.DB.First(&plugin, "id = ?", pluginID).Error; err != nil {
		t.Fatalf("load plugin: %v", err)
	}
	if plugin.LastHeartbeatAt == nil || plugin.StatusPayload["phase"] != "terms" || plugin.StatusPayload["message"] != "Importing terms" {
		t.Errorf("status after heartbeat: hb=%v payload=%v", plugin.LastHeartbeatAt, plugin.StatusPayload)
	}

	req := httptest.NewRequest(http.MethodPost, runnerproto.SyncPath, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer wrong-secret-wrong-secret-wrong-secret")
	req.Header.Set(runnerproto.HeaderRunnerID, "runner-intruder-01")
	rr := httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("runner sync with wrong secret: %d", rr.Code)
	}

	status := env.Request(t, http.MethodGet, "/api/admin/plugins/runner", nil, &fixtures.SuperAdmin)
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), "runner-register-0001") {
		t.Fatalf("runner status: %d: %s", status.Code, status.Body.String())
	}
}

func TestSidecarRunLeaseExpiryRevokesToken(t *testing.T) {
	env, fixtures := setupSeed(t)
	pluginID, token := registerSidecar(t, env, fixtures)

	// The runner vanishes: its lease lapses. The token stops working at
	// once, even before a sweep records the run as lost (the worker that
	// runs the sweep may itself be down).
	env.DB.Model(&models.PluginRun{}).Where("plugin_id = ?", pluginID).
		Update("lease_expires_at", time.Now().Add(-time.Minute))
	if rr := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/run", token, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("token of a run whose lease lapsed: %d", rr.Code)
	}
	if err := plugins.Get().SweepRuns(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	var run models.PluginRun
	env.DB.Where("plugin_id = ?", pluginID).First(&run)
	if run.Status != models.PluginRunStatusLost {
		t.Fatalf("run after lease expiry = %s", run.Status)
	}
	if rr := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/run", token, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("token of a lost run: %d", rr.Code)
	}
	var plugin models.Plugin
	env.DB.First(&plugin, "id = ?", pluginID)
	if plugin.RuntimeState != string(models.PluginRuntimeStateFailed) || plugin.NextRetryAt == nil {
		t.Fatalf("lost service run must back off: state=%s retry=%v", plugin.RuntimeState, plugin.NextRetryAt)
	}
	// Backoff: a fresh runner does not restart it immediately.
	if resp := newTestRunner("runner-after-loss-1").sync(t, env); len(resp.Start) != 0 {
		t.Fatalf("crashed service restarted without backoff: %+v", resp.Start)
	}
}

func TestBrokenSidecarManifestIsIsolated(t *testing.T) {
	env, fixtures := setupSeed(t)
	pluginID, _ := registerSidecar(t, env, fixtures)
	env.DB.Model(&models.PluginRun{}).Where("plugin_id = ?", pluginID).
		Update("status", models.PluginRunStatusStopped)
	env.DB.Model(&models.Plugin{}).Where("id = ?", pluginID).
		Update("manifest", models.JSONMap{"id": pluginID, "lifecycle": "forever"})

	resp := newTestRunner("runner-broken-0001").sync(t, env)
	if len(resp.Start) != 0 {
		t.Fatalf("broken manifest started: %+v", resp.Start)
	}
	var plugin models.Plugin
	env.DB.First(&plugin, "id = ?", pluginID)
	if plugin.RuntimeState != string(models.PluginRuntimeStateFailed) || plugin.LastError == nil || !strings.Contains(*plugin.LastError, "manifest") {
		t.Fatalf("broken manifest state=%s error=%v", plugin.RuntimeState, plugin.LastError)
	}
	core := env.Request(t, http.MethodGet, "/api/admin/sites", nil, &fixtures.Admin)
	if core.Code != http.StatusOK {
		t.Fatalf("core API affected by broken plugin: %d", core.Code)
	}
}

func TestSidecarImportJobFlow(t *testing.T) {
	env, fixtures := setupSeed(t)
	manifest := testManifest("sidecar.wp-migration", "1.0.0", pluginmanifest.LifecycleJob, pluginmanifest.PermissionContentImport)
	pluginID := manifest.ID
	if rr := installSidecar(t, env, fixtures, manifest); rr.Code != http.StatusCreated {
		t.Fatalf("install: %d: %s", rr.Code, rr.Body.String())
	}

	wxr := []byte(`<rss><channel><title>Export</title></channel></rss>`)
	createJob := func() *httptest.ResponseRecorder {
		return env.MultipartRequest(t, http.MethodPost, "/api/admin/plugins/"+pluginID+"/jobs",
			"wxr", "export.xml", "text/xml", wxr,
			map[string]string{
				"include_pages":  "true",
				"author_map":     "jdoe=jane@example.com",
				"default_author": "editor@example.com",
				"media_base_url": "https://oldsite.example.com",
			}, &fixtures.SuperAdmin)
	}
	if rr := createJob(); rr.Code != http.StatusConflict {
		t.Fatalf("job before approval: %d: %s", rr.Code, rr.Body.String())
	}
	if rr := approveSidecar(t, env, fixtures, pluginID, manifest.Permissions, true); rr.Code != http.StatusOK {
		t.Fatalf("approve: %d: %s", rr.Code, rr.Body.String())
	}

	// A job plugin with no work is not started.
	runner := newTestRunner("runner-jobs-00001")
	if resp := runner.sync(t, env); len(resp.Start) != 0 {
		t.Fatalf("idle job plugin started: %+v", resp.Start)
	}

	created := createJob()
	if created.Code != http.StatusCreated {
		t.Fatalf("create job: %d: %s", created.Code, created.Body.String())
	}
	var createdJob struct {
		Data struct {
			ID      string                 `json:"id"`
			Status  string                 `json:"status"`
			Kind    string                 `json:"kind"`
			Payload map[string]interface{} `json:"payload"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, created, &createdJob)
	if createdJob.Data.Status != "pending" || createdJob.Data.Kind != "wordpress_import" {
		t.Fatalf("created job = %+v", createdJob.Data)
	}
	if createdJob.Data.Payload["include_pages"] != true || createdJob.Data.Payload["default_author"] != "editor@example.com" {
		t.Fatalf("job payload = %v", createdJob.Data.Payload)
	}
	jobID := createdJob.Data.ID
	if rr := createJob(); rr.Code != http.StatusConflict {
		t.Fatalf("second job should conflict, got %d: %s", rr.Code, rr.Body.String())
	}

	// The job gets a run of its own, bounded by the manifest timeout.
	spec := startFor(t, runner.sync(t, env), pluginID)
	if spec.JobID != jobID || spec.Deadline == nil {
		t.Fatalf("job launch = %+v", spec)
	}
	token := spec.Token
	runner.running(spec.RunID)
	runner.sync(t, env)

	runContext := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/run", token, nil)
	if runContext.Code != http.StatusOK || !strings.Contains(runContext.Body.String(), jobID) {
		t.Fatalf("run context: %d: %s", runContext.Code, runContext.Body.String())
	}
	file := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/jobs/"+jobID+"/file", token, nil)
	if file.Code != http.StatusOK || file.Body.String() != string(wxr) {
		t.Fatalf("job file: %d: %q", file.Code, file.Body.String())
	}
	// Media import was not granted.
	if rr := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/site-1/import/assets", token, map[string]string{}); rr.Code != http.StatusForbidden {
		t.Fatalf("ungranted media import: %d: %s", rr.Code, rr.Body.String())
	}

	claim := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/jobs/"+jobID+"/status", token, map[string]string{"status": "running"})
	if claim.Code != http.StatusOK {
		t.Fatalf("claim job: %d: %s", claim.Code, claim.Body.String())
	}
	if rr := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/jobs/"+jobID+"/status", token, map[string]string{"status": "running"}); rr.Code != http.StatusConflict {
		t.Fatalf("double claim should conflict, got %d: %s", rr.Code, rr.Body.String())
	}
	done := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/jobs/"+jobID+"/status", token, map[string]string{
		"status": "completed", "message": "Import finished: 12 done, 0 with warnings, 0 failed",
	})
	if done.Code != http.StatusOK {
		t.Fatalf("complete job: %d: %s", done.Code, done.Body.String())
	}
	var jobRecord models.PluginJob
	env.DB.First(&jobRecord, "id = ?", jobID)
	if jobRecord.Status != "completed" || jobRecord.FilePath != "" || jobRecord.FinishedAt == nil {
		t.Fatalf("completed job = status=%s file_path=%q finished=%v", jobRecord.Status, jobRecord.FilePath, jobRecord.FinishedAt)
	}
	// A plugin that lost the response retries the report; the job already
	// ended that way, so the retry succeeds. A different ending conflicts.
	if rr := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/jobs/"+jobID+"/status", token, map[string]string{"status": "completed"}); rr.Code != http.StatusOK {
		t.Fatalf("repeated completion: %d: %s", rr.Code, rr.Body.String())
	}
	if rr := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/jobs/"+jobID+"/status", token, map[string]string{"status": "failed"}); rr.Code != http.StatusConflict {
		t.Fatalf("failing a completed job should conflict, got %d: %s", rr.Code, rr.Body.String())
	}

	// The process exits; the run succeeds and its token dies.
	runner.exited(spec.RunID, 0, "")
	runner.sync(t, env)
	var run models.PluginRun
	env.DB.First(&run, "id = ?", spec.RunID)
	if run.Status != models.PluginRunStatusSucceeded {
		t.Fatalf("run status = %s (%s)", run.Status, run.Error)
	}
	if rr := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/run", token, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("token after run end: %d", rr.Code)
	}
	runs := env.Request(t, http.MethodGet, "/api/admin/plugins/"+pluginID+"/runs", nil, &fixtures.SuperAdmin)
	if runs.Code != http.StatusOK || !strings.Contains(runs.Body.String(), spec.RunID) {
		t.Fatalf("runs list: %d: %s", runs.Code, runs.Body.String())
	}
	list := env.Request(t, http.MethodGet, "/api/admin/plugins/"+pluginID+"/jobs", nil, &fixtures.SuperAdmin)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "Import finished") {
		t.Fatalf("job list: %d: %s", list.Code, list.Body.String())
	}

	// A job whose plugin exits without finishing it fails with the reason.
	second := createJob()
	if second.Code != http.StatusCreated {
		t.Fatalf("create second job: %d: %s", second.Code, second.Body.String())
	}
	var secondJob struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, second, &secondJob)
	secondSpec := startFor(t, runner.sync(t, env), pluginID)
	if rr := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/jobs/"+jobID+"/file", secondSpec.Token, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("job run reached another job: %d", rr.Code)
	}
	runner.running(secondSpec.RunID)
	runner.sync(t, env)
	pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/jobs/"+secondJob.Data.ID+"/status", secondSpec.Token, map[string]string{"status": "running"})
	runner.exited(secondSpec.RunID, 2, "")
	runner.sync(t, env)
	var abandoned models.PluginJob
	env.DB.First(&abandoned, "id = ?", secondJob.Data.ID)
	if abandoned.Status != "failed" || !strings.Contains(abandoned.Message, "exited with code 2") {
		t.Fatalf("abandoned job = %s %q", abandoned.Status, abandoned.Message)
	}

	third := createJob()
	var thirdJob struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, third, &thirdJob)
	thirdSpec := startFor(t, runner.sync(t, env), pluginID)
	runner.running(thirdSpec.RunID)
	runner.sync(t, env)
	cancel := env.Request(t, http.MethodDelete, "/api/admin/plugins/"+pluginID+"/jobs/"+thirdJob.Data.ID, nil, &fixtures.SuperAdmin)
	if cancel.Code != http.StatusOK {
		t.Fatalf("cancel job: %d: %s", cancel.Code, cancel.Body.String())
	}
	if rr := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/run", thirdSpec.Token, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("token after cancel: %d", rr.Code)
	}
	if resp := runner.sync(t, env); !hasStop(resp, thirdSpec.RunID) {
		t.Fatalf("canceled job's run not stopped: %+v", resp.Stop)
	}
}

func TestSidecarJobRunLostBeforeClaimIsRetried(t *testing.T) {
	env, fixtures := setupSeed(t)
	manifest := testManifest("sidecar.wp-migration", "1.0.0", pluginmanifest.LifecycleJob, pluginmanifest.PermissionContentImport)
	if rr := installSidecar(t, env, fixtures, manifest); rr.Code != http.StatusCreated {
		t.Fatalf("install: %d: %s", rr.Code, rr.Body.String())
	}
	if rr := approveSidecar(t, env, fixtures, manifest.ID, manifest.Permissions, true); rr.Code != http.StatusOK {
		t.Fatalf("approve: %d: %s", rr.Code, rr.Body.String())
	}
	created := env.MultipartRequest(t, http.MethodPost, "/api/admin/plugins/"+manifest.ID+"/jobs",
		"wxr", "export.xml", "text/xml", []byte("<rss/>"), nil, &fixtures.SuperAdmin)
	if created.Code != http.StatusCreated {
		t.Fatalf("create job: %d: %s", created.Code, created.Body.String())
	}
	for attempt := 1; attempt <= models.PluginJobMaxAttempts; attempt++ {
		spec := startFor(t, newTestRunner("runner-lost-000"+string(rune('0'+attempt))).sync(t, env), manifest.ID)
		env.DB.Model(&models.PluginRun{}).Where("id = ?", spec.RunID).Update("lease_expires_at", time.Now().Add(-time.Minute))
		if err := plugins.Get().SweepRuns(context.Background()); err != nil {
			t.Fatalf("sweep: %v", err)
		}
	}
	var job models.PluginJob
	env.DB.Where("plugin_id = ?", manifest.ID).First(&job)
	if job.Status != "failed" || job.Attempts != models.PluginJobMaxAttempts {
		t.Fatalf("job after exhausted attempts = %s attempts=%d", job.Status, job.Attempts)
	}
}

// A runner that is shutting down gets no new work, and work it was handed
// but never started goes back to the queue at once instead of waiting for
// the lease to lapse.
func TestSidecarDrainingRunnerGetsNoWork(t *testing.T) {
	env, fixtures := setupSeed(t)
	manifest := testManifest("sidecar.wp-migration", "1.0.0", pluginmanifest.LifecycleJob, pluginmanifest.PermissionContentImport)
	if rr := installSidecar(t, env, fixtures, manifest); rr.Code != http.StatusCreated {
		t.Fatalf("install: %d: %s", rr.Code, rr.Body.String())
	}
	if rr := approveSidecar(t, env, fixtures, manifest.ID, manifest.Permissions, true); rr.Code != http.StatusOK {
		t.Fatalf("approve: %d: %s", rr.Code, rr.Body.String())
	}
	created := env.MultipartRequest(t, http.MethodPost, "/api/admin/plugins/"+manifest.ID+"/jobs",
		"wxr", "export.xml", "text/xml", []byte("<rss/>"), nil, &fixtures.SuperAdmin)
	if created.Code != http.StatusCreated {
		t.Fatalf("create job: %d: %s", created.Code, created.Body.String())
	}

	leaving := newTestRunner("runner-draining-01")
	leaving.draining = true
	if resp := leaving.sync(t, env); len(resp.Start) != 0 {
		t.Fatalf("draining runner was assigned work: %+v", resp.Start)
	}
	var job models.PluginJob
	env.DB.Where("plugin_id = ?", manifest.ID).First(&job)
	if job.Status != "pending" || job.Attempts != 0 {
		t.Fatalf("job after draining sync = %s attempts=%d", job.Status, job.Attempts)
	}
	status := env.Request(t, http.MethodGet, "/api/admin/plugins/runner", nil, &fixtures.SuperAdmin)
	if status.Code != http.StatusOK || strings.Contains(status.Body.String(), leaving.info.ID) {
		t.Fatalf("draining runner still listed as online: %d: %s", status.Code, status.Body.String())
	}

	// A runner is assigned the job, then shuts down before it starts it.
	first := newTestRunner("runner-draining-02")
	spec := startFor(t, first.sync(t, env), manifest.ID)
	first.draining = true
	first.sync(t, env)
	var run models.PluginRun
	env.DB.First(&run, "id = ?", spec.RunID)
	if run.Status != models.PluginRunStatusLost {
		t.Fatalf("unstarted run of a departed runner = %s", run.Status)
	}
	next := startFor(t, newTestRunner("runner-draining-03").sync(t, env), manifest.ID)
	if next.JobID != spec.JobID {
		t.Fatalf("job was not handed to the next runner: %+v", next)
	}
}

// A service plugin's run takes jobs by claiming them. The claim binds the job
// to that run: canceling the job stops the run, and a run that dies fails the
// job it claimed.
func TestSidecarServiceJobBelongsToClaimingRun(t *testing.T) {
	env, fixtures := setupSeed(t)
	manifest := testManifest("sidecar.wp-service", "1.0.0", pluginmanifest.LifecycleService, pluginmanifest.PermissionContentImport)
	manifest.ImportJob = testManifest(manifest.ID, manifest.Version, pluginmanifest.LifecycleJob).ImportJob
	if rr := installSidecar(t, env, fixtures, manifest); rr.Code != http.StatusCreated {
		t.Fatalf("install: %d: %s", rr.Code, rr.Body.String())
	}
	if rr := approveSidecar(t, env, fixtures, manifest.ID, manifest.Permissions, true); rr.Code != http.StatusOK {
		t.Fatalf("approve: %d: %s", rr.Code, rr.Body.String())
	}
	createJob := func() string {
		t.Helper()
		rr := env.MultipartRequest(t, http.MethodPost, "/api/admin/plugins/"+manifest.ID+"/jobs",
			"wxr", "export.xml", "text/xml", []byte("<rss/>"), nil, &fixtures.SuperAdmin)
		if rr.Code != http.StatusCreated {
			t.Fatalf("create job: %d: %s", rr.Code, rr.Body.String())
		}
		var created struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		testsupport.DecodeJSON(t, rr, &created)
		return created.Data.ID
	}
	claim := func(jobID, token string) {
		t.Helper()
		rr := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/jobs/"+jobID+"/status", token, map[string]string{"status": "running"})
		if rr.Code != http.StatusOK {
			t.Fatalf("claim job: %d: %s", rr.Code, rr.Body.String())
		}
	}
	loadJob := func(jobID string) models.PluginJob {
		t.Helper()
		var job models.PluginJob
		if err := env.DB.First(&job, "id = ?", jobID).Error; err != nil {
			t.Fatalf("load job: %v", err)
		}
		return job
	}

	runner := newTestRunner("runner-service-jobs-1")
	first := startFor(t, runner.sync(t, env), manifest.ID)
	runner.running(first.RunID)
	runner.sync(t, env)

	firstJob := createJob()
	claim(firstJob, first.Token)
	if job := loadJob(firstJob); job.RunID == nil || *job.RunID != first.RunID {
		t.Fatalf("claimed job run_id = %v, want %s", job.RunID, first.RunID)
	}

	// Canceling the claimed job stops the service run that holds it.
	if rr := env.Request(t, http.MethodDelete, "/api/admin/plugins/"+manifest.ID+"/jobs/"+firstJob, nil, &fixtures.SuperAdmin); rr.Code != http.StatusOK {
		t.Fatalf("cancel job: %d: %s", rr.Code, rr.Body.String())
	}
	if rr := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/run", first.Token, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("claiming run's token after cancel: %d", rr.Code)
	}
	if resp := runner.sync(t, env); !hasStop(resp, first.RunID) {
		t.Fatalf("claiming run not stopped on cancel: %+v", resp.Stop)
	}
	runner.exited(first.RunID, 0, "")
	runner.sync(t, env)
	if job := loadJob(firstJob); job.Status != string(models.PluginJobStatusCanceled) {
		t.Fatalf("canceled job after its run stopped = %s", job.Status)
	}

	// The service starts again fresh and claims the next job; when it
	// crashes, the job it claimed fails with the reason.
	second := startFor(t, runner.sync(t, env), manifest.ID)
	runner.running(second.RunID)
	runner.sync(t, env)
	secondJob := createJob()
	claim(secondJob, second.Token)
	runner.exited(second.RunID, 3, "")
	runner.sync(t, env)
	job := loadJob(secondJob)
	if job.Status != string(models.PluginJobStatusFailed) || !strings.Contains(job.Message, "exited with code 3") {
		t.Fatalf("job of a crashed service run = %s %q", job.Status, job.Message)
	}
}

func installJobSidecar(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures, manifest pluginmanifest.Manifest) string {
	t.Helper()
	if rr := installSidecar(t, env, fixtures, manifest); rr.Code != http.StatusCreated {
		t.Fatalf("install: %d: %s", rr.Code, rr.Body.String())
	}
	if rr := approveSidecar(t, env, fixtures, manifest.ID, manifest.Permissions, true); rr.Code != http.StatusOK {
		t.Fatalf("approve: %d: %s", rr.Code, rr.Body.String())
	}
	return queueImportJob(t, env, fixtures, manifest.ID)
}

func queueImportJob(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures, pluginID string) string {
	t.Helper()
	created := env.MultipartRequest(t, http.MethodPost, "/api/admin/plugins/"+pluginID+"/jobs",
		"wxr", "export.xml", "text/xml", []byte("<rss/>"), nil, &fixtures.SuperAdmin)
	if created.Code != http.StatusCreated {
		t.Fatalf("create job: %d: %s", created.Code, created.Body.String())
	}
	var job struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, created, &job)
	return job.Data.ID
}

// A run the runner stops on its own (it is shutting down) is not the
// plugin's failure: the run ends as stopped and the job it never claimed is
// handed to the next run.
func TestSidecarRunnerStopRequeuesUnclaimedJob(t *testing.T) {
	env, fixtures := setupSeed(t)
	manifest := testManifest("sidecar.wp-migration", "1.0.0", pluginmanifest.LifecycleJob, pluginmanifest.PermissionContentImport)
	jobID := installJobSidecar(t, env, fixtures, manifest)

	runner := newTestRunner("runner-shutdown-0001")
	spec := startFor(t, runner.sync(t, env), manifest.ID)
	runner.running(spec.RunID)
	runner.sync(t, env)
	runner.exited(spec.RunID, 143, "")
	report := runner.reports[spec.RunID]
	report.StopReason = "plugin runner is shutting down"
	runner.reports[spec.RunID] = report
	runner.draining = true
	runner.sync(t, env)

	var run models.PluginRun
	env.DB.First(&run, "id = ?", spec.RunID)
	if run.Status != models.PluginRunStatusStopped || !strings.Contains(run.Error, "shutting down") {
		t.Fatalf("run stopped by its runner = %s %q", run.Status, run.Error)
	}
	var job models.PluginJob
	env.DB.First(&job, "id = ?", jobID)
	if job.Status != string(models.PluginJobStatusPending) {
		t.Fatalf("unclaimed job after a runner stop = %s %q", job.Status, job.Message)
	}
	next := startFor(t, newTestRunner("runner-shutdown-0002").sync(t, env), manifest.ID)
	if next.JobID != jobID {
		t.Fatalf("job was not handed to the next run: %+v", next)
	}
}

// Updating a plugin stops its run; a job that run never claimed runs on the
// new version instead of failing.
func TestSidecarUpdateKeepsUnclaimedJobQueued(t *testing.T) {
	env, fixtures := setupSeed(t)
	manifest := testManifest("sidecar.wp-migration", "1.0.0", pluginmanifest.LifecycleJob, pluginmanifest.PermissionContentImport)
	jobID := installJobSidecar(t, env, fixtures, manifest)

	runner := newTestRunner("runner-update-job-01")
	spec := startFor(t, runner.sync(t, env), manifest.ID)
	runner.running(spec.RunID)
	runner.sync(t, env)

	update := manifest
	update.Version = "1.0.1"
	if rr := installSidecar(t, env, fixtures, update); rr.Code != http.StatusCreated {
		t.Fatalf("update: %d: %s", rr.Code, rr.Body.String())
	}
	if resp := runner.sync(t, env); !hasStop(resp, spec.RunID) {
		t.Fatalf("old version run was not stopped: %+v", resp.Stop)
	}
	runner.exited(spec.RunID, 143, "")
	next := startFor(t, runner.sync(t, env), manifest.ID)
	if next.JobID != jobID || next.PluginVersion != "1.0.1" {
		t.Fatalf("queued job did not move to the new version: %+v", next)
	}
}

// A run the CMS no longer owns but the runner still reports alive holds its
// slot: the CMS does not assign work the runner would refuse as full.
func TestSidecarLingeringRunCountsAgainstCapacity(t *testing.T) {
	env, fixtures := setupSeed(t)
	manifest := testManifest("sidecar.wp-migration", "1.0.0", pluginmanifest.LifecycleJob, pluginmanifest.PermissionContentImport)
	installJobSidecar(t, env, fixtures, manifest)

	runner := newTestRunner("runner-lingering-01")
	runner.info.MaxRuns = 1
	now := time.Now().UTC()
	runner.reports["run-gone-00000001"] = runnerproto.RunReport{
		RunID: "run-gone-00000001", State: runnerproto.RunStateRunning, StartedAt: &now, MemoryLimitMB: 128,
	}
	resp := runner.sync(t, env)
	if !hasStop(resp, "run-gone-00000001") || len(resp.Start) != 0 {
		t.Fatalf("full runner: stops=%+v starts=%+v", resp.Stop, resp.Start)
	}
	// Once it exits, the slot is free again.
	runner.exited("run-gone-00000001", 143, "")
	startFor(t, runner.sync(t, env), manifest.ID)
}

// When the connected runners can never run a plugin, the plugin says why
// and its job fails after a while instead of waiting forever.
func TestSidecarUnhostablePluginReportsWhy(t *testing.T) {
	env, fixtures := setupSeed(t)
	manifest := testManifest("sidecar.wp-migration", "1.0.0", pluginmanifest.LifecycleJob,
		pluginmanifest.PermissionContentImport, pluginmanifest.PermissionNetworkPublic)
	jobID := installJobSidecar(t, env, fixtures, manifest)

	noEgress := newTestRunner("runner-noegress-02")
	noEgress.info.Egress = false
	if resp := noEgress.sync(t, env); len(resp.Start) != 0 {
		t.Fatalf("network plugin assigned to a runner without egress: %+v", resp.Start)
	}
	env.DB.Model(&models.PluginJob{}).Where("id = ?", jobID).Update("created_at", time.Now().Add(-time.Hour))
	if err := plugins.Get().SweepRuns(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	var plugin models.Plugin
	env.DB.First(&plugin, "id = ?", manifest.ID)
	if plugin.LastError == nil || !strings.Contains(*plugin.LastError, "egress proxy") {
		t.Fatalf("unhostable plugin error = %v", plugin.LastError)
	}
	var job models.PluginJob
	env.DB.First(&job, "id = ?", jobID)
	if job.Status != string(models.PluginJobStatusFailed) || !strings.Contains(job.Message, "egress proxy") {
		t.Fatalf("job of an unhostable plugin = %s %q", job.Status, job.Message)
	}
}

// A grant that no longer covers the manifest sends the plugin back for
// approval once, with one security audit entry, instead of on every sync.
func TestSidecarGrantMismatchNeedsApprovalOnce(t *testing.T) {
	env, fixtures := setupSeed(t)
	pluginID, _ := registerSidecar(t, env, fixtures)
	env.DB.Model(&models.PluginRun{}).Where("plugin_id = ?", pluginID).
		Update("status", models.PluginRunStatusStopped)
	env.DB.Model(&models.Plugin{}).Where("id = ?", pluginID).
		Update("granted_permissions", models.JSONStringSlice{pluginmanifest.PermissionContentImport})

	runner := newTestRunner("runner-mismatch-0001")
	for range 3 {
		if resp := runner.sync(t, env); len(resp.Start) != 0 {
			t.Fatalf("plugin with an uncovered manifest was started: %+v", resp.Start)
		}
	}
	var plugin models.Plugin
	env.DB.First(&plugin, "id = ?", pluginID)
	if plugin.ApprovalState != models.PluginApprovalPending || plugin.Enabled {
		t.Fatalf("mismatched grant: approval=%s enabled=%v", plugin.ApprovalState, plugin.Enabled)
	}
	var audits int64
	env.DB.Model(&models.AuditLog{}).Where("action = ? AND entity_type = ? AND entity_id = ?", "security", "plugin", pluginID).Count(&audits)
	if audits != 1 {
		t.Fatalf("security audit entries = %d, want 1", audits)
	}
}

// A job left running under a run that has ended (a claim that raced the
// end of its run) is failed by the sweep, so it cannot block imports or the
// deletion of old runs.
func TestSidecarSweepFailsJobOfEndedRun(t *testing.T) {
	env, fixtures := setupSeed(t)
	manifest := testManifest("sidecar.wp-migration", "1.0.0", pluginmanifest.LifecycleJob, pluginmanifest.PermissionContentImport)
	jobID := installJobSidecar(t, env, fixtures, manifest)

	runner := newTestRunner("runner-orphan-00001")
	spec := startFor(t, runner.sync(t, env), manifest.ID)
	runner.running(spec.RunID)
	runner.sync(t, env)
	if rr := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/jobs/"+jobID+"/status", spec.Token, map[string]string{"status": "running"}); rr.Code != http.StatusOK {
		t.Fatalf("claim: %d: %s", rr.Code, rr.Body.String())
	}
	env.DB.Model(&models.PluginRun{}).Where("id = ?", spec.RunID).
		Updates(map[string]interface{}{"status": models.PluginRunStatusLost, "finished_at": time.Now()})
	if err := plugins.Get().SweepRuns(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	var job models.PluginJob
	env.DB.First(&job, "id = ?", jobID)
	if job.Status != string(models.PluginJobStatusFailed) {
		t.Fatalf("job of an ended run after the sweep = %s", job.Status)
	}
	// With the job settled, a new import can start.
	queueImportJob(t, env, fixtures, manifest.ID)
}

func TestSidecarImportEndToEnd(t *testing.T) {
	env, fixtures := setupSeed(t)
	pluginID, token := registerSidecar(t, env, fixtures)

	fakeStorage := &fakeStorageClient{}
	restoreStorage := admin.SetStorageClientFactoryForTests(func(site *models.Site) storage.Client {
		return fakeStorage
	})
	defer restoreStorage()

	terms := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/site-1/import/terms:batch", token, map[string]interface{}{
		"source":   "wordpress",
		"taxonomy": "categories",
		"terms": []map[string]string{
			{"external_id": "category:1", "name": "Reviews", "slug": "reviews"},
		},
	})
	if terms.Code != http.StatusOK || !strings.Contains(terms.Body.String(), `"action":"created"`) {
		t.Fatalf("terms batch: %d: %s", terms.Code, terms.Body.String())
	}

	uploadAsset := func() *httptest.ResponseRecorder {
		body := &bytes.Buffer{}
		writer := multipart.NewWriter(body)
		part, _ := writer.CreateFormFile("file", "payload.html")
		_, _ = part.Write(pngBytes)
		_ = writer.WriteField("source", "wordpress")
		_ = writer.WriteField("external_id", "media:9")
		_ = writer.WriteField("checksum", "sum-1")
		_ = writer.WriteField("alt_text", "A pic")
		_ = writer.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/plugin/v1/site-1/import/assets", body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		env.Router.ServeHTTP(rr, req)
		testsupport.AssertOpenAPIResponse(t, req, rr)
		return rr
	}

	first := uploadAsset()
	if first.Code != http.StatusCreated || !strings.Contains(first.Body.String(), `"action":"created"`) {
		t.Fatalf("asset upload: %d: %s", first.Code, first.Body.String())
	}
	second := uploadAsset()
	if second.Code != http.StatusOK || !strings.Contains(second.Body.String(), `"action":"unchanged"`) {
		t.Fatalf("asset re-upload: %d: %s", second.Code, second.Body.String())
	}
	// Plugin imports have no browser, so the thumbnail is queued for the server
	// fallback renderer instead of being rendered during the request.
	if len(fakeStorage.uploadedKeys) != 1 {
		t.Fatalf("storage uploads during import = %d, want the original only", len(fakeStorage.uploadedKeys))
	}
	if err := renderStoredImageJobs(env, fakeStorage); err != nil {
		t.Fatalf("render imported thumbnail: %v", err)
	}
	if len(fakeStorage.uploadedKeys) != 2 {
		t.Errorf("storage uploads = %d, want original plus thumbnail", len(fakeStorage.uploadedKeys))
	}
	if !strings.HasSuffix(fakeStorage.uploadedKeys[0], ".png") {
		t.Fatalf("storage key must use detected MIME extension: %s", fakeStorage.uploadedKeys[0])
	}

	var assetResp struct {
		Data struct {
			AssetID string `json:"asset_id"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, first, &assetResp)

	historical := "2020-03-01T08:00:00Z"
	entries := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/site-1/import/entries:batch", token, map[string]interface{}{
		"source":   "wordpress",
		"type_key": "article",
		"entries": []map[string]interface{}{
			{
				"external_id":  "post:1",
				"slug":         "migrated-post",
				"title":        "Migrated Post",
				"status":       "published",
				"published_at": historical,
				"document": map[string]interface{}{
					"title":          "Migrated Post",
					"content":        map[string]interface{}{"type": "doc", "content": []interface{}{map[string]interface{}{"type": "paragraph"}}},
					"featured_image": assetResp.Data.AssetID,
				},
				"taxonomy_term_external_ids": map[string][]string{
					"categories": {"category:1"},
				},
			},
		},
	})
	if entries.Code != http.StatusOK || !strings.Contains(entries.Body.String(), `"action":"created"`) {
		t.Fatalf("entries batch: %d: %s", entries.Code, entries.Body.String())
	}

	var entry models.ContentEntry
	if err := env.DB.First(&entry, "site_id = ? AND slug = ?", "site-1", "migrated-post").Error; err != nil {
		t.Fatalf("load entry: %v", err)
	}
	wantTime, _ := time.Parse(time.RFC3339, historical)
	if entry.CurrentStageKey != "published" || entry.PublishedAt == nil || !entry.PublishedAt.Equal(wantTime) {
		t.Errorf("entry stage=%s published_at=%v", entry.CurrentStageKey, entry.PublishedAt)
	}

	refs := pluginRequest(t, env, http.MethodGet, "/api/plugin/v1/site-1/import/refs?source=wordpress&kind=entry", token, nil)
	if refs.Code != http.StatusOK || !strings.Contains(refs.Body.String(), "post:1") {
		t.Fatalf("refs: %d: %s", refs.Code, refs.Body.String())
	}

	del := env.Request(t, http.MethodDelete, "/api/admin/plugins/"+pluginID, nil, &fixtures.SuperAdmin)
	if del.Code != http.StatusNoContent {
		t.Fatalf("delete sidecar: %d: %s", del.Code, del.Body.String())
	}
	if rr := pluginRequest(t, env, http.MethodPost, "/api/plugin/v1/heartbeat", token, map[string]string{}); rr.Code != http.StatusUnauthorized {
		t.Errorf("token after delete: %d", rr.Code)
	}
	var pluginCount, refCount, entryCount int64
	env.DB.Model(&models.Plugin{}).Where("id = ?", pluginID).Count(&pluginCount)
	env.DB.Model(&models.ImportRef{}).Where("site_id = ?", "site-1").Count(&refCount)
	env.DB.Model(&models.ContentEntry{}).Where("site_id = ? AND slug = ?", "site-1", "migrated-post").Count(&entryCount)
	if pluginCount != 0 || refCount == 0 || entryCount != 1 {
		t.Errorf("after delete: plugins=%d refs=%d entries=%d", pluginCount, refCount, entryCount)
	}

	delBuiltin := env.Request(t, http.MethodDelete, "/api/admin/plugins/email.aws_ses", nil, &fixtures.SuperAdmin)
	if delBuiltin.Code != http.StatusBadRequest {
		t.Errorf("delete builtin: %d", delBuiltin.Code)
	}
}
