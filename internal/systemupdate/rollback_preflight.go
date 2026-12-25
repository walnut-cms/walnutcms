package systemupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"sort"
	"time"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/releasecompat"
	"github.com/walnut-cms/walnutcms/internal/releaseversion"
	"gorm.io/gorm"
)

type RollbackTarget struct {
	Version         string   `json:"version"`
	BuildCommit     string   `json:"build_commit"`
	Eligible        bool     `json:"eligible"`
	BlockingReasons []string `json:"blocking_reasons"`
}

type RollbackTargets struct {
	CurrentVersion string           `json:"current_version"`
	MigrationHead  int64            `json:"migration_head"`
	SchemaContract uint             `json:"schema_contract"`
	Generation     int64            `json:"compatibility_generation"`
	Targets        []RollbackTarget `json:"targets"`
	Unavailable    string           `json:"unavailable,omitempty"`
}

// RollbackPlan binds an administrator's confirmation to a signed artifact and
// a specific database timeline. The executor revalidates every field after
// writes have drained; this object is never itself evidence of compatibility.
type RollbackPlan struct {
	RecoveryPointID     string             `json:"recovery_point_id,omitempty"`
	RecoveryCreatedAt   *time.Time         `json:"recovery_created_at,omitempty"`
	Feature             string             `json:"feature,omitempty"`
	RemovedTargets      []string           `json:"removed_targets,omitempty"`
	Action              string             `json:"action,omitempty"`
	Deployment          DeploymentSnapshot `json:"deployment"`
	UnavailableFeatures []string           `json:"unavailable_features"`
	ID                  string             `json:"id"`
	ActorID             string             `json:"actor_id"`
	SourceVersion       string             `json:"source_version"`
	SourceCommit        string             `json:"source_commit"`
	TargetVersion       string             `json:"target_version"`
	TargetCommit        string             `json:"target_commit"`
	TargetHead          int64              `json:"target_migration_head"`
	ManifestSHA256      string             `json:"manifest_sha256"`
	DatabaseID          string             `json:"database_id"`
	TimelineID          string             `json:"timeline_id"`
	MigrationHead       int64              `json:"migration_head"`
	SchemaContract      uint               `json:"schema_contract"`
	Generation          int64              `json:"compatibility_generation"`
	EstimatedAssets     int64              `json:"estimated_asset_bytes"`
	CreatedAt           time.Time          `json:"created_at"`
	ExpiresAt           time.Time          `json:"expires_at"`
	Digest              string             `json:"digest"`
}

func (a *Agent) openApplicationDatabase() (*gorm.DB, func() error, error) {
	databaseURL, err := readEnvironmentValue(a.config.NativeEnvFile, "DATABASE_URL")
	if err != nil {
		return nil, nil, err
	}
	db, err := database.OpenWithPool(context.Background(), databaseURL, 2, 1, time.Minute, time.Minute)
	if err != nil {
		return nil, nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, nil, err
	}
	return db, sqlDB.Close, nil
}

// installedReleases returns the release history recorded on this database,
// newest version first. Each entry's metadata was verified against its signed
// manifest when the release was installed.
func installedReleases(db *gorm.DB) ([]releasecompat.Bundle, error) {
	var records []models.TrustedReleaseManifest
	if err := db.Find(&records).Error; err != nil {
		return nil, fmt.Errorf("read installed release history: %w", err)
	}
	releases := make([]releasecompat.Bundle, 0, len(records))
	for _, record := range records {
		bundle, err := releasecompat.Parse([]byte(record.CompatibilityBody))
		if err != nil || bundle.SourceVersion != record.ReleaseVersion {
			return nil, fmt.Errorf("installed release %s has invalid compatibility metadata", record.ReleaseVersion)
		}
		releases = append(releases, bundle)
	}
	sort.Slice(releases, func(i, j int) bool {
		comparison, _ := releaseversion.Compare(releases[i].SourceVersion, releases[j].SourceVersion)
		return comparison > 0
	})
	return releases, nil
}

