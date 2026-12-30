package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
)

func TestGetSystemUpdateRetriesNativeAgentOutage(t *testing.T) {
	t.Setenv("WALNUTCMS_INSTALLATION_MODE", "native")
	t.Setenv("WALNUTCMS_UPDATE_SOCKET", filepath.Join(t.TempDir(), "missing.sock"))

	recorder := httptest.NewRecorder()
	New(nil).GetSystemUpdate(recorder, httptest.NewRequest(http.MethodGet, "/admin/system/update", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("GetSystemUpdate() status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
	if recorder.Header().Get("Retry-After") != "2" {
		t.Fatalf("GetSystemUpdate() Retry-After = %q, want 2", recorder.Header().Get("Retry-After"))
	}
	var body response.APIError
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "update_agent_unavailable" {
		t.Fatalf("GetSystemUpdate() error code = %q", body.Error.Code)
	}
}

func TestGetSystemUpdateKeepsExternallyManagedStatus(t *testing.T) {
	t.Setenv("WALNUTCMS_INSTALLATION_MODE", "compose")
	t.Setenv("WALNUTCMS_UPDATE_SOCKET", filepath.Join(t.TempDir(), "missing.sock"))

	recorder := httptest.NewRecorder()
	New(nil).GetSystemUpdate(recorder, httptest.NewRequest(http.MethodGet, "/admin/system/update", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("GetSystemUpdate() status = %d, want %d", recorder.Code, http.StatusOK)
	}
	var body struct {
		Data struct {
			Supported        bool   `json:"supported"`
			InstallationMode string `json:"installation_mode"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Data.Supported || body.Data.InstallationMode != "compose" {
		t.Fatalf("GetSystemUpdate() data = %+v", body.Data)
	}
}

func TestPluginServicesWithoutTheUpdaterShowTheCommand(t *testing.T) {
	t.Setenv("WALNUTCMS_UPDATE_SOCKET", filepath.Join(t.TempDir(), "missing.sock"))

	t.Setenv("WALNUTCMS_INSTALLATION_MODE", "compose")
	if services := pluginServices(t.Context(), false); services == nil || services.Enabled || services.Command != "sudo bash install.sh plugins on" {
		t.Fatalf("no runner: %+v", services)
	}
	if services := pluginServices(t.Context(), true); services == nil || !services.Enabled || services.Command != "sudo bash install.sh plugins off" {
		t.Fatalf("a connected runner: %+v", services)
	}
	t.Setenv("WALNUTCMS_INSTALLATION_MODE", "kubernetes")
	if services := pluginServices(t.Context(), false); services != nil {
		t.Fatalf("kubernetes: %+v", services)
	}
}
