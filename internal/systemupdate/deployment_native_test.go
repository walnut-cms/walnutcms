package systemupdate

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeDeployBundle(t *testing.T, dir, installer string) string {
	t.Helper()
	path := filepath.Join(dir, "walnutcms_deploy.tar.gz")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	compressed := gzip.NewWriter(file)
	archive := tar.NewWriter(compressed)
	for name, body := range map[string]string{"./walnutcms-api.service": "[Unit]\n", "./install.sh": installer} {
		if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	for _, closer := range []interface{ Close() error }{archive, compressed, file} {
		if err := closer.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func heldInstallerLock(t *testing.T) *installerLock {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "install.lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return &installerLock{file: file}
}

func TestSyncDeploymentAppliesTheReleaseBundle(t *testing.T) {
	type call struct {
		env  []string
		args []string
	}
	run := func(t *testing.T, payload ReleasePayload, sourceVersion string) []call {
		var calls []call
		a := &Agent{config: AgentConfig{
			RunCommand: func(_ context.Context, env []string, _ []byte, name string, args ...string) ([]byte, error) {
				calls = append(calls, call{env, append([]string{name}, args...)})
				return nil, nil
			},
		}}
		if err := a.syncDeployment(context.Background(), payload, sourceVersion, heldInstallerLock(t)); err != nil {
			t.Fatal(err)
		}
		return calls
	}

	t.Run("bundle installer", func(t *testing.T) {
		dir := t.TempDir()
		bundle := writeDeployBundle(t, dir, "#!/usr/bin/env bash\n")
		calls := run(t, ReleasePayload{Version: "1.3.0", DeployBundle: bundle}, "1.2.0")
		want := []string{"bash", filepath.Join(dir, "target-install.sh"), deploySyncCommand}
		wantEnv := []string{"WALNUTCMS_DEPLOY_BUNDLE=" + bundle, "WALNUTCMS_DEPLOY_SCOPE=full", "WALNUTCMS_INSTALL_LOCK_FD=3"}
		if len(calls) != 1 || !slices.Equal(calls[0].args, want) || !slices.Equal(calls[0].env, wantEnv) {
			t.Fatalf("calls = %+v, want %v with %v", calls, want, wantEnv)
		}
		// A resumed activation re-extracts over the previous copy.
		if calls := run(t, ReleasePayload{Version: "1.3.0", DeployBundle: bundle}, "1.2.0"); len(calls) != 1 {
			t.Fatalf("resumed sync calls = %+v", calls)
		}
	})
	t.Run("rollback keeps the controller side", func(t *testing.T) {
		bundle := writeDeployBundle(t, t.TempDir(), "#!/usr/bin/env bash\n")
		calls := run(t, ReleasePayload{Version: "1.1.0", DeployBundle: bundle}, "1.2.0")
		if len(calls) != 1 || !slices.Contains(calls[0].env, "WALNUTCMS_DEPLOY_SCOPE=application") {
			t.Fatalf("rollback calls = %+v, want application scope", calls)
		}
	})
	t.Run("requires the held installer lock", func(t *testing.T) {
		bundle := writeDeployBundle(t, t.TempDir(), "#!/usr/bin/env bash\n")
		a := &Agent{config: AgentConfig{RunCommand: func(context.Context, []string, []byte, string, ...string) ([]byte, error) {
			t.Fatal("installer ran without the held lock")
			return nil, nil
		}}}
		if err := a.syncDeployment(context.Background(), ReleasePayload{Version: "1.3.0", DeployBundle: bundle}, "1.2.0", nil); err == nil {
			t.Fatal("sync without the installer lock succeeded")
		}
	})
	t.Run("payload without a bundle", func(t *testing.T) {
		if calls := run(t, ReleasePayload{}, "1.2.0"); len(calls) != 0 {
			t.Fatalf("calls = %+v, want none", calls)
		}
	})
}

func TestNativeControllerRestartsOnlyAfterItIsReplaced(t *testing.T) {
	apply := func(t *testing.T, version string) *Agent {
		a := &Agent{restart: make(chan struct{}), config: AgentConfig{
			RunCommand: func(context.Context, []string, []byte, string, ...string) ([]byte, error) { return nil, nil },
		}}
		bundle := writeDeployBundle(t, t.TempDir(), "#!/usr/bin/env bash\n")
		if err := a.syncDeployment(context.Background(), ReleasePayload{Version: version, DeployBundle: bundle}, "1.2.0", heldInstallerLock(t)); err != nil {
			t.Fatal(err)
		}
		a.restartIfControllerReplaced()
		return a
	}
	restarted := func(a *Agent) bool {
		select {
		case <-a.restart:
			return true
		default:
			return false
		}
	}
	if a := apply(t, "1.3.0"); !restarted(a) {
		t.Fatal("upgrade replaced the controller but did not restart it")
	}
	if a := apply(t, "1.1.0"); restarted(a) {
		t.Fatal("application-only rollback restarted the controller")
	}
}
