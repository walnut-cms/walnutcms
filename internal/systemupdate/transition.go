package systemupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/releasecompat"
	"github.com/walnut-cms/walnutcms/internal/services"
	"gorm.io/gorm"
)

// TransitionRecord lives outside the restored CMS database. Phase is the last
// durable checkpoint, not overwritten by failure. Every side effect between
// checkpoints is either idempotent or verified on resume before proceeding.
type TransitionRecord struct {
	CanceledBy          string            `json:"canceled_by,omitempty"`
	Restore             *RestoreCandidate `json:"restore,omitempty"`
	Plan                RollbackPlan      `json:"plan"`
	Phase               string            `json:"phase"`
	Payload             ReleasePayload    `json:"payload"`
	ManifestBody        []byte            `json:"manifest_body"`
	Signature           string            `json:"signature"`
	CompatibilityBody   []byte            `json:"compatibility_body"`
	RecoveryPointID     string            `json:"recovery_point_id,omitempty"`
	ActivatedGeneration int64             `json:"activated_generation,omitempty"`
	LastError           string            `json:"last_error,omitempty"`
	UpdatedAt           time.Time         `json:"updated_at"`
}

// ResumeOperation is available to the controller operator when the CMS cannot
// authenticate users. It never resets the phase or silently chooses a restore.
func (a *Agent) ResumeOperation(ctx context.Context, id string) error {
	record, err := a.loadTransition(id)
	if err != nil {
		return err
	}
	if record.Phase == "complete" || record.Phase == "canceled" {
		return errors.New("operation is already closed")
	}
	jobID, err := randomID()
	if err != nil {
		return err
	}
	a.mu.Lock()
	if a.status.Active() {
		a.mu.Unlock()
		return errors.New("a controller operation is already running")
	}
	a.status = Status{Supported: true, InstallationMode: a.deploymentMode(), CurrentVersion: record.Plan.SourceVersion, LatestVersion: record.Plan.TargetVersion, Action: record.Plan.Action,
		OperationID: id, JobID: jobID, Phase: PhaseStaging, Message: "Resuming the preserved operation"}
	err = a.persistLocked()
	a.mu.Unlock()
	if err != nil {
		return err
	}
	err = a.executeTransition(ctx, record.Plan, jobID)
	if err != nil {
		a.fail(jobID, err)
	}
	a.restartIfControllerReplaced()
	return err
}

func (a *Agent) transitionPath(id string) string {
	return filepath.Join(a.config.StateDir, "operations", id+".json")
}

func (a *Agent) saveTransition(record *TransitionRecord, phase string) error {
	if record.Phase != phase {
		record.LastError = ""
	}
	record.Phase = phase
	record.UpdatedAt = time.Now().UTC()
	body, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(a.transitionPath(record.Plan.ID)), 0700); err != nil {
		return err
	}
	return writePrivateState(a.transitionPath(record.Plan.ID), body)
}

func (a *Agent) loadTransition(id string) (TransitionRecord, error) {
	var record TransitionRecord
	if !validOperationID(id) {
		return record, errors.New("invalid operation ID")
	}
	body, err := os.ReadFile(a.transitionPath(id))
	if err != nil {
		return record, err
	}
	if err = json.Unmarshal(body, &record); err != nil {
		return record, err
	}
	if record.Plan.ID != id || record.Plan.Digest != rollbackPlanDigest(record.Plan) {
		return record, errors.New("operation plan integrity check failed")
	}
	validPhases := map[string]bool{"planned": true, "staged": true, "fenced": true, "protected": true, "migrating": true, "migrated": true, "activating": true, "verifying": true, "verified": true, "complete": true, "preparing_restore": true, "restore_review": true, "restore_fenced": true, "restore_protected": true, "restore_activating": true, "restore_verifying": true, "restore_verified": true, "canceled": true}
	if !validPhases[record.Phase] {
		return record, errors.New("unknown durable operation checkpoint")
	}
	if record.Phase != "planned" {
		if _, err := releasecompat.Verify(record.ManifestBody, []byte(record.Signature), record.CompatibilityBody, a.config.PublicKey); err != nil {
			return record, err
		}
	}
	return record, nil
}

func (a *Agent) prepareUpgradePlan(ctx context.Context, version, actor string) (RollbackPlan, error) {
	return a.prepareTransitionPlan(ctx, version, actor, false)
}