func installedRelease(db *gorm.DB, version string) (releasecompat.Bundle, bool, error) {
	releases, err := installedReleases(db)
	if err != nil {
		return releasecompat.Bundle{}, false, err
	}
	for _, release := range releases {
		if release.SourceVersion == version {
			return release, true, nil
		}
	}
	return releasecompat.Bundle{}, false, nil
}

func (a *Agent) fetchRollbackBundle(ctx context.Context, version string) (Manifest, releasecompat.Bundle, error) {
	manifest, bundle, _, err := a.fetchReleaseBundle(ctx, version)
	return manifest, bundle, err
}

// fetchReleaseBundle fetches a release to install, with its verified
// compatibility artifact bytes, unless the release policy rules it out.
func (a *Agent) fetchReleaseBundle(ctx context.Context, version string) (Manifest, releasecompat.Bundle, []byte, error) {
	manifest, bundle, body, err := a.fetchSignedRelease(ctx, version)
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	if err := a.checkReleasePolicy(ctx, manifest, bundle.SourceBuildCommit); err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	return manifest, bundle, body, nil
}

// fetchSignedRelease fetches a release and verifies its signature, but not
// whether it may be installed. Only use it for the running release: a revoked
// one still has to be backed up and recorded for the installation to leave it.
func (a *Agent) fetchSignedRelease(ctx context.Context, version string) (Manifest, releasecompat.Bundle, []byte, error) {
	manifest, err := a.fetcher.FetchVersion(ctx, version)
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	artifact, found := manifest.Artifacts["compatibility"]
	if !found || artifact.Size > 1<<20 {
		return Manifest{}, releasecompat.Bundle{}, nil, errors.New("target release has no bounded compatibility artifact")
	}
	client, err := a.fetcher.client()
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	body, err := fetchBounded(ctx, client, artifact.URL, artifact.Size)
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	bundle, err := a.verifyReleaseBundle(manifest, body, version)
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	return manifest, bundle, body, nil
}

// verifyReleaseBundle authenticates a release's compatibility artifact against
// its signed manifest, wherever the bytes came from.
func (a *Agent) verifyReleaseBundle(manifest Manifest, compatibility []byte, version string) (releasecompat.Bundle, error) {
	artifact, found := manifest.Artifacts["compatibility"]
	if !found || artifact.Size > 1<<20 {
		return releasecompat.Bundle{}, errors.New("target release has no bounded compatibility artifact")
	}
	bundle, err := releasecompat.Verify(manifest.SignedBody, []byte(manifest.SignatureBase64), compatibility, a.config.PublicKey)
	if err != nil || bundle.SourceVersion != version {
		return releasecompat.Bundle{}, errors.New("target release compatibility artifact is invalid")
	}
	if _, found := manifest.Artifacts["walnutcms_linux_"+runtime.GOARCH]; a.deploymentMode() == "native" && !found {
		return releasecompat.Bundle{}, errors.New("target release has no binary for this host")
	}
	return bundle, nil
}

