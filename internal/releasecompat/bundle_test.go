package releasecompat

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func migration(id int64, digit string) Migration {
	return Migration{ID: id, SHA256: strings.Repeat(digit, 64)}
}

func release(version string, migrations ...Migration) Bundle {
	return Bundle{
		SchemaVersion: 1, SourceVersion: version, SourceBuildCommit: "commit-" + version, SchemaContract: 1,
		MigrationHead: migrations[len(migrations)-1].ID, Migrations: migrations,
		ReadableDataCapabilities: []string{}, WritableDataCapabilities: []string{}, AllowedFeatures: []string{},
	}
}

func ledgerFor(migrations ...Migration) Ledger {
	return Ledger{MigrationCursor: migrations[len(migrations)-1].ID, Receipts: migrations, SchemaContract: 1}
}

func TestSignedManifestBindsCompatibilityArtifact(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	bundleBody, err := json.Marshal(release("v2.2.0", migration(20, "a"), migration(21, "b"), migration(22, "c")))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(bundleBody)
	manifestBody := []byte(`{"version":"v2.2.0","artifacts":{"compatibility":{"sha256":"` + hex.EncodeToString(digest[:]) + `"}}}`)
	signature := []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, manifestBody)))
	verified, err := Verify(manifestBody, signature, bundleBody, publicKey)
	if err != nil {
		t.Fatalf("verify signed release metadata: %v", err)
	}
	if verified.MigrationHead != 22 {
		t.Fatalf("unexpected migration head %d", verified.MigrationHead)
	}
	if _, err := Verify(manifestBody, signature, append(bundleBody, ' '), publicKey); err == nil {
		t.Fatal("modified compatibility artifact was accepted")
	}
	tamperedManifest := append([]byte(nil), manifestBody...)
	tamperedManifest[12] ^= 1
	if _, err := Verify(tamperedManifest, signature, bundleBody, publicKey); err == nil {
		t.Fatal("modified manifest was accepted")
	}
}

func TestParseRejectsUnknownFieldsAndDataMigrationsWithoutSchema(t *testing.T) {
	bundle := release("v2.1.0", migration(20, "a"), migration(21, "b"))
	body, _ := json.Marshal(bundle)
	if _, err := Parse(body); err != nil {
		t.Fatalf("valid metadata was rejected: %v", err)
	}
	if _, err := Parse([]byte(strings.Replace(string(body), `{`, `{"certified_targets":[],`, 1))); err == nil {
		t.Fatal("metadata with an unknown field was accepted")
	}
	bundle.DataMigrations = []DataMigration{{ID: "backfill", RequiredSchema: 99}}
	body, _ = json.Marshal(bundle)
	if _, err := Parse(body); err == nil {
		t.Fatal("a data migration after an unknown schema migration was accepted")
	}
}

// 2.0 -> 2.1 -> rollback to 2.0 -> 2.2: rollback keeps M21, and 2.2 accepts
// the database because its catalog already contains M21.
func TestForwardOnlyUpgradeRollbackUpgradeCycle(t *testing.T) {
	m20, m21, m22 := migration(20, "a"), migration(21, "b"), migration(22, "c")
	v20, v21, v22 := release("v2.0.0", m20), release("v2.1.0", m20, m21), release("v2.2.0", m20, m21, m22)

	afterUpgradeTo21 := ledgerFor(m20, m21)
	if problems := v21.Problems(afterUpgradeTo21); len(problems) != 0 {
		t.Fatalf("2.1 cannot run after its own upgrade: %v", problems)
	}
	if problems := v20.Problems(afterUpgradeTo21); len(problems) != 0 {
		t.Fatalf("rollback to 2.0 blocked by an additive migration: %v", problems)
	}
	if problems := v22.Problems(afterUpgradeTo21); len(problems) == 0 {
		t.Fatal("2.2 was allowed to run before M22 was applied")
	}
	afterUpgradeTo22 := ledgerFor(m20, m21, m22)
	for _, target := range []Bundle{v20, v21, v22} {
		if problems := target.Problems(afterUpgradeTo22); len(problems) != 0 {
			t.Fatalf("%s blocked after 2.2 upgrade: %v", target.SourceVersion, problems)
		}
	}
}

func TestBreakingMigrationRaisesTheRollbackFloor(t *testing.T) {
	m20, m21 := migration(20, "a"), migration(21, "b")
	m21.BreaksOlderReleases = true
	v20, v21 := release("v2.0.0", m20), release("v2.1.0", m20, m21)
	if v21.RollbackFloor() != 21 {
		t.Fatalf("rollback floor = %d", v21.RollbackFloor())
	}
	ledger := ledgerFor(m20, m21)
	ledger.RollbackFloor = v21.RollbackFloor()
	if problems := v20.Problems(ledger); len(problems) != 1 || !strings.Contains(problems[0], "migration 21") {
		t.Fatalf("rollback past a breaking migration was not explained: %v", problems)
	}
	if problems := v21.Problems(ledger); len(problems) != 0 {
		t.Fatalf("the release that introduced the floor is blocked: %v", problems)
	}
}

// A hotfix published after a newer release remains installable on a database
// that was rolled back from that newer release.
func TestHotfixAfterRollbackIsEvaluatedFromTheDatabase(t *testing.T) {
	m20, m21, m22 := migration(20, "a"), migration(21, "b"), migration(22, "c")
	hotfix := release("v2.1.1", m20, m21)
	if problems := hotfix.Problems(ledgerFor(m20, m21, m22)); len(problems) != 0 {
		t.Fatalf("hotfix blocked: %v", problems)
	}
}

func TestDivergentHistoryAndActiveFormatsBlockARelease(t *testing.T) {
	m20, m21 := migration(20, "a"), migration(21, "b")
	edited := release("v2.1.0", m20, migration(21, "d"))
	if problems := edited.Problems(ledgerFor(m20, m21)); len(problems) != 1 {
		t.Fatalf("an edited migration was accepted: %v", problems)
	}
	v20 := release("v2.0.0", m20)
	ledger := ledgerFor(m20, m21)
	ledger.ActiveFeatures = []string{"structured_blocks"}
	ledger.RequiredReaderCapabilities = []string{"blocks.v2"}
	if problems := v20.Problems(ledger); len(problems) != 2 {
		t.Fatalf("active one-way formats were not reported: %v", problems)
	}
	v20.DataMigrations = []DataMigration{{ID: "backfill_titles", RequiredSchema: 20}}
	ledger = ledgerFor(m20, m21)
	if problems := v20.Problems(ledger); len(problems) != 1 || !strings.Contains(problems[0], "backfill_titles") {
		t.Fatalf("an incomplete data transformation was not reported: %v", problems)
	}
	ledger.AppliedDataMigrations = []string{"backfill_titles"}
	ledger.Dirty = true
	if problems := v20.Problems(ledger); len(problems) != 1 || !strings.Contains(problems[0], "did not finish") {
		t.Fatalf("a dirty migration was not reported: %v", problems)
	}
}

func TestCompatibilityMetadataAcceptsEveryPublishedVersion(t *testing.T) {
	for _, version := range []string{"v2.3.0", "v2.3.0-alpha.1", "v2.3.0-beta.1", "v2.3.0-rc.2"} {
		if err := release(version, migration(20, "a")).Validate(); err != nil {
			t.Errorf("%s: %v", version, err)
		}
	}
	for _, version := range []string{"", "2.3.0", " v2.3.0", "v2.3", "v2.3.0-nightly", "development"} {
		if err := release(version, migration(20, "a")).Validate(); err == nil {
			t.Errorf("accepted %q", version)
		}
	}
}
