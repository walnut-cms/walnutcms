package systemupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/releasecompat"
	"github.com/walnut-cms/walnutcms/internal/testdatabase"
)

// Revoking a release must not trap the installations that run it.
func TestInstallationCanLeaveARevokedRelease(t *testing.T) {
	ctx := context.Background()
	connection := testdatabase.IsolatedURL(t)
	if err := database.RunMigrations(connection); err != nil {
		t.Fatal(err)
	}
	db := openTestDatabase(t, connection)
	ledger, state, err := database.LoadCompatibilityLedger(db)
	if err != nil {
		t.Fatal(err)
	}

	service := newReleaseService(t)
	image := testComposeImage + "@sha256:" + strings.Repeat("a", 64)
	publish := func(version string, revoked ...RevokedBuild) {
		compatibility, err := json.Marshal(releasecompat.Bundle{
			SchemaVersion: 1, SourceVersion: version, SourceBuildCommit: "commit", MigrationHead: ledger.MigrationCursor,
			SchemaContract: state.SchemaContract, Migrations: ledger.Receipts,
			ReadableDataCapabilities: state.ActiveDataCapabilities, WritableDataCapabilities: state.ActiveDataCapabilities,
		})
		if err != nil {
			t.Fatal(err)
		}
		service.publish(t, version, func(manifest *Manifest) {
			manifest.Image, manifest.RevokedBuilds = image, revoked
			for key, file := range map[string]struct {
				name string
				body []byte
			}{
				"compatibility":    {"compatibility.json", compatibility},
				"walnutcms_deploy": {"walnutcms_deploy.tar.gz", []byte("deployment bundle")},
				"helm_chart":       {"walnutcms-chart.tgz", []byte("chart")},
			} {
				path, digest := "/releases/"+version+"/"+file.name, sha256.Sum256(file.body)
				service.files[path] = file.body
				manifest.Artifacts[key] = Artifact{Filename: file.name, URL: service.URL + path, Size: int64(len(file.body)), SHA256: hex.EncodeToString(digest[:])}
			}
		})
		service.point("stable", version)
	}
	publish("v2.0.0")
	publish("v2.0.1", RevokedBuild{Version: "v2.0.0", Reason: "withdrawn"})

	agent, log := composeInstallation(t, "", "v2.0.0")
	agent.config.CurrentVersion, agent.config.PublicKey = "v2.0.0", service.public
	agent.fetcher = ManifestFetcher{BaseURL: service.URL, PublicKey: service.public, AllowInsecure: true}
	log.replies = map[string]string{"walnutcms version": "WalnutCMS v2.0.0\ncommit: commit\n", "sha256:id": `["` + image + `"]`}
	for _, role := range []string{"api", "worker"} {
		log.replies["--quiet "+role] = role + "-1\n"
		log.replies["inspect "+role+"-1"] = `[{"Image":"sha256:id","State":{"Running":true},"Config":{"Labels":{
			"com.docker.compose.project":"walnutcms","com.docker.compose.service":"` + role + `"}}}]`
	}

	if _, _, _, err := agent.fetchReleaseBundle(ctx, "v2.0.0"); err == nil || !strings.Contains(err.Error(), "release revoked") {
		t.Fatalf("a revoked release can be installed: %v", err)
	}
	if _, _, _, err := agent.fetchReleaseBundle(ctx, "v2.0.1"); err != nil {
		t.Fatalf("the fixed release cannot be installed: %v", err)
	}
	if err := agent.ensureCurrentReleaseRecorded(ctx, db); err != nil {
		t.Fatalf("an update cannot be planned: %v", err)
	}
	backUp := func() RecoveryPoint {
		t.Helper()
		point := RecoveryPoint{OperationID: "operation"}
		plan := RollbackPlan{SourceVersion: "v2.0.0", SourceCommit: "commit", Deployment: DeploymentSnapshot{Image: image}}
		if err := agent.snapshotReleaseArtifacts(ctx, db, t.TempDir(), plan, &point); err != nil {
			t.Fatalf("the running release cannot be backed up: %v", err)
		}
		return point
	}
	if point := backUp(); len(point.MissingReleaseArtifacts) != 0 {
		t.Fatalf("the backup lacks %v", point.MissingReleaseArtifacts)
	}

	// The same holds while the release service is down.
	service.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	if point := backUp(); len(point.MissingReleaseArtifacts) != 2 {
		t.Fatalf("an outage was not recorded: %v", point.MissingReleaseArtifacts)
	}
}
