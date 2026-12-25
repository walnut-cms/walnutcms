package systemupdate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncryptedRecoveryArchiveAuthenticatesEveryFileAndFrame(t *testing.T) {
	root := t.TempDir()
	dumpPath := filepath.Join(root, "database.dump")
	dumpBytes := bytes.Repeat([]byte("recoverable user data"), 70000)
	if err := os.WriteFile(dumpPath, dumpBytes, 0600); err != nil {
		t.Fatal(err)
	}
	dump, err := inspectRecoveryFile(root, dumpPath)
	if err != nil {
		t.Fatal(err)
	}
	point := RecoveryPoint{OperationID: "test", DatabaseID: "db", Dump: dump}
	metadata, err := json.Marshal(point)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "point.json"), metadata, 0600); err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{0x42}, 32)
	archive, err := createEncryptedRecoveryArchive(root, point, key)
	if err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(root, archive.Path)
	if archive.SHA256 == "" || archive.Size <= int64(len(dumpBytes)) {
		t.Fatalf("archive metadata is incomplete: %+v", archive)
	}
	if err := verifyEncryptedRecoveryArchive(archivePath, point, key); err != nil {
		t.Fatal(err)
	}
	if err := verifyEncryptedRecoveryArchive(archivePath, point, bytes.Repeat([]byte{0x24}, 32)); err == nil {
		t.Fatal("wrong encryption key was accepted")
	}
	contents, err := os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(contents, []byte("recoverable user data")) {
		t.Fatal("plaintext user data appears in encrypted archive")
	}
	contents[len(contents)/2] ^= 0x01
	if err := os.WriteFile(archivePath, contents, 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyEncryptedRecoveryArchive(archivePath, point, key); err == nil {
		t.Fatal("tampered recovery archive was accepted")
	}
}

func TestRecoveryConfigurationRequiresEncryptionAndAStorageProvider(t *testing.T) {
	path := filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(path, []byte("WALNUTCMS_RECOVERY_ENCRYPTION_KEY="+strings.Repeat("a", 64)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := recoveryConfigurationError(path); err == nil || !strings.Contains(err.Error(), "WALNUTCMS_RECOVERY_STORAGE_PROVIDER") {
		t.Fatalf("missing recovery storage provider was accepted: %v", err)
	}
	key, err := recoveryEncryptionKey(path)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(key)
	if hex.EncodeToString(digest[:]) == "" {
		t.Fatal("key fingerprint is missing")
	}
}

func TestVerifiedRecoveryPointCanBeExtractedWithoutChangingDatabase(t *testing.T) {
	state := t.TempDir()
	operationID := strings.Repeat("a", 32)
	root := filepath.Join(state, "recovery", operationID)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	dumpPath := filepath.Join(root, "database.dump")
	dumpBody := []byte("postgres user data")
	if err := os.WriteFile(dumpPath, dumpBody, 0600); err != nil {
		t.Fatal(err)
	}
	dump, err := inspectRecoveryFile(root, dumpPath)
	if err != nil {
		t.Fatal(err)
	}
	artifactPath := filepath.Join(root, "artifacts", "walnutcms")
	if err := os.MkdirAll(filepath.Dir(artifactPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(artifactPath, []byte("source binary"), 0700); err != nil {
		t.Fatal(err)
	}
	artifact, err := inspectRecoveryFile(root, artifactPath)
	if err != nil {
		t.Fatal(err)
	}
	point := RecoveryPoint{OperationID: operationID, DatabaseID: "db", Dump: dump, Files: []RecoveryFile{artifact}}
	metadata, err := json.Marshal(point)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "point.json"), metadata, 0600); err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{0x42}, 32)
	archive, err := createEncryptedRecoveryArchive(root, point, key)
	if err != nil {
		t.Fatal(err)
	}
	archivedPoint, err := archivedRecoveryMetadata(filepath.Join(root, archive.Path), key)
	if err != nil || archivedPoint.OperationID != operationID || archivedPoint.Dump != dump {
		t.Fatalf("encrypted archive lost recovery metadata: %+v, %v", archivedPoint, err)
	}
	point.Archive = archive
	point.OffhostReference = "s3:test:recovery/test"
	metadata, err = json.Marshal(point)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "point.json"), metadata, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dumpPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(artifactPath); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(state, "controller.env")
	if err := os.WriteFile(envPath, []byte("WALNUTCMS_RECOVERY_ENCRYPTION_KEY="+hex.EncodeToString(key)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	agent := &Agent{config: AgentConfig{StateDir: state, NativeEnvFile: envPath}}
	destination := filepath.Join(state, "extracted")
	if err := agent.ExtractRecoveryPoint(operationID, destination); err != nil {
		t.Fatal(err)
	}
	extracted, err := os.ReadFile(filepath.Join(destination, "database.dump"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(extracted, dumpBody) {
		t.Fatal("extracted database dump differs from the protected source")
	}
	var source bytes.Buffer
	if err := copyArchivedRecoveryFile(point, filepath.Join(root, archive.Path), key, "artifacts/walnutcms", &source); err != nil || source.String() != "source binary" {
		t.Fatalf("source binary was not recovered from the encrypted archive: %v", err)
	}
	if err := agent.ExtractRecoveryPoint(operationID, destination); err == nil {
		t.Fatal("recovery extraction overwrote an existing directory")
	}
	// Simulate process termination during extraction. Resuming retains those
	// files and rebuilds a complete copy from the verified encrypted archive.
	if err := os.WriteFile(filepath.Join(destination, "database.dump"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := agent.ensureRecoveryExtraction(operationID, destination, point); err != nil {
		t.Fatal(err)
	}
	partials, err := filepath.Glob(destination + ".incomplete-*")
	if err != nil || len(partials) != 1 {
		t.Fatalf("partial extraction was not preserved: %v %v", partials, err)
	}
	partial, err := os.ReadFile(filepath.Join(partials[0], "database.dump"))
	if err != nil || string(partial) != "partial" {
		t.Fatalf("partial extraction changed: %v", err)
	}
	extracted, err = os.ReadFile(filepath.Join(destination, "database.dump"))
	if err != nil || !bytes.Equal(extracted, dumpBody) {
		t.Fatalf("resumed extraction lost user data: %v", err)
	}
	if err := agent.ensureRecoveryExtraction(operationID, destination, point); err != nil {
		t.Fatalf("completed extraction is not idempotent: %v", err)
	}
}