// prepareTransitionPlan builds a plan to move to version. With
// allowInstalledRelease, an unreachable release service falls back to the
// signed copy of version recorded on this database (restores re-plan the
// running release and must not depend on the service).
func (a *Agent) prepareTransitionPlan(ctx context.Context, version, actor string, allowInstalledRelease bool) (RollbackPlan, error) {
	if actor == "" {
		return RollbackPlan{}, errors.New("approval actor is required")
	}
	db, closeDB, err := a.openApplicationDatabase()
	if err != nil {
		return RollbackPlan{}, err
	}
	defer closeDB()
	if err := a.ensureCurrentReleaseRecorded(ctx, db); err != nil {
		return RollbackPlan{}, err
	}
	var manifest Manifest
	var bundle releasecompat.Bundle
	if allowInstalledRelease {
		manifest, bundle, _, _, err = a.runningReleaseBundle(ctx, db, version)
	} else {
		manifest, bundle, err = a.fetchRollbackBundle(ctx, version)
	}
	if err != nil {
		return RollbackPlan{}, err
	}
	if err := checkTargetDependencies(db, manifest, a.config.CurrentVersion); err != nil {
		return RollbackPlan{}, err
	}
	if err := a.checkRollbackRecoveryPreflight(ctx, db); err != nil {
		return RollbackPlan{}, err
	}
	if err := a.probeRecoveryStorage(ctx); err != nil {
		return RollbackPlan{}, err
	}
	var state models.SchemaCompatibilityState
	if err := db.First(&state, "id = 'global'").Error; err != nil {
		return RollbackPlan{}, err
	}
	var cursor struct {
		Version int64
		Dirty   bool
	}
	if err := db.Raw("SELECT version, dirty FROM schema_migrations LIMIT 1").Scan(&cursor).Error; err != nil {
		return RollbackPlan{}, err
	}
	if cursor.Dirty {
		return RollbackPlan{}, errors.New("dirty migration blocks upgrade planning")
	}
	if err := checkUpgradeCatalog(db, bundle, cursor.Version, state); err != nil {
		return RollbackPlan{}, err
	}
	snapshot, err := a.deploymentIdentity(ctx)
	if err != nil {
		return RollbackPlan{}, err
	}
	snapshot.ConfigurationSHA256, err = a.deploymentConfigurationDigest(ctx)
	if err != nil {
		return RollbackPlan{}, err
	}
	if snapshot.Version != a.config.CurrentVersion {
		return RollbackPlan{}, errors.New("installed release changed; refresh controller status")
	}
	id, err := randomID()
	if err != nil {
		return RollbackPlan{}, err
	}
	digest := sha256.Sum256(manifest.SignedBody)
	plan := RollbackPlan{Action: "upgrade", ID: id, ActorID: actor, SourceVersion: snapshot.Version, SourceCommit: snapshot.Commit,
		TargetVersion: version, TargetCommit: bundle.SourceBuildCommit, TargetHead: bundle.MigrationHead, ManifestSHA256: hex.EncodeToString(digest[:]),
		DatabaseID: state.DatabaseID.String(), TimelineID: state.TimelineID.String(), MigrationHead: cursor.Version, SchemaContract: state.SchemaContract,
		Generation: state.Generation, Deployment: snapshot, CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(10 * time.Minute)}
	if cursor.Version > bundle.MigrationHead {
		if err := database.CheckTargetRelease(db, bundle); err != nil {
			return RollbackPlan{}, err
		}
	}
	plan.Digest = rollbackPlanDigest(plan)
	return plan, nil
}

