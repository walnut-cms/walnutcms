package systemupdate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentSurvivesUnreadableInstalledApplication(t *testing.T) {
	dir := t.TempDir()
	binaryPath := filepath.Join(dir, "walnutcms")
	if err := os.WriteFile(binaryPath, []byte("not an executable"), 0700); err != nil {
		t.Fatal(err)
	}
	modePath := filepath.Join(dir, "install-mode")
	if err := os.WriteFile(modePath, []byte("native\n"), 0600); err != nil {
		t.Fatal(err)
	}
	agent, err := NewAgent(AgentConfig{
		CurrentVersion: "v2.1.0", StateDir: filepath.Join(dir, "state"),
		ApplicationBinaryPath: binaryPath, InstallModeFile: modePath,
	})
	if err != nil {
		t.Fatalf("controller must remain available for recovery: %v", err)
	}
	if agent.status.Supported || !strings.Contains(agent.status.UnsupportedReason, "installed application") {
		t.Fatalf("unexpected controller status: %+v", agent.status)
	}
}

func TestInstalledApplicationIdentityIncludesBuildCommit(t *testing.T) {
	version, commit, err := parseInstalledApplicationIdentity([]byte("WalnutCMS v2.2.0\ncommit: a1b2c3\nbuilt: 2026-09-29\n"))
	if err != nil || version != "v2.2.0" || commit != "a1b2c3" {
		t.Fatalf("parsed identity = %q, %q, %v", version, commit, err)
	}
	if _, _, err := parseInstalledApplicationIdentity([]byte("Other v2.2.0\ncommit: a1b2c3\n")); err == nil {
		t.Fatal("accepted a different application identity")
	}
}
