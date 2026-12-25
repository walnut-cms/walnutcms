package systemupdate

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

func writeAgentEnv(t *testing.T, body string) *Agent {
	t.Helper()
	path := filepath.Join(t.TempDir(), "walnutcms.env")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return &Agent{config: AgentConfig{NativeEnvFile: path}}
}

// A controller may have no access to the local files, for example in
// Kubernetes. An update must still proceed: the files live on a volume the
// update does not touch, so they are left out of the recovery point instead of
// blocking it.
func TestLocalMediaDirectorySkipsUnavailableLocalStorage(t *testing.T) {
	t.Cleanup(func() { _ = storage.ConfigureLocal("", "") })
	for name, env := range map[string]string{
		"variable missing":   "APP_URL=https://cms.example.com\n",
		"relative directory": "APP_URL=https://cms.example.com\nLOCAL_STORAGE_DIR=media\n",
		"missing directory":  "APP_URL=https://cms.example.com\nLOCAL_STORAGE_DIR=" + filepath.Join(t.TempDir(), "absent") + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			if directory := writeAgentEnv(t, env).localMediaDirectory(); directory != "" {
				t.Fatalf("unavailable local storage resolved to %q", directory)
			}
		})
	}
}

func TestLocalMediaDirectoryUsesConfiguredLocalStorage(t *testing.T) {
	t.Cleanup(func() { _ = storage.ConfigureLocal("", "") })
	dir := t.TempDir()
	agent := writeAgentEnv(t, "APP_URL=https://cms.example.com\nLOCAL_STORAGE_DIR="+dir+"\n")
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := agent.localMediaDirectory(); got != want {
		t.Fatalf("local media directory = %q, want %q", got, want)
	}
}

// A Compose installation sets LOCAL_STORAGE_DIR in compose.yml, not in the
// environment file the controller reads. The updater mounts the same volume.
func TestLocalMediaDirectoryFallsBackToTheMountedVolume(t *testing.T) {
	t.Cleanup(func() { _ = storage.ConfigureLocal("", "") })
	dir := t.TempDir()
	agent := writeAgentEnv(t, "APP_URL=https://cms.example.com\n")
	agent.config.Deployment.MediaDirectory = dir
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := agent.localMediaDirectory(); got != want {
		t.Fatalf("local media directory = %q, want %q", got, want)
	}
}
