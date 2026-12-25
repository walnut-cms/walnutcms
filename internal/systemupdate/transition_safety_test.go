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
	"github.com/walnut-cms/walnutcms/internal/releasecompat"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func transitionFixture(t *testing.T) (*Agent, TransitionRecord) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	bundle := releasecompat.Bundle{SchemaVersion: 1, SourceVersion: "v2.0.0", SourceBuildCommit: "target", MigrationHead: 20, SchemaContract: 1, Migrations: []releasecompat.Migration{{ID: 20, SHA256: strings.Repeat("a", 64)}}}
	body, _ := json.Marshal(bundle)
	digest := sha256.Sum256(body)
	manifest, _ := json.Marshal(Manifest{Version: "v2.0.0", Artifacts: map[string]Artifact{"compatibility": {SHA256: hex.EncodeToString(digest[:])}}})
	plan := RollbackPlan{ID: strings.Repeat("a", 32), Action: "rollback", ActorID: "admin", SourceVersion: "v2.1.0", TargetVersion: "v2.0.0", TargetCommit: "target", TargetHead: 20, ExpiresAt: time.Now().Add(time.Hour)}
	plan.Digest = rollbackPlanDigest(plan)
	agent := &Agent{config: AgentConfig{StateDir: t.TempDir(), PublicKey: public, CurrentVersion: plan.SourceVersion}, status: Status{Supported: true, CurrentVersion: plan.SourceVersion}}
	return agent, TransitionRecord{Plan: plan, ManifestBody: manifest, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(private, manifest)), CompatibilityBody: body}
}