func checkUpgradeCatalog(db *gorm.DB, bundle releasecompat.Bundle, head int64, state models.SchemaCompatibilityState) error {
	var receipts []models.MigrationReceipt
	if err := db.Order("migration_id").Find(&receipts).Error; err != nil {
		return err
	}
	count := len(receipts)
	if len(bundle.Migrations) < count {
		count = len(bundle.Migrations)
	}
	if count == 0 || receipts[len(receipts)-1].MigrationID != head {
		return errors.New("actual migration ledger is incomplete")
	}
	for i := 0; i < count; i++ {
		if bundle.Migrations[i].ID != receipts[i].MigrationID || bundle.Migrations[i].SHA256 != receipts[i].SHA256 {
			return errors.New("release migration history diverges from the database")
		}
	}
	var unresolved int64
	if err := db.Model(&models.MigrationAttempt{}).Where("status IN ?", []string{"running", "needs_repair"}).Count(&unresolved).Error; err != nil {
		return err
	}
	if unresolved != 0 {
		return errors.New("unresolved migration attempts block transition")
	}
	if err := db.Model(&models.DataMigrationProgress{}).Where("status <> ?", "applied").Count(&unresolved).Error; err != nil {
		return err
	}
	if unresolved != 0 {
		return errors.New("unfinished data transformations require repair before planning another release")
	}
	if !releasecompat.Covers(state.ActiveDataCapabilities, bundle.ReadableDataCapabilities) || !releasecompat.Covers(state.ActiveDataCapabilities, bundle.WritableDataCapabilities) ||
		!releasecompat.Covers(state.RequiredReaderCapabilities, bundle.ReadableDataCapabilities) || !releasecompat.Covers(state.RequiredWriterCapabilities, bundle.WritableDataCapabilities) ||
		!releasecompat.Covers(state.ActiveFeatures, bundle.AllowedFeatures) {
		return errors.New("upgrade cannot handle the active data formats")
	}
	return nil
}

func (a *Agent) runTransition(plan RollbackPlan, jobID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
	defer cancel()
	defer a.restartIfControllerReplaced()
	if err := a.executeTransition(ctx, plan, jobID); err != nil {
		if record, loadErr := a.loadTransition(plan.ID); loadErr == nil {
			record.LastError = err.Error()
			_ = a.saveTransition(&record, record.Phase)
		}
		a.fail(jobID, err)
	}
}

