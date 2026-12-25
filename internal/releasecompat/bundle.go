package releasecompat

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/releaseversion"
)

const BundleSchema = 1

type Migration struct {
	ID     int64  `json:"id"`
	SHA256 string `json:"sha256"`
	// BreaksOlderReleases marks a migration reviewed as unusable by releases
	// that predate it. Applying it raises the database's rollback floor.
	BreaksOlderReleases bool `json:"breaks_older_releases,omitempty"`
}

// DataMigration is a registered transformation. It runs right after its
// required schema migration and before any later schema migration.
type DataMigration struct {
	ID             string `json:"id"`
	RequiredSchema int64  `json:"required_schema"`
}

// Bundle is a release's compatibility metadata. Its digest is covered by the
// signed update manifest, and the controller keeps a copy for every release
// installed on a database.
type Bundle struct {
	DataMigrations           []DataMigration     `json:"data_migrations,omitempty"`
	FeatureActivations       []FeatureActivation `json:"feature_activations,omitempty"`
	SchemaVersion            int                 `json:"schema_version"`
	SourceVersion            string              `json:"source_version"`
	SourceBuildCommit        string              `json:"source_build_commit"`
	SchemaContract           uint                `json:"schema_contract"`
	MigrationHead            int64               `json:"migration_head"`
	Migrations               []Migration         `json:"migrations"`
	ReadableDataCapabilities []string            `json:"readable_data_capabilities"`
	WritableDataCapabilities []string            `json:"writable_data_capabilities"`
	AllowedFeatures          []string            `json:"allowed_features"`
}

// Activation declares a one-way data contract commitment. It does not perform
// a lossy conversion; feature code may write its format only after this grant.
type FeatureActivation struct {
	ID              string   `json:"id"`
	Description     string   `json:"description"`
	RequiredReaders []string `json:"required_readers"`
	RequiredWriters []string `json:"required_writers"`
}

type signedManifest struct {
	Version   string `json:"version"`
	Artifacts map[string]struct {
		SHA256 string `json:"sha256"`
	} `json:"artifacts"`
}

// Verify checks the update manifest signature, confirms that the manifest
// covers this compatibility artifact, and parses it.
func Verify(manifestBody, signatureBase64, bundleBody []byte, key ed25519.PublicKey) (Bundle, error) {
	if len(key) != ed25519.PublicKeySize || len(manifestBody) == 0 || len(manifestBody) > 1<<20 {
		return Bundle{}, errors.New("release manifest is missing or oversized")
	}
	signature, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(signatureBase64)))
	if err != nil || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, manifestBody, signature) {
		return Bundle{}, errors.New("release manifest signature verification failed")
	}
	var manifest signedManifest
	if err := json.Unmarshal(manifestBody, &manifest); err != nil {
		return Bundle{}, err
	}
	artifact, exists := manifest.Artifacts["compatibility"]
	if !exists {
		return Bundle{}, errors.New("signed release has no compatibility artifact")
	}
	digest := sha256.Sum256(bundleBody)
	if hex.EncodeToString(digest[:]) != artifact.SHA256 {
		return Bundle{}, errors.New("compatibility artifact checksum differs from signed manifest")
	}
	bundle, err := Parse(bundleBody)
	if err != nil {
		return Bundle{}, err
	}
	if bundle.SourceVersion != manifest.Version {
		return Bundle{}, errors.New("compatibility artifact belongs to another release")
	}
	return bundle, nil
}

