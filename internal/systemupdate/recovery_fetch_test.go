package systemupdate

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

type scriptedRecoveryStorage struct {
	storage.Client
	downloads []func() (io.ReadCloser, error)
}

func (s *scriptedRecoveryStorage) Download(context.Context, string) (io.ReadCloser, error) {
	next := s.downloads[0]
	s.downloads = s.downloads[1:]
	return next()
}

func TestFailedOffHostRecoveryFetchCanBeRetried(t *testing.T) {
	source := t.TempDir()
	operationID := strings.Repeat("b", 32)
	dumpPath := filepath.Join(source, "database.dump")
	if err := os.WriteFile(dumpPath, []byte("postgres user data"), 0600); err != nil {
		t.Fatal(err)
	}
	dump, err := inspectRecoveryFile(source, dumpPath)
	if err != nil {
		t.Fatal(err)
	}
	point := RecoveryPoint{OperationID: operationID, DatabaseID: "db", Dump: dump, Files: []RecoveryFile{}}
	metadata, err := json.Marshal(point)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "point.json"), metadata, 0600); err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{0x42}, 32)
	archive, err := createEncryptedRecoveryArchive(source, point, key)
	if err != nil {
		t.Fatal(err)
	}
	archiveBody, err := os.ReadFile(filepath.Join(source, archive.Path))
	if err != nil {
		t.Fatal(err)
	}

	state := t.TempDir()
	envPath := filepath.Join(state, "controller.env")
	if err := os.WriteFile(envPath, []byte("WALNUTCMS_RECOVERY_ENCRYPTION_KEY="+hex.EncodeToString(key)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	agent := &Agent{config: AgentConfig{StateDir: state, NativeEnvFile: envPath}}
	serve := func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(archiveBody)), nil }
	client := &scriptedRecoveryStorage{downloads: []func() (io.ReadCloser, error){
		func() (io.ReadCloser, error) { return nil, errors.New("storage unavailable") },
		func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(archiveBody[:len(archiveBody)/2])), nil
		},
		serve,
		serve,
	}}
	recovery := filepath.Join(state, "recovery")
	for attempt := 0; attempt < 2; attempt++ {
		if _, err := agent.fetchRecoveryPoint(context.Background(), client, "s3", "bucket", operationID); err == nil {
			t.Fatalf("attempt %d: failed fetch succeeded", attempt)
		}
		if entries, err := os.ReadDir(recovery); err != nil || len(entries) != 0 {
			t.Fatalf("attempt %d left state behind: %v, %v", attempt, entries, err)
		}
	}
	fetched, err := agent.fetchRecoveryPoint(context.Background(), client, "s3", "bucket", operationID)
	if err != nil {
		t.Fatal(err)
	}
	if fetched.Path != filepath.Join(recovery, operationID) || fetched.OffhostReference != "s3:bucket:recovery/"+operationID+".wcrp" {
		t.Fatalf("fetched point = %+v", fetched)
	}
	if _, _, _, err := agent.loadVerifiedRecoveryPoint(operationID); err != nil {
		t.Fatalf("fetched point is not verified: %v", err)
	}
	if _, err := agent.fetchRecoveryPoint(context.Background(), client, "s3", "bucket", operationID); err == nil {
		t.Fatal("fetch replaced a verified local recovery point")
	}
}
