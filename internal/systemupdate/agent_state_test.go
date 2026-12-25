package systemupdate

import (
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitializeStatusClearsInterruptedCheckingPhase(t *testing.T) {
	stateDir := t.TempDir()
	modeFile := filepath.Join(stateDir, "install-mode")
	installer := filepath.Join(stateDir, "install.sh")
	if err := os.WriteFile(modeFile, []byte("native\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installer, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	persisted, err := json.Marshal(Status{
		Supported: true, CurrentVersion: "v1.2.3", Phase: PhaseChecking,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "current.json"), persisted, 0600); err != nil {
		t.Fatal(err)
	}

	agent := &Agent{
		config: AgentConfig{
			CurrentVersion: "v1.2.3", StateDir: stateDir,
			InstallModeFile: modeFile, InstallerPath: installer,
			PublicKey: make(ed25519.PublicKey, ed25519.PublicKeySize),
		},
		status: Status{CurrentVersion: "v1.2.3", Phase: PhaseIdle},
	}
	agent.initializeStatus()

	if agent.status.Phase != PhaseFailed {
		t.Fatalf("initializeStatus() phase = %q, want %q", agent.status.Phase, PhaseFailed)
	}
	if !strings.Contains(agent.status.Error, "Check again") {
		t.Fatalf("initializeStatus() error = %q", agent.status.Error)
	}
	if agent.status.CompletedAt == nil {
		t.Fatal("initializeStatus() did not timestamp the interrupted check")
	}
}