func TestEveryDurableCheckpointSurvivesRestartWithoutReset(t *testing.T) {
	for _, phase := range []string{"staged", "fenced", "protected", "migrating", "migrated", "activating", "verifying", "verified", "preparing_restore", "restore_review", "restore_fenced", "restore_protected", "restore_activating", "restore_verifying", "restore_verified"} {
		t.Run(phase, func(t *testing.T) {
			agent, record := transitionFixture(t)
			if err := agent.saveTransition(&record, phase); err != nil {
				t.Fatal(err)
			}
			record.LastError = "interrupted"
			if err := agent.saveTransition(&record, phase); err != nil {
				t.Fatal(err)
			}
			restarted := &Agent{config: agent.config}
			got, err := restarted.loadTransition(record.Plan.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Phase != phase || got.LastError != "interrupted" || got.Plan.Digest != record.Plan.Digest {
				t.Fatalf("checkpoint lost: %+v", got)
			}
		})
	}
}

func TestOperationRejectsTamperedPlanSignatureAndUnknownPhase(t *testing.T) {
	agent, record := transitionFixture(t)
	for _, change := range []func(*TransitionRecord){func(r *TransitionRecord) { r.Plan.TargetVersion = "v1.0.0" }, func(r *TransitionRecord) { r.Signature = "invalid" }, func(r *TransitionRecord) { r.Phase = "reopen_anyway" }} {
		copy := record
		copy.Phase = "staged"
		change(&copy)
		if err := agent.saveTransition(&copy, copy.Phase); err != nil {
			t.Fatal(err)
		}
		if _, err := agent.loadTransition(copy.Plan.ID); err == nil {
			t.Fatal("tampered checkpoint accepted")
		}
	}
}

func TestDuplicateApplyCannotResetAnInterruptedOperation(t *testing.T) {
	agent, record := transitionFixture(t)
	if err := agent.saveTransition(&record, "migrating"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(agent.config.StateDir, "plans"), 0700); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(record.Plan)
	if err := writePrivateState(filepath.Join(agent.config.StateDir, "plans", record.Plan.ID+".json"), body); err != nil {
		t.Fatal(err)
	}
	request, _ := json.Marshal(rollbackApplyRequest{PlanID: record.Plan.ID, Digest: record.Plan.Digest, ActorID: record.Plan.ActorID})
	response := httptest.NewRecorder()
	agent.Handler().ServeHTTP(response, httptest.NewRequest("POST", "/v1/rollback/apply", bytes.NewReader(request)))
	if response.Code != 409 || !strings.Contains(response.Body.String(), "operation_resume_required") {
		t.Fatalf("%d %s", response.Code, response.Body)
	}
	got, err := agent.loadTransition(record.Plan.ID)
	if err != nil || got.Phase != "migrating" {
		t.Fatalf("existing checkpoint changed: %v", err)
	}
}

func TestRestoreCancelOnlyBeforeConfirmationPreservesCandidate(t *testing.T) {
	for _, confirmed := range []bool{false, true} {
		agent, record := transitionFixture(t)
		record.Plan.Action = "restore"
		record.Plan.Digest = rollbackPlanDigest(record.Plan)
		record.Restore = &RestoreCandidate{DatabaseURL: "postgres://private/candidate", TimelineID: "isolated", ReviewDigest: "review"}
		if confirmed {
			now := time.Now()
			record.Restore.ConfirmedAt = &now
		}
		if err := agent.saveTransition(&record, "restore_review"); err != nil {
			t.Fatal(err)
		}
		agent.status.Phase = PhaseRestoreReview
		agent.status.OperationID = record.Plan.ID
		body, _ := json.Marshal(map[string]string{"operation_id": record.Plan.ID, "actor_id": "admin"})
		response := httptest.NewRecorder()
		agent.Handler().ServeHTTP(response, httptest.NewRequest("POST", "/v1/recovery/cancel", bytes.NewReader(body)))
		got, err := agent.loadTransition(record.Plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		if confirmed {
			if response.Code != 409 || got.Phase != "restore_review" {
				t.Fatal("confirmed restore canceled")
			}
		} else if response.Code != 200 || got.Phase != "canceled" || got.Restore.DatabaseURL != record.Restore.DatabaseURL || agent.status.Phase != PhaseIdle {
			t.Fatalf("cancel lost candidate: %d %+v", response.Code, got)
		}
	}
}

func TestProgressCredentialIsScopedExpiredAndDoesNotLeakRestoreSecrets(t *testing.T) {
	agent, record := transitionFixture(t)
	record.Restore = &RestoreCandidate{DatabaseURL: "postgres://secret:password@host/private"}
	if err := agent.saveTransition(&record, "restore_review"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id     string
		expiry int64
		want   int
	}{{record.Plan.ID, time.Now().Add(time.Hour).Unix(), 200}, {strings.Repeat("b", 32), time.Now().Add(time.Hour).Unix(), 401}, {record.Plan.ID, time.Now().Add(-time.Hour).Unix(), 401}} {
		token, err := agent.progressToken(tc.id, tc.expiry)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "/progress/"+record.Plan.ID+"/status", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		agent.ProgressHandler().ServeHTTP(response, req)
		if response.Code != tc.want || strings.Contains(response.Body.String(), "password") {
			t.Fatalf("status credential: %d %s", response.Code, response.Body)
		}
	}
}

func TestKubernetesStopIsIdempotentAndWaitsForPods(t *testing.T) {
	calls := 0
	agent := &Agent{config: AgentConfig{Deployment: DeploymentConfig{Mode: "kubernetes", Namespace: "cms", HelmRelease: "cms", APIDeployment: "cms-api", WorkerDeployment: "cms-worker"}, RunCommand: func(_ context.Context, _ []string, _ []byte, name string, args ...string) ([]byte, error) {
		command := strings.Join(args, " ")
		if name != "kubectl" {
			t.Fatalf("unexpected command %s", name)
		}
		if strings.Contains(command, "get deployment") {
			return []byte(`{"metadata":{"annotations":{"meta.helm.sh/release-name":"cms","meta.helm.sh/release-namespace":"cms"}},"spec":{"selector":{"matchLabels":{"app":"cms"}}}}`), nil
		}
		if strings.Contains(command, "get hpa") || strings.Contains(command, "get pods") {
			calls++
			return []byte(`{"items":[]}`), nil
		}
		if strings.Contains(command, "scale deployment") {
			return nil, nil
		}
		return nil, errors.New("unexpected kubectl command")
	}}}
	for range 2 {
		if err := agent.stopDeployment(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 6 {
		t.Fatalf("stop did not verify both workloads on every resume: %d", calls)
	}
}

func TestPayloadCorruptionBlocksActivation(t *testing.T) {
	agent, record := transitionFixture(t)
	root := filepath.Join(agent.config.StateDir, "staging", record.Plan.ID)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "target-walnutcms")
	if err := os.WriteFile(path, []byte("verified"), 0600); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("verified"))
	record.Payload = ReleasePayload{OperationID: record.Plan.ID, Version: record.Plan.TargetVersion, Commit: record.Plan.TargetCommit, Binary: path, SHA256: hex.EncodeToString(hash[:])}
	if err := agent.verifyPayload(record); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := agent.verifyPayload(record); err == nil {
		t.Fatal("changed artifact accepted")
	}
	// Once the release runs, its staged files are no longer needed.
	record.Phase = "verifying"
	if err := agent.verifyPayload(record); err != nil {
		t.Fatalf("an installed release still depends on its staged files: %v", err)
	}
}

func TestDeploymentBundleCorruptionBlocksActivation(t *testing.T) {
	agent, record := transitionFixture(t)
	agent.config.Deployment.Mode = "compose"
	image := testComposeImage + "@sha256:" + strings.Repeat("a", 64)
	digest := sha256.Sum256([]byte("verified"))
	var manifest Manifest
	if err := json.Unmarshal(record.ManifestBody, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.Image = image
	manifest.Artifacts["walnutcms_deploy"] = Artifact{SHA256: hex.EncodeToString(digest[:])}
	record.ManifestBody, _ = json.Marshal(manifest)
	root := filepath.Join(agent.config.StateDir, "staging", record.Plan.ID)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(root, "walnutcms_deploy.tar.gz")
	record.Payload = ReleasePayload{OperationID: record.Plan.ID, Version: record.Plan.TargetVersion, Commit: record.Plan.TargetCommit, Image: image, DeployBundle: bundle}

	if err := agent.verifyPayload(record); err == nil {
		t.Fatal("a missing deployment bundle was accepted")
	}
	for body, valid := range map[string]bool{"changed": false, "verified": true} {
		if err := os.WriteFile(bundle, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if err := agent.verifyPayload(record); (err == nil) != valid {
			t.Fatalf("%s deployment bundle: %v", body, err)
		}
	}
}

func TestSecurityPolicyRequiresSignature(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	body, _ := json.Marshal(Manifest{Version: "v2.2.0", RevokedBuilds: []RevokedBuild{{Version: "v2.0.0", Reason: "security"}}})
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(private, body))
	fetcher := ManifestFetcher{PublicKey: public}
	if _, err := fetcher.verifySignedPolicy(body, signature); err != nil {
		t.Fatal(err)
	}
	body[3] ^= 1
	if _, err := fetcher.verifySignedPolicy(body, signature); err == nil {
		t.Fatal("tampered revocations accepted")
	}
}

func TestHelmTransitionsRequireIndependentDatabaseLifecycle(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		agent := &Agent{config: AgentConfig{Deployment: DeploymentConfig{Mode: "kubernetes", Namespace: "cms", HelmRelease: "cms"}, RunCommand: func(_ context.Context, _ []string, _ []byte, name string, args ...string) ([]byte, error) {
			if name != "helm" || strings.Join(args, " ") != "get values cms --namespace cms --all --output json" {
				t.Fatalf("unexpected command %s %v", name, args)
			}
			return json.Marshal(map[string]any{"postgresql": map[string]bool{"enabled": enabled}})
		}}}
		_, err := agent.managedHelmValues(context.Background())
		if (err != nil) != enabled {
			t.Fatalf("bundled database=%v: %v", enabled, err)
		}
	}
}