// Parse decodes and validates compatibility metadata without checking a
// signature. Use it for metadata that was verified when it was stored.
func Parse(body []byte) (Bundle, error) {
	if len(body) == 0 || len(body) > 1<<20 {
		return Bundle{}, errors.New("compatibility artifact is missing or oversized")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var bundle Bundle
	if err := decoder.Decode(&bundle); err != nil {
		return Bundle{}, err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Bundle{}, errors.New("compatibility artifact contains trailing data")
	}
	if err := bundle.Validate(); err != nil {
		return Bundle{}, err
	}
	return bundle, nil
}

func (b Bundle) Validate() error {
	if b.SchemaVersion != BundleSchema || !publishedVersion(b.SourceVersion) ||
		b.SourceBuildCommit == "" || b.SchemaContract == 0 || b.MigrationHead <= 0 {
		return errors.New("compatibility artifact identity is invalid")
	}
	if len(b.Migrations) == 0 || b.Migrations[len(b.Migrations)-1].ID != b.MigrationHead {
		return errors.New("compatibility artifact migration history is incomplete")
	}
	migrationIDs := make(map[int64]bool, len(b.Migrations))
	for i, migration := range b.Migrations {
		checksum, checksumErr := hex.DecodeString(migration.SHA256)
		if migration.ID <= 0 || checksumErr != nil || len(checksum) != sha256.Size ||
			hex.EncodeToString(checksum) != migration.SHA256 {
			return fmt.Errorf("invalid migration definition at index %d", i)
		}
		if i > 0 && b.Migrations[i-1].ID >= migration.ID {
			return errors.New("compatibility migration history is not strictly ordered")
		}
		migrationIDs[migration.ID] = true
	}
	if !sortedUnique(b.ReadableDataCapabilities) || !sortedUnique(b.WritableDataCapabilities) || !sortedUnique(b.AllowedFeatures) {
		return errors.New("release capabilities must be sorted and unique")
	}
	dataIDs := map[string]bool{}
	for _, job := range b.DataMigrations {
		if job.ID == "" || len(job.ID) > 128 || dataIDs[job.ID] || !migrationIDs[job.RequiredSchema] {
			return errors.New("invalid data migration catalog")
		}
		dataIDs[job.ID] = true
	}
	seen := make(map[string]bool)
	for _, feature := range b.FeatureActivations {
		if feature.ID == "" || feature.Description == "" || seen[feature.ID] || !sortedUnique(feature.RequiredReaders) || !sortedUnique(feature.RequiredWriters) ||
			!Covers(feature.RequiredReaders, b.ReadableDataCapabilities) || !Covers(feature.RequiredWriters, b.WritableDataCapabilities) || !Covers([]string{feature.ID}, b.AllowedFeatures) {
			return errors.New("feature activation is invalid or unsupported by its release")
		}
		seen[feature.ID] = true
	}
	return nil
}

// publishedVersion reports whether a version is a release tag as the pipeline
// publishes it, including pre-releases.
func publishedVersion(version string) bool {
	_, err := releaseversion.Parse(version)
	return err == nil && strings.HasPrefix(version, "v") && strings.TrimSpace(version) == version
}

// RollbackFloor is the newest migration in this release reviewed as breaking
// older releases, or zero.
func (b Bundle) RollbackFloor() int64 {
	var floor int64
	for _, migration := range b.Migrations {
		if migration.BreaksOlderReleases && migration.ID > floor {
			floor = migration.ID
		}
	}
	return floor
}

// Ledger is the recorded database state that decides which releases can run
// against a database. The migration receipts, not the release that happens to
// be installed, describe what has been applied.
type Ledger struct {
	MigrationCursor            int64
	Dirty                      bool
	UnresolvedWork             bool
	Receipts                   []Migration
	RollbackFloor              int64
	SchemaContract             uint
	ActiveDataCapabilities     []string
	RequiredReaderCapabilities []string
	RequiredWriterCapabilities []string
	ActiveFeatures             []string
	AppliedDataMigrations      []string
}

// Problems lists every reason the release described by b cannot run against
// the database described by l. No problems means it can run as installed:
// every migration it knows has been applied, no applied migration breaks it,
// and it understands the active data formats.
func (b Bundle) Problems(l Ledger) []string {
	var problems []string
	if l.Dirty {
		problems = append(problems, fmt.Sprintf("migration %d did not finish; repair it before changing releases", l.MigrationCursor))
	}
	if l.UnresolvedWork {
		problems = append(problems, "an interrupted migration or data transformation needs repair")
	}
	if l.MigrationCursor < b.MigrationHead {
		problems = append(problems, fmt.Sprintf("the database is at migration %d but %s needs migration %d", l.MigrationCursor, b.SourceVersion, b.MigrationHead))
	}
	if len(l.Receipts) == 0 || l.Receipts[len(l.Receipts)-1].ID != l.MigrationCursor {
		problems = append(problems, "the migration receipts do not match the database's migration position")
	}
	if len(b.Migrations) > len(l.Receipts) {
		if l.MigrationCursor >= b.MigrationHead {
			problems = append(problems, fmt.Sprintf("%s includes migrations this database never applied", b.SourceVersion))
		}
	} else {
		for i, migration := range b.Migrations {
			if migration.ID != l.Receipts[i].ID || migration.SHA256 != l.Receipts[i].SHA256 {
				problems = append(problems, fmt.Sprintf("migration %d in %s differs from the one applied to this database", migration.ID, b.SourceVersion))
				break
			}
		}
	}
	if l.RollbackFloor > b.MigrationHead {
		problems = append(problems, fmt.Sprintf("migration %d changed the database in a way releases before it cannot use", l.RollbackFloor))
	}
	if b.SchemaContract != l.SchemaContract {
		problems = append(problems, fmt.Sprintf("%s uses schema contract %d but the database uses %d", b.SourceVersion, b.SchemaContract, l.SchemaContract))
	}
	if !Covers(l.ActiveDataCapabilities, b.ReadableDataCapabilities) || !Covers(l.ActiveDataCapabilities, b.WritableDataCapabilities) ||
		!Covers(l.RequiredReaderCapabilities, b.ReadableDataCapabilities) || !Covers(l.RequiredWriterCapabilities, b.WritableDataCapabilities) {
		problems = append(problems, fmt.Sprintf("%s cannot read or write data formats that are active on this database", b.SourceVersion))
	}
	if missing := Missing(l.ActiveFeatures, b.AllowedFeatures); len(missing) != 0 {
		problems = append(problems, fmt.Sprintf("%s does not support active features: %s", b.SourceVersion, strings.Join(missing, ", ")))
	}
	for _, job := range b.DataMigrations {
		if !Covers([]string{job.ID}, l.AppliedDataMigrations) && l.MigrationCursor >= b.MigrationHead {
			problems = append(problems, fmt.Sprintf("data transformation %s has not completed", job.ID))
		}
	}
	return problems
}

func Covers(required, supported []string) bool {
	return len(Missing(required, supported)) == 0
}

func Missing(required, supported []string) []string {
	available := make(map[string]bool, len(supported))
	for _, value := range supported {
		available[value] = true
	}
	var missing []string
	for _, value := range required {
		if !available[value] {
			missing = append(missing, value)
		}
	}
	return missing
}

func sortedUnique(values []string) bool {
	return sort.SliceIsSorted(values, func(i, j int) bool { return values[i] < values[j] }) &&
		func() bool {
			for i, value := range values {
				if value == "" || (i > 0 && values[i-1] == value) {
					return false
				}
			}
			return true
		}()
}