// rollbackTargets lists the older releases recorded on this database and
// whether each can run against it now. It only reads: no network and no
// writes. Planning a rollback repeats every check with freshly verified
// artifacts, and also accepts releases that were never installed here.
func (a *Agent) rollbackTargets(ctx context.Context) (RollbackTargets, error) {
	db, closeDB, err := a.openApplicationDatabase()
	if err != nil {
		return RollbackTargets{}, err
	}
	defer closeDB()
	db = db.WithContext(ctx)
	ledger, state, err := database.LoadCompatibilityLedger(db)
	if err != nil {
		return RollbackTargets{}, err
	}
	result := RollbackTargets{
		CurrentVersion: a.config.CurrentVersion, MigrationHead: ledger.MigrationCursor,
		SchemaContract: state.SchemaContract, Generation: state.Generation,
		Targets: []RollbackTarget{},
	}
	if err := checkNoPendingRecovery(db); err != nil {
		result.Unavailable = err.Error()
		return result, nil
	}
	releases, err := installedReleases(db)
	if err != nil {
		result.Unavailable = err.Error()
		return result, nil
	}
	recoveryErr := recoveryConfigurationError(a.config.NativeEnvFile)
	for _, release := range releases {
		comparison, compareErr := releaseversion.Compare(release.SourceVersion, a.config.CurrentVersion)
		if compareErr != nil || comparison >= 0 {
			continue
		}
		item := RollbackTarget{Version: release.SourceVersion, BuildCommit: release.SourceBuildCommit, BlockingReasons: release.Problems(ledger)}
		if item.BlockingReasons == nil {
			item.BlockingReasons = []string{}
		}
		if recoveryErr != nil {
			item.BlockingReasons = append(item.BlockingReasons, recoveryErr.Error())
		}
		item.Eligible = len(item.BlockingReasons) == 0
		result.Targets = append(result.Targets, item)
	}
	if len(result.Targets) == 0 {
		result.Unavailable = "No earlier release is recorded on this database. Choose a published version to check it."
	}
	return result, nil
}

