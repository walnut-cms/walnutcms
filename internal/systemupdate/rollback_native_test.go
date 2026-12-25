package systemupdate

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNativeProbePorts(t *testing.T) {
	for _, tc := range []struct {
		name, env, api, worker string
		wantError              bool
	}{
		{"defaults", "# optional ports\n", "8080", "8081", false},
		{"custom API", "PORT=9090\n", "9090", "8081", false},
		{"quoted ports", "PORT=\"9090\"\nWORKER_HEALTH_PORT=\"9091\"\n", "9090", "9091", false},
		{"last assignment wins", "PORT=9090\nPORT=9092\n", "9092", "8081", false},
		{"empty port", "PORT=\n", "", "", true},
		{"invalid port", "PORT=invalid\n", "", "", true},
		{"zero port", "PORT=0\n", "", "", true},
		{"out of range worker", "WORKER_HEALTH_PORT=65536\n", "", "", true},
		{"malformed quoted port", "PORT=\"\\q\"\n", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "native.env")
			if err := os.WriteFile(path, []byte(tc.env), 0600); err != nil {
				t.Fatal(err)
			}
			a := &Agent{config: AgentConfig{NativeEnvFile: path}}
			ports, err := a.nativeProbePorts()
			if (err != nil) != tc.wantError {
				t.Fatalf("ports = %v, error = %v", ports, err)
			}
			if !tc.wantError && (ports["api"] != tc.api || ports["worker"] != tc.worker) {
				t.Fatalf("ports = %v, want API %s and worker %s", ports, tc.api, tc.worker)
			}
		})
	}
	a := &Agent{config: AgentConfig{NativeEnvFile: filepath.Join(t.TempDir(), "missing.env")}}
	if _, err := a.nativeProbePorts(); err == nil {
		t.Fatal("missing environment file silently used default ports")
	}
}

func TestVerifyNativeDeploymentUsesConfiguredPortsAndChecksIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, version, commit, role string
		status                      int
		wantError                   bool
	}{
		{"selected release", "v2.2.0", "selected", "worker", http.StatusOK, false},
		{"wrong version", "v2.1.0", "selected", "worker", http.StatusOK, true},
		{"wrong commit", "v2.2.0", "other", "worker", http.StatusOK, true},
		{"wrong role", "v2.2.0", "selected", "api", http.StatusOK, true},
		{"unhealthy", "v2.2.0", "selected", "worker", http.StatusServiceUnavailable, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := func(version, commit, role string, status int) *httptest.Server {
				return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/livez" {
						t.Errorf("unexpected probe path %s", r.URL.Path)
					}
					w.Header().Set("X-WalnutCMS-Version", version)
					w.Header().Set("X-WalnutCMS-Commit", commit)
					w.Header().Set("X-WalnutCMS-Role", role)
					w.WriteHeader(status)
				}))
			}
			api := probe("v2.2.0", "selected", "api", http.StatusOK)
			defer api.Close()
			worker := probe(tc.version, tc.commit, tc.role, tc.status)
			defer worker.Close()
			_, apiPort, _ := net.SplitHostPort(api.Listener.Addr().String())
			_, workerPort, _ := net.SplitHostPort(worker.Listener.Addr().String())
			path := filepath.Join(t.TempDir(), "native.env")
			if err := os.WriteFile(path, fmt.Appendf(nil, "PORT=%s\nWORKER_HEALTH_PORT=%s\n", apiPort, workerPort), 0600); err != nil {
				t.Fatal(err)
			}
			a := &Agent{config: AgentConfig{NativeEnvFile: path}}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := a.verifyDeployment(ctx, ReleasePayload{Version: "v2.2.0", Commit: "selected"}, DeploymentSnapshot{Mode: "native"})
			if (err != nil) != tc.wantError {
				t.Fatalf("verification error = %v, want error = %t", err, tc.wantError)
			}
		})
	}
}
