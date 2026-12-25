package systemupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/releasecompat"
)

type offlineReleaseFixture struct {
	agent         *Agent
	private       ed25519.PrivateKey
	recoveryID    string
	manifest      []byte
	compatibility []byte
	deployBundle  []byte
}

// newOfflineReleaseFixture archives signed release v2.0.0 with a recovery
// point and serves the update channel with the given status.
func newOfflineReleaseFixture(t *testing.T, status int, archiveSigner ed25519.PrivateKey) offlineReleaseFixture {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if archiveSigner == nil {
		archiveSigner = private
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)

	compatibility, _ := json.Marshal(releasecompat.Bundle{SchemaVersion: 1, SourceVersion: "v2.0.0", SourceBuildCommit: "target", MigrationHead: 20, SchemaContract: 1, Migrations: []releasecompat.Migration{{ID: 20, SHA256: strings.Repeat("a", 64)}}})
	deployBundle := []byte("deployment bundle")
	digest := func(body []byte) string { sum := sha256.Sum256(body); return hex.EncodeToString(sum[:]) }
	manifest := validManifestVersion(server.URL, "v2.0.0")
	base := server.URL + "/releases/v2.0.0/"
	manifest.Artifacts["walnutcms_linux_"+runtime.GOARCH] = Artifact{Filename: "walnutcms_linux_" + runtime.GOARCH + ".tar.gz", URL: base + "walnutcms.tar.gz", Size: 10, SHA256: strings.Repeat("c", 64)}
	manifest.Artifacts["compatibility"] = Artifact{Filename: "compatibility.json", URL: base + "compatibility.json", Size: int64(len(compatibility)), SHA256: digest(compatibility)}
	manifest.Artifacts["walnutcms_deploy"] = Artifact{Filename: "walnutcms_deploy.tar.gz", URL: base + "walnutcms_deploy.tar.gz", Size: int64(len(deployBundle)), SHA256: digest(deployBundle)}
	manifestBody, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(archiveSigner, manifestBody))

	state := t.TempDir()
	recoveryID := strings.Repeat("c", 32)
	root := filepath.Join(state, "recovery", recoveryID)
	point := RecoveryPoint{OperationID: recoveryID, DatabaseID: "db"}
	files := map[string][]byte{
		"database.dump":                     []byte("postgres user data"),
		"artifacts/update.json":             manifestBody,
		"artifacts/update.json.sig":         []byte(signature),
		"artifacts/compatibility.json":      compatibility,
		"artifacts/walnutcms_deploy.tar.gz": deployBundle,
	}
	for name, body := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		file, err := inspectRecoveryFile(root, path)
		if err != nil {
			t.Fatal(err)
		}
		if name == "database.dump" {
			point.Dump = file
		} else {
			point.Files = append(point.Files, file)
		}
	}
	writePoint := func() {
		body, err := json.Marshal(point)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "point.json"), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writePoint()
	key := bytes.Repeat([]byte{0x42}, 32)
	archive, err := createEncryptedRecoveryArchive(root, point, key)
	if err != nil {
		t.Fatal(err)
	}
	point.Archive = archive
	point.OffhostReference = "s3:test:recovery/" + recoveryID
	writePoint()
	if err := removeRecoveryPlaintext(root, point); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(state, "controller.env")
	if err := os.WriteFile(envPath, []byte("WALNUTCMS_RECOVERY_ENCRYPTION_KEY="+hex.EncodeToString(key)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	agent := &Agent{
		config:  AgentConfig{StateDir: state, NativeEnvFile: envPath, PublicKey: public},
		fetcher: ManifestFetcher{BaseURL: server.URL, PublicKey: public, AllowInsecure: true},
	}
	return offlineReleaseFixture{agent: agent, private: private, recoveryID: recoveryID, manifest: manifestBody, compatibility: compatibility, deployBundle: deployBundle}
}

func TestRestoreUsesArchivedReleaseWhileReleaseServiceIsDown(t *testing.T) {
	fixture := newOfflineReleaseFixture(t, http.StatusServiceUnavailable, nil)
	manifest, bundle, compatibility, archive, warning, err := fixture.agent.restoreReleaseBundle(context.Background(), fixture.recoveryID, "v2.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if archive == nil || warning == "" {
		t.Fatalf("fallback was not reported: archive=%v warning=%q", archive, warning)
	}
	if !bytes.Equal(manifest.SignedBody, fixture.manifest) || !bytes.Equal(compatibility, fixture.compatibility) || bundle.SourceBuildCommit != "target" {
		t.Fatal("archived release differs from the signed release")
	}
	staging := t.TempDir()
	path, err := archive.stageArtifact(staging, manifest.Artifacts["walnutcms_deploy"])
	if err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(path); err != nil || !bytes.Equal(body, fixture.deployBundle) {
		t.Fatalf("staged deployment bundle differs: %v", err)
	}
	tampered := manifest.Artifacts["walnutcms_deploy"]
	tampered.Filename = "other.tar.gz"
	if _, err := archive.stageArtifact(staging, tampered); err == nil {
		t.Fatal("staged an artifact the recovery point does not contain")
	}
}

func TestRestoreFallbackNeverBypassesReleaseVerification(t *testing.T) {
	t.Run("missing release is not an outage", func(t *testing.T) {
		fixture := newOfflineReleaseFixture(t, http.StatusNotFound, nil)
		_, _, _, archive, _, err := fixture.agent.restoreReleaseBundle(context.Background(), fixture.recoveryID, "v2.0.0")
		if err == nil || archive != nil || errors.Is(err, errReleaseSourceUnavailable) {
			t.Fatalf("404 fell back to the archive: %v", err)
		}
	})
	t.Run("archived manifest must carry the pinned signature", func(t *testing.T) {
		_, foreign, _ := ed25519.GenerateKey(rand.Reader)
		fixture := newOfflineReleaseFixture(t, http.StatusServiceUnavailable, foreign)
		if _, _, _, _, _, err := fixture.agent.restoreReleaseBundle(context.Background(), fixture.recoveryID, "v2.0.0"); err == nil {
			t.Fatal("restored from an archived manifest with a foreign signature")
		}
	})
	t.Run("cached revocations still apply", func(t *testing.T) {
		fixture := newOfflineReleaseFixture(t, http.StatusServiceUnavailable, nil)
		policy, _ := json.Marshal(Manifest{Version: "v2.1.0", RevokedBuilds: []RevokedBuild{{Version: "v2.0.0", Reason: "data loss"}}})
		envelope, _ := json.Marshal(struct {
			Body      []byte
			Signature string
		}{policy, base64.StdEncoding.EncodeToString(ed25519.Sign(fixture.private, policy))})
		policies := filepath.Join(fixture.agent.config.StateDir, "security-policies")
		if err := os.MkdirAll(policies, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(policies, "v2.1.0.json"), envelope, 0600); err != nil {
			t.Fatal(err)
		}
		_, _, _, _, _, err := fixture.agent.restoreReleaseBundle(context.Background(), fixture.recoveryID, "v2.0.0")
		if err == nil || !strings.Contains(err.Error(), "revoked") {
			t.Fatalf("offline restore ignored a cached revocation: %v", err)
		}
	})
}