func checkNoPendingRecovery(db *gorm.DB) error {
	var recovery models.RestoreRecoveryState
	if err := db.First(&recovery, "id = 'global'").Error; err == nil && recovery.RecoveryRequired {
		return errors.New("an unresolved recovery operation blocks rollback")
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return nil
}

func (a *Agent) checkRollbackRecoveryPreflight(ctx context.Context, db *gorm.DB) error {
	if err := recoveryConfigurationError(a.config.NativeEnvFile); err != nil {
		return err
	}
	var state models.SchemaCompatibilityState
	if err := db.WithContext(ctx).First(&state, "id = 'global'").Error; err != nil {
		return err
	}
	scratchURL, err := a.scratchDatabaseURL(state.DatabaseID.String())
	if err != nil {
		return errors.New("a dedicated scratch-restore database is not configured")
	}
	if err := database.ValidatePostgresClientCompatibility(ctx, db); err != nil {
		return err
	}
	names := []string{"pg_dump", "pg_restore"}
	switch a.deploymentMode() {
	case "native":
		names = append(names, "systemctl")
	case "compose":
		names = append(names, "docker")
	case "kubernetes":
		names = append(names, "kubectl", "helm", "skopeo")
	}
	for _, name := range names {
		if _, err := exec.LookPath(name); err != nil {
			return fmt.Errorf("rollback requires %s on the controller host: %w", name, err)
		}
	}
	if err := a.ensureScratchDatabase(ctx, db, state.DatabaseID.String()); err != nil {
		return err
	}
	scratch, err := database.OpenWithPool(ctx, scratchURL, 1, 1, time.Minute, time.Minute)
	if err != nil {
		return fmt.Errorf("connect to the scratch-restore database: %w", err)
	}
	connection, err := scratch.DB()
	if err != nil {
		return err
	}
	defer connection.Close()
	if err := connection.PingContext(ctx); err != nil {
		return fmt.Errorf("scratch-restore database is unavailable: %w", err)
	}
	if err := checkScratchDatabase(ctx, db, scratch); err != nil {
		return err
	}
	return a.checkRecoveryCapacity(ctx, db)
}

// prepareRollbackPlan checks any older published release, whether or not it
// was installed on this database before, and binds the Super Admin's approval
// to it. The target's own signed metadata and this database's migration
// ledger decide eligibility; no separate certification is involved.
func (a *Agent) prepareRollbackPlan(ctx context.Context, version, actorID string) (RollbackPlan, error) {
	comparison, err := releaseversion.Compare(version, a.config.CurrentVersion)
	if err != nil {
		return RollbackPlan{}, err
	}
	if comparison > 0 {
		return a.prepareUpgradePlan(ctx, version, actorID)
	}
	if comparison == 0 {
		return RollbackPlan{}, errors.New("the selected version is already installed")
	}
	if actorID == "" {
		return RollbackPlan{}, errors.New("rollback approval actor is required")
	}
	manifest, targetBundle, err := a.fetchRollbackBundle(ctx, version)
	if err != nil {
		return RollbackPlan{}, err
	}
	db, closeDB, err := a.openApplicationDatabase()
	if err != nil {
		return RollbackPlan{}, err
	}
	defer closeDB()
	if err := a.ensureCurrentReleaseRecorded(ctx, db); err != nil {
		return RollbackPlan{}, err
	}
	if err := checkNoPendingRecovery(db); err != nil {
		return RollbackPlan{}, err
	}
	if err := database.CheckTargetRelease(db, targetBundle); err != nil {
		return RollbackPlan{}, fmt.Errorf("rollback to %s is unavailable: %w", version, err)
	}
	if err := a.checkRollbackRecoveryPreflight(ctx, db); err != nil {
		return RollbackPlan{}, err
	}
	if err := a.probeRecoveryStorage(ctx); err != nil {
		return RollbackPlan{}, err
	}
	ledger, state, err := database.LoadCompatibilityLedger(db)
	if err != nil {
		return RollbackPlan{}, err
	}
	var estimated int64
	if err := db.Raw(`SELECT COALESCE((SELECT sum(size_bytes) FROM assets WHERE deletion_pending = false), 0)
		+ COALESCE((SELECT sum(size_bytes) FROM asset_variants WHERE status = 'ready' AND deletion_pending = false), 0)`).Scan(&estimated).Error; err != nil {
		return RollbackPlan{}, err
	}
	id, err := randomID()
	if err != nil {
		return RollbackPlan{}, err
	}
	manifestDigest := sha256.Sum256(manifest.SignedBody)
	snapshot, err := a.deploymentIdentity(ctx)
	if err != nil || snapshot.Version != a.config.CurrentVersion || snapshot.Commit == "" {
		return RollbackPlan{}, errors.New("installed source binary identity is unavailable or changed")
	}
	now := time.Now().UTC()
	plan := RollbackPlan{
		Action: "rollback", Deployment: snapshot,
		ID: id, ActorID: actorID, SourceVersion: a.config.CurrentVersion,
		SourceCommit:  snapshot.Commit,
		TargetVersion: version, TargetCommit: targetBundle.SourceBuildCommit,
		TargetHead: targetBundle.MigrationHead, ManifestSHA256: hex.EncodeToString(manifestDigest[:]),
		DatabaseID: state.DatabaseID.String(), TimelineID: state.TimelineID.String(),
		MigrationHead: ledger.MigrationCursor, SchemaContract: state.SchemaContract,
		Generation: state.Generation, EstimatedAssets: estimated,
		CreatedAt: now, ExpiresAt: now.Add(10 * time.Minute),
		UnavailableFeatures: []string{},
	}
	plan.Deployment.ConfigurationSHA256, err = a.deploymentConfigurationDigest(ctx)
	if err != nil {
		return RollbackPlan{}, err
	}
	if current, found, err := installedRelease(db, a.config.CurrentVersion); err != nil {
		return RollbackPlan{}, err
	} else if found {
		plan.UnavailableFeatures = append(plan.UnavailableFeatures, releasecompat.Missing(current.AllowedFeatures, targetBundle.AllowedFeatures)...)
	}
	if targetBundle.MigrationHead < plan.MigrationHead {
		plan.UnavailableFeatures = append(plan.UnavailableFeatures,
			"Features added after "+version+"; their data is kept for the next upgrade",
			"Site deletion, until a newer release is installed again",
			"Removing deleted media files from storage, which resumes after the next upgrade")
	}
	plan.Digest = rollbackPlanDigest(plan)
	return plan, nil
}

func rollbackPlanDigest(plan RollbackPlan) string {
	// Each field is unambiguous because the digest is over canonical JSON with
	// the digest field omitted from its own input.
	plan.Digest = ""
	body, _ := json.Marshal(plan)
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}