func (a *Agent) executeTransition(ctx context.Context, plan RollbackPlan, jobID string) error {
	if plan.Action == "restore" {
		return a.executeRestore(ctx, plan, jobID)
	}
	lock, err := acquireInstallerLock(ctx, a.config.InstallerLockPath)
	if err != nil {
		return err
	}
	defer lock.Close()
	record, err := a.loadTransition(plan.ID)
	if errors.Is(err, os.ErrNotExist) {
		record = TransitionRecord{Plan: plan, Phase: "planned"}
		err = a.saveTransition(&record, "planned")
	}
	if err != nil {
		return err
	}
	if record.Phase == "complete" || record.Phase == "canceled" {
		return errors.New("operation is already closed")
	}
	manifest, bundle, err := a.fetchRollbackBundle(ctx, plan.TargetVersion)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(manifest.SignedBody)
	if hex.EncodeToString(digest[:]) != plan.ManifestSHA256 || bundle.SourceBuildCommit != plan.TargetCommit {
		return errors.New("signed release changed after approval")
	}
	if record.Phase == "planned" {
		record.ManifestBody = manifest.SignedBody
		record.Signature = manifest.SignatureBase64
		artifact := manifest.Artifacts["compatibility"]
		client, err := a.fetcher.client()
		if err != nil {
			return err
		}
		record.CompatibilityBody, err = fetchBounded(ctx, client, artifact.URL, artifact.Size)
		if err != nil {
			return err
		}
		if _, err := releasecompat.Verify(record.ManifestBody, []byte(record.Signature), record.CompatibilityBody, a.config.PublicKey); err != nil {
			return err
		}
		record.Payload, err = a.stageRelease(ctx, manifest, plan.TargetCommit, plan.ID, nil)
		if err != nil {
			return err
		}
		if err := a.saveTransition(&record, "staged"); err != nil {
			return err
		}
	}
	if err := a.verifyPayload(record); err != nil {
		return err
	}
	db, closeDB, err := a.openApplicationDatabase()
	if err != nil {
		return err
	}
	defer closeDB()
	if err := checkTargetDependencies(db, manifest, plan.SourceVersion); err != nil {
		return err
	}
	owner := "release:" + plan.ID
	if record.Phase == "staged" {
		if err := a.revalidateTransition(ctx, db, plan, bundle); err != nil {
			return err
		}
	}
	databaseURL, err := readEnvironmentValue(a.config.NativeEnvFile, "DATABASE_URL")
	if err != nil {
		return err
	}
	a.setPhase(jobID, PhaseFencing, "Keeping application writes closed until this operation is verified")
	release, err := services.HoldControllerMaintenance(ctx, databaseURL, owner)
	if err != nil {
		return err
	}
	defer release()
	if record.Phase == "staged" {
		if err := a.revalidateTransition(ctx, db, plan, bundle); err != nil {
			return err
		}
		if err := a.saveTransition(&record, "fenced"); err != nil {
			return err
		}
	}
	if record.Phase == "fenced" {
		if err := a.stopDeployment(ctx); err != nil {
			return err
		}
		a.setPhase(jobID, PhaseBackingUp, "Protecting database, assets, configuration and artifacts; testing the recovery point")
		point, err := a.ensureRecoveryPoint(ctx, plan)
		if err != nil {
			return err
		}
		record.RecoveryPointID = point.OperationID
		if err := a.saveTransition(&record, "protected"); err != nil {
			return err
		}
	}
	// Every continuation checks the protected point before touching workloads.
	if _, _, _, err := a.loadVerifiedRecoveryPoint(record.RecoveryPointID); err != nil {
		return err
	}
	if record.Phase == "protected" || record.Phase == "migrating" {
		if err := a.stopDeployment(ctx); err != nil {
			return err
		}
		if plan.Action == "upgrade" {
			if err := a.saveTransition(&record, "migrating"); err != nil {
				return err
			}
			a.setPhase(jobID, PhaseInstalling, "Applying only missing forward migrations")
			var cursor struct {
				Version int64
				Dirty   bool
			}
			if err := db.Raw("SELECT version, dirty FROM schema_migrations LIMIT 1").Scan(&cursor).Error; err != nil {
				return err
			}
			if cursor.Dirty {
				return errors.New("migration is dirty; use the audited receipt repair before resuming")
			}
			if cursor.Version <= bundle.MigrationHead {
				if err := a.migrateDeployment(ctx, record.Payload, plan.ID); err != nil {
					return err
				}
			}
		}
		if plan.Action == "activate" {
			if err := activateFeature(db, plan, bundle); err != nil {
				return err
			}
		}
		// Recording the release checks it against the final database state and
		// adds it to this database's history, which lists rollback targets.
		if err := a.recordInstalledRelease(db, record, bundle); err != nil {
			return err
		}
		if err := a.saveTransition(&record, "migrated"); err != nil {
			return err
		}
	}
	if record.Phase == "migrated" {
		var state models.SchemaCompatibilityState
		if err := db.First(&state, "id = 'global'").Error; err != nil {
			return err
		}
		if state.DatabaseID.String() != plan.DatabaseID || state.TimelineID.String() != plan.TimelineID {
			return errors.New("database timeline changed during transition")
		}
		if state.ControllerOperationID != plan.ID {
			if err := database.ActivateControllerRelease(db, plan.TimelineID, state.Generation, plan.TargetVersion, plan.TargetCommit, plan.ID); err != nil {
				return err
			}
			record.ActivatedGeneration = state.Generation + 1
		} else {
			if state.ControllerReleaseVersion != plan.TargetVersion || state.ControllerBuildCommit != plan.TargetCommit {
				return errors.New("controller activation identity conflicts with this operation")
			}
			record.ActivatedGeneration = state.Generation
		}
		if err := a.saveTransition(&record, "activating"); err != nil {
			return err
		}
	}
	// New processes need the shared admission lock for private probes. The
	// durable marker remains closed while the exclusive drain barrier releases.
	release()
	if record.Phase == "activating" {
		a.setPhase(jobID, PhaseActivating, "Activating the selected API and worker release")
		if err := a.activateDeployment(ctx, record.Payload, plan.Deployment, "", lock); err != nil {
			return err
		}
		if err := a.saveTransition(&record, "verifying"); err != nil {
			return err
		}
	}
	if record.Phase != "verifying" && record.Phase != "verified" {
		return fmt.Errorf("unrecognized transition checkpoint %q", record.Phase)
	}
	a.setPhase(jobID, PhaseVerifying, "Verifying every selected API and worker before reopening traffic")
	if err := a.verifyDeployment(ctx, record.Payload, plan.Deployment); err != nil {
		return err
	}
	if err := database.CheckTargetRelease(db, bundle); err != nil {
		return err
	}
	if err := a.checkControllerActivation(db, bundle, plan.ID); err != nil {
		return err
	}
	if err := a.saveTransition(&record, "verified"); err != nil {
		return err
	}
	if a.deploymentMode() == "native" {
		if err := writePrivateState(a.config.InstallVersionFile, []byte(plan.TargetVersion+"\n")); err != nil {
			return err
		}
	}
	if err := services.ClearMaintenanceRecoveryForOwner(db, owner); err != nil {
		return err
	}
	if err := a.saveTransition(&record, "complete"); err != nil {
		return err
	}
	return a.completeTransition(record, jobID)
}

