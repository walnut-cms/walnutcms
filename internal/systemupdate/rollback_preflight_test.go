package systemupdate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalRecoveryStorageNeedsOnlyTheEncryptionKey(t *testing.T) {
	directory := t.TempDir()
	envFile := filepath.Join(directory, "walnutcms.env")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(envFile, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := "WALNUTCMS_RECOVERY_ENCRYPTION_KEY=" + strings.Repeat("ab", 32) + "\n"
	write(key + "WALNUTCMS_RECOVERY_STORAGE_PROVIDER=local\n")
	if err := recoveryConfigurationError(envFile); err != nil {
		t.Fatalf("local recovery storage was rejected: %v", err)
	}
	agent := &Agent{config: AgentConfig{NativeEnvFile: envFile, StateDir: directory}}
	if err := agent.probeRecoveryStorage(context.Background()); err != nil {
		t.Fatalf("local recovery storage probe failed: %v", err)
	}
	reference, err := agent.uploadRecoveryArchive(context.Background(), filepath.Join(directory, "archive.wcrp"), RecoveryFile{}, RecoveryPoint{OperationID: strings.Repeat("a", 32)})
	if err != nil {
		t.Fatal(err)
	}
	if point := (RecoveryPoint{OffhostReference: reference}); point.StoredOffHost() {
		t.Fatalf("local archive reported as off-host: %s", reference)
	}
	if point := (RecoveryPoint{OffhostReference: "s3:bucket:recovery/x.wcrp"}); !point.StoredOffHost() {
		t.Fatal("off-host archive reported as local")
	}

	write(key + "WALNUTCMS_RECOVERY_STORAGE_PROVIDER=s3\n")
	if err := recoveryConfigurationError(envFile); err == nil {
		t.Fatal("S3 recovery storage without a bucket and credentials was accepted")
	}
	write("WALNUTCMS_RECOVERY_STORAGE_PROVIDER=local\n")
	if err := recoveryConfigurationError(envFile); err == nil {
		t.Fatal("local recovery storage without an encryption key was accepted")
	}
}