// recordInstalledRelease adds a release, after checking that it can run
// against the database, to the history of releases installed on it. The
// signed manifest and compatibility metadata are kept byte for byte.
func (a *Agent) recordInstalledRelease(db *gorm.DB, record TransitionRecord, bundle releasecompat.Bundle) error {
	if err := database.CheckTargetRelease(db, bundle); err != nil {
		return err
	}
	if err := db.Exec(`INSERT INTO trusted_release_manifests (release_version,manifest_body,manifest_signature,compatibility_body,installed_at)
		VALUES (?,?,?,?,now()) ON CONFLICT (release_version) DO NOTHING`, bundle.SourceVersion, string(record.ManifestBody), record.Signature, string(record.CompatibilityBody)).Error; err != nil {
		return err
	}
	var proof models.TrustedReleaseManifest
	if err := db.First(&proof, "release_version = ?", bundle.SourceVersion).Error; err != nil {
		return err
	}
	if proof.ManifestBody != string(record.ManifestBody) || proof.ManifestSignature != record.Signature || proof.CompatibilityBody != string(record.CompatibilityBody) {
		return errors.New("recorded release metadata differs from the signed release")
	}
	return nil
}

func (a *Agent) completeTransition(record TransitionRecord, jobID string) error {
	if a.deploymentMode() == "compose" {
		if err := a.unpinComposeUpdater(); err != nil {
			slog.Warn("The updater stays on its release until the next upgrade", "error", err)
		}
	}
	now := time.Now().UTC()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.config.CurrentVersion = record.Plan.TargetVersion
	a.status = Status{Supported: true, InstallationMode: a.deploymentMode(), CurrentVersion: record.Plan.TargetVersion, Action: record.Plan.Action,
		JobID: jobID, OperationID: record.Plan.ID, Phase: PhaseComplete, Message: "Release transition verified; user data preserved", CompletedAt: &now,
		RecoveryPointPath: filepath.Join(a.config.StateDir, "recovery", record.RecoveryPointID)}
	a.requestAutomaticCheck()
	return a.persistLocked()
}

func (a *Agent) revalidateTransition(ctx context.Context, db *gorm.DB, plan RollbackPlan, bundle releasecompat.Bundle) error {
	snapshot, err := a.deploymentIdentity(ctx)
	if err != nil {
		return err
	}
	configuration, err := a.deploymentConfigurationDigest(ctx)
	if err != nil {
		return err
	}
	if snapshot.Version != plan.SourceVersion || snapshot.Commit != plan.SourceCommit || snapshot.APIReplicas != plan.Deployment.APIReplicas ||
		snapshot.WorkerReplicas != plan.Deployment.WorkerReplicas || configuration != plan.Deployment.ConfigurationSHA256 {
		return errors.New("deployment changed after approval; review a new plan")
	}
	var state models.SchemaCompatibilityState
	if err := db.First(&state, "id = 'global'").Error; err != nil {
		return err
	}
	var cursor struct {
		Version int64
		Dirty   bool
	}
	if err := db.Raw("SELECT version,dirty FROM schema_migrations LIMIT 1").Scan(&cursor).Error; err != nil {
		return err
	}
	if cursor.Dirty || cursor.Version != plan.MigrationHead || state.DatabaseID.String() != plan.DatabaseID || state.TimelineID.String() != plan.TimelineID ||
		state.Generation != plan.Generation || state.SchemaContract != plan.SchemaContract {
		return errors.New("database changed after approval; review a new plan")
	}
	if plan.Action == "upgrade" || plan.Action == "activate" {
		return checkUpgradeCatalog(db, bundle, cursor.Version, state)
	}
	return database.CheckTargetRelease(db, bundle)
}

func (a *Agent) createTransition(record TransitionRecord) error {
	record.Phase = "planned"
	record.UpdatedAt = time.Now().UTC()
	if err := os.MkdirAll(filepath.Dir(a.transitionPath(record.Plan.ID)), 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(a.transitionPath(record.Plan.ID), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	body, err := json.Marshal(record)
	if err != nil {
		file.Close()
		return err
	}
	_, writeErr := file.Write(body)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	return syncStateDirectory(filepath.Dir(a.transitionPath(record.Plan.ID)))
}
