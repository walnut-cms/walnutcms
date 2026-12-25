package systemupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	cmscrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/releasecompat"
	"github.com/walnut-cms/walnutcms/internal/services"
)

type RestoreCandidate struct {
	DatabaseURL         string     `json:"database_url"` // only in the protected controller store
	PreviousDatabaseURL string     `json:"previous_database_url"`
	TimelineID          string     `json:"timeline_id"`
	ReviewDigest        string     `json:"review_digest"`
	ConfirmedBy         string     `json:"confirmed_by,omitempty"`
	ConfirmedAt         *time.Time `json:"confirmed_at,omitempty"`
	ExtractedPath       string     `json:"extracted_path"`
}

func (a *Agent) prepareRestorePlan(ctx context.Context, recoveryID, actor string) (RollbackPlan, error) {
	if !validOperationID(recoveryID) {
		return RollbackPlan{}, errors.New("invalid recovery point")
	}
	body, err := os.ReadFile(filepath.Join(a.config.StateDir, "recovery", recoveryID, "point.json"))
	if err != nil {
		return RollbackPlan{}, err
	}
	var point RecoveryPoint
	if json.Unmarshal(body, &point) != nil || point.OperationID != recoveryID || point.VerifiedAt.IsZero() || point.OffhostReference == "" {
		return RollbackPlan{}, errors.New("recovery point has not been verified")
	}
	if _, err := a.recoveryDatabaseURL("WALNUTCMS_RECOVERY_DATABASE_ADMIN_URL"); err != nil {
		return RollbackPlan{}, errors.New("configure a recovery database administrator connection for isolated restores")
	}
	if a.deploymentMode() == "kubernetes" && !deploymentName.MatchString(a.config.Deployment.RecoverySecret) {
		return RollbackPlan{}, errors.New("register a dedicated recovery Secret for database timeline switching")
	}
	plan, err := a.prepareTransitionPlan(ctx, a.config.CurrentVersion, actor, true)
	if err != nil {
		return plan, err
	}
	manifest, bundle, _, _, _, err := a.restoreReleaseBundle(ctx, recoveryID, point.SourceVersion)
	if err != nil {
		return plan, err
	}
	if bundle.SourceBuildCommit != point.SourceCommit {
		return plan, errors.New("recovery artifact differs from its recorded release")
	}
	hash := sha256.Sum256(manifest.SignedBody)
	plan.Action = "restore"
	plan.RecoveryPointID = recoveryID
	plan.RecoveryCreatedAt = &point.CreatedAt
	plan.TargetVersion = point.SourceVersion
	plan.TargetCommit = point.SourceCommit
	plan.TargetHead = bundle.MigrationHead
	plan.ManifestSHA256 = hex.EncodeToString(hash[:])
	plan.Digest = rollbackPlanDigest(plan)
	return plan, nil
}

func (a *Agent) executeRestore(ctx context.Context, plan RollbackPlan, jobID string) error {
	lock, err := acquireInstallerLock(ctx, a.config.InstallerLockPath)
	if err != nil {
		return err
	}
	defer lock.Close()
	record, err := a.loadTransition(plan.ID)
	if err != nil {
		return err
	}
	if record.Phase == "complete" || record.Phase == "canceled" {
		return errors.New("operation is already closed")
	}
	key, err := readEnvironmentValue(a.config.NativeEnvFile, "APP_ENCRYPTION_KEY")
	if err != nil {
		return err
	}
	cmscrypto.Init(key)
	manifest, bundle, compatibility, archive, warning, err := a.restoreReleaseBundle(ctx, plan.RecoveryPointID, plan.TargetVersion)
	if err != nil {
		return err
	}
	if warning != "" {
		a.noteJob(jobID, warning)
	}
	hash := sha256.Sum256(manifest.SignedBody)
	if hex.EncodeToString(hash[:]) != plan.ManifestSHA256 || bundle.SourceBuildCommit != plan.TargetCommit {
		return errors.New("restore artifact changed after review")
	}
	if record.Phase == "planned" {
		record.ManifestBody = manifest.SignedBody
		record.Signature = manifest.SignatureBase64
		record.CompatibilityBody = compatibility
		record.Payload, err = a.stageRelease(ctx, manifest, plan.TargetCommit, plan.ID, archive)
		if archive == nil && errors.Is(err, errReleaseSourceUnavailable) {
			// The manifest was reachable but an artifact or image was not.
			stageErr := err
			if archive, err = a.openArchivedRelease(plan.RecoveryPointID); err != nil {
				return fmt.Errorf("%w; recovery archive fallback failed: %v", stageErr, err)
			}
			a.noteJob(jobID, "Release artifacts unreachable: staging the signed release from the recovery archive")
			record.Payload, err = a.stageRelease(ctx, manifest, plan.TargetCommit, plan.ID, archive)
		}
		if err != nil {
			return err
		}
		_, _, _, err = a.loadVerifiedRecoveryPoint(plan.RecoveryPointID)
		if err != nil {
			return err
		}
		adminURL, err := a.recoveryDatabaseURL("WALNUTCMS_RECOVERY_DATABASE_ADMIN_URL")
		if err != nil {
			return err
		}
		parsed, err := url.Parse(adminURL)
		if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") || parsed.Host == "" {
			return errors.New("invalid recovery database administrator URL")
		}
		runtimeURL, err := a.recoveryDatabaseURL("WALNUTCMS_RECOVERY_DATABASE_RUNTIME_URL")
		if err != nil {
			return errors.New("configure the unprivileged recovery database runtime connection")
		}
		runtimeConnection, err := url.Parse(runtimeURL)
		if err != nil || runtimeConnection.Host != parsed.Host || runtimeConnection.User == nil || runtimeConnection.User.Username() == "" {
			return errors.New("recovery runtime connection must use the administrator server and a named application role")
		}
		candidateURL, err := siblingDatabaseURL(runtimeURL, restoreDatabaseName(plan.ID))
		if err != nil {
			return err
		}
		previous, err := readEnvironmentValue(a.config.NativeEnvFile, "DATABASE_URL")
		if err != nil {
			return err
		}
		record.Restore = &RestoreCandidate{DatabaseURL: candidateURL, PreviousDatabaseURL: previous, TimelineID: uuid.NewString(), ExtractedPath: filepath.Join(a.config.StateDir, "restored", plan.ID)}
		if err := os.MkdirAll(filepath.Dir(record.Restore.ExtractedPath), 0700); err != nil {
			return err
		}
		if err := a.saveTransition(&record, "preparing_restore"); err != nil {
			return err
		}
	}
	if err := a.verifyPayload(record); err != nil {
		return err
	}
	if record.Restore == nil {
		return errors.New("restore checkpoint has no candidate database")
	}
	if record.Phase == "preparing_restore" {
		if err := a.prepareRestoreCandidate(ctx, &record, manifest, bundle); err != nil {
			return err
		}
		reviewBody, _ := json.Marshal(struct {
			Plan     RollbackPlan
			Timeline string
		}{plan, record.Restore.TimelineID})
		digest := sha256.Sum256(reviewBody)
		record.Restore.ReviewDigest = hex.EncodeToString(digest[:])
		if err := a.saveTransition(&record, "restore_review"); err != nil {
			return err
		}
	}
	if record.Phase == "restore_review" && record.Restore.ConfirmedAt == nil {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.status.Phase = PhaseRestoreReview
		a.status.RestoreDigest = record.Restore.ReviewDigest
		a.status.RecoveryCreatedAt = plan.RecoveryCreatedAt
		a.status.Message = "Isolated restore verified. Confirm switching timelines; later changes will leave the active dataset."
		return a.persistLocked()
	}
	oldDB, err := database.OpenWithPool(ctx, record.Restore.PreviousDatabaseURL, 2, 1, time.Minute, time.Minute)
	if err != nil {
		return err
	}
	oldPool, err := oldDB.DB()
	if err != nil {
		return err
	}
	defer oldPool.Close()
	newDB, err := database.OpenWithPool(ctx, record.Restore.DatabaseURL, 2, 1, time.Minute, time.Minute)
	if err != nil {
		return err
	}
	newPool, err := newDB.DB()
	if err != nil {
		return err
	}
	defer newPool.Close()
	// The restored release must support the server it activates on. Checked
	// again here, before fencing, in case the server changed since review.
	if err := checkPostgresBounds(newDB, manifest); err != nil {
		return err
	}
	owner := "release:" + plan.ID
	if record.Phase == "restore_review" {
		if err := a.revalidateRestoreSource(ctx, oldDB, plan); err != nil {
			return err
		}
		release, err := services.HoldControllerMaintenance(ctx, record.Restore.PreviousDatabaseURL, owner)
		if err != nil {
			return err
		}
		defer release()
		if err := a.revalidateRestoreSource(ctx, oldDB, plan); err != nil {
			return err
		}
		if err := a.saveTransition(&record, "restore_fenced"); err != nil {
			return err
		}
		release()
	}
	if record.Phase == "restore_fenced" {
		release, err := services.HoldControllerMaintenance(ctx, record.Restore.PreviousDatabaseURL, owner)
		if err != nil {
			return err
		}
		defer release()
		// This protects the latest acknowledged writes, including edits made
		// while the isolated candidate was being restored and reviewed.
		if err := a.stopDeployment(ctx); err != nil {
			return err
		}
		if _, err := a.ensureRecoveryPoint(ctx, plan); err != nil {
			return err
		}
		record.RecoveryPointID = plan.ID
		if err := a.saveTransition(&record, "restore_protected"); err != nil {
			return err
		}
		release()
	}
	if record.Phase == "restore_protected" {
		if err := a.verifyRestoredCandidate(ctx, newDB, record, bundle); err != nil {
			return err
		}
		if err := a.stopDeployment(ctx); err != nil {
			return err
		}
		var state models.SchemaCompatibilityState
		if err := newDB.First(&state, "id = 'global'").Error; err != nil {
			return err
		}
		if state.ControllerOperationID != plan.ID {
			if err := database.ActivateControllerRelease(newDB, record.Restore.TimelineID, state.Generation, plan.TargetVersion, plan.TargetCommit, plan.ID); err != nil {
				return err
			}
		}
		if err := database.CheckTargetRelease(newDB, bundle); err != nil {
			return err
		}
		if err := a.saveTransition(&record, "restore_activating"); err != nil {
			return err
		}
	}
	if record.Phase == "restore_activating" {
		if err := a.activateDeployment(ctx, record.Payload, plan.Deployment, record.Restore.DatabaseURL, lock); err != nil {
			return err
		}
		if err := a.saveTransition(&record, "restore_verifying"); err != nil {
			return err
		}
	}
	if record.Phase != "restore_verifying" && record.Phase != "restore_verified" {
		return errors.New("unknown restore checkpoint")
	}
	if err := a.verifyDeployment(ctx, record.Payload, plan.Deployment); err != nil {
		return err
	}
	if err := database.CheckTargetRelease(newDB, bundle); err != nil {
		return err
	}
	if err := a.saveTransition(&record, "restore_verified"); err != nil {
		return err
	}
	if err := a.checkControllerActivation(newDB, bundle, plan.ID); err != nil {
		return err
	}
	if a.deploymentMode() == "native" {
		if err := writePrivateState(a.config.InstallVersionFile, []byte(plan.TargetVersion+"\n")); err != nil {
			return err
		}
	}
	if err := clearOperationFence(newDB, owner); err != nil {
		return err
	}
	// The abandoned database keeps its fence. Its own ledger and assets remain
	// available for explicit selective recovery, never merged into this ledger.
	if err := a.saveTransition(&record, "complete"); err != nil {
		return err
	}
	return a.completeTransition(record, jobID)
}

// restoreDatabaseName is the new database that an operation restores into.
func restoreDatabaseName(operationID string) string {
	return "walnutcms_restore_" + operationID
}

func (a *Agent) prepareRestoreCandidate(ctx context.Context, record *TransitionRecord, manifest Manifest, bundle releasecompat.Bundle) error {
	plan := record.Plan
	candidate := record.Restore
	point, _, _, err := a.loadVerifiedRecoveryPoint(plan.RecoveryPointID)
	if err != nil {
		return err
	}
	if err := a.ensureRecoveryExtraction(plan.RecoveryPointID, candidate.ExtractedPath, point); err != nil {
		return err
	}
	oldKey, err := readEnvironmentValue(filepath.Join(candidate.ExtractedPath, "config", "walnutcms.env"), "APP_ENCRYPTION_KEY")
	if err != nil {
		return err
	}
	currentKey, err := readEnvironmentValue(a.config.NativeEnvFile, "APP_ENCRYPTION_KEY")
	if err != nil {
		return err
	}
	if oldKey != currentKey {
		return errors.New("recovery point requires a different application encryption key; register it before restoring")
	}
	cmscrypto.Init(currentKey)
	db, openErr := database.OpenWithPool(ctx, candidate.DatabaseURL, 2, 1, time.Minute, time.Minute)
	if openErr != nil {
		adminURL, err := a.recoveryDatabaseURL("WALNUTCMS_RECOVERY_DATABASE_ADMIN_URL")
		if err != nil {
			return err
		}
		owner, err := recoveryDatabaseRole(candidate.DatabaseURL)
		if err != nil {
			return err
		}
		connection, password := database.PostgresToolConnection(adminURL)
		if _, err := a.command(ctx, password, nil, "createdb", "--maintenance-db", connection, "--owner", owner, restoreDatabaseName(plan.ID)); err != nil {
			return err
		}
		db, err = database.OpenWithPool(ctx, candidate.DatabaseURL, 2, 1, time.Minute, time.Minute)
		if err != nil {
			return err
		}
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	name, err := connectedDatabase(ctx, db)
	if err != nil {
		return err
	}
	if name != restoreDatabaseName(plan.ID) {
		return fmt.Errorf("the restore connection opens the database %q instead of a new one", name)
	}
	// Reject an unsupported server before the long dump restore and review.
	if err := checkPostgresBounds(db, manifest); err != nil {
		return err
	}
	var tables int64
	if err := db.Raw("SELECT count(*) FROM pg_tables WHERE schemaname = 'public'").Scan(&tables).Error; err != nil {
		return err
	}
	if tables == 0 {
		connection, password := database.PostgresToolConnection(candidate.DatabaseURL)
		if _, err := a.command(ctx, password, nil, "pg_restore", "--no-owner", "--no-acl", "--exit-on-error", "--single-transaction", "--dbname", connection, filepath.Join(candidate.ExtractedPath, point.Dump.Path)); err != nil {
			return err
		}
	}
	var state models.SchemaCompatibilityState
	if err := db.First(&state, "id = 'global'").Error; err != nil {
		return err
	}
	if state.DatabaseID.String() != point.DatabaseID || (state.TimelineID.String() != point.TimelineID && state.TimelineID.String() != candidate.TimelineID) {
		return errors.New("candidate database belongs to another recovery timeline")
	}
	if state.TimelineID.String() == candidate.TimelineID {
		return database.CheckTargetRelease(db, bundle)
	}
	if err := database.CheckTargetRelease(db, bundle); err != nil {
		return err
	}
	if err := a.restoreLocalMedia(ctx, point); err != nil {
		return err
	}
	// Preserve plugin files inside the recovery archive. Disable restored
	// plugins until an operator reconciles their external state and packages.
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL synchronous_commit = on").Error; err != nil {
			return err
		}
		if err := tx.Model(&models.Plugin{}).Where("enabled = true").Updates(map[string]any{"enabled": false, "runtime_state": "disabled", "last_error": "Recovery timeline: reconcile external state before enabling"}).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.WebhookEndpoint{}).Where("status = ?", "active").Update("status", "paused").Error; err != nil {
			return err
		}
		if err := services.QuarantineRestoredEffects(tx, "recovery:"+plan.ID); err != nil {
			return err
		}
		if err := tx.Model(&models.ContentEntry{}).Where("scheduled_at IS NOT NULL").Update("scheduled_at", nil).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.SchemaCompatibilityState{}).Where("id = 'global'").Updates(map[string]any{"timeline_id": candidate.TimelineID, "generation": state.Generation + 1, "controller_operation_id": "", "controller_release_version": "", "controller_build_commit": ""}).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.InstanceState{}).Where("id = 'global'").Updates(map[string]any{"maintenance_mode": false, "maintenance_owner": "", "maintenance_reason": "", "maintenance_lease_expires_at": nil}).Error; err != nil {
			return err
		}
		return services.BlockMaintenanceForRecovery(tx, "release:"+plan.ID, "Restored timeline requires controller verification")
	})
}

func (a *Agent) revalidateRestoreSource(ctx context.Context, db *gorm.DB, plan RollbackPlan) error {
	snapshot, err := a.deploymentIdentity(ctx)
	if err != nil {
		return err
	}
	configuration, err := a.deploymentConfigurationDigest(ctx)
	if err != nil {
		return err
	}
	if snapshot.Version != plan.SourceVersion || snapshot.Commit != plan.SourceCommit || configuration != plan.Deployment.ConfigurationSHA256 {
		return errors.New("source deployment changed during restore review")
	}
	var state models.SchemaCompatibilityState
	if err := db.First(&state, "id = 'global'").Error; err != nil {
		return err
	}
	if state.DatabaseID.String() != plan.DatabaseID || state.TimelineID.String() != plan.TimelineID || state.Generation != plan.Generation {
		return errors.New("source timeline changed during restore review")
	}
	return nil
}

func (a *Agent) confirmRestore(id, digest, actor string) error {
	record, err := a.loadTransition(id)
	if err != nil {
		return err
	}
	if record.Phase != "restore_review" || record.Restore == nil || digest == "" || digest != record.Restore.ReviewDigest || actor == "" {
		return errors.New("restore review changed; review the verified candidate again")
	}
	now := time.Now().UTC()
	record.Restore.ConfirmedBy = actor
	record.Restore.ConfirmedAt = &now
	return a.saveTransition(&record, record.Phase)
}

func recoveryDatabaseRole(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("recovery database URL is invalid")
	}
	if role := u.User.Username(); role != "" {
		return role, nil
	}
	return "", errors.New("recovery database URL has no role")
}

func clearOperationFence(db *gorm.DB, owner string) error {
	var state models.RestoreRecoveryState
	err := db.First(&state, "id = 'global'").Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	// Completion and cancellation can crash after clearing the fence.
	if !state.RecoveryRequired {
		return nil
	}
	return services.ClearMaintenanceRecoveryForOwner(db, owner)
}

func (a *Agent) verifyRestoredCandidate(ctx context.Context, db *gorm.DB, record TransitionRecord, bundle releasecompat.Bundle) error {
	var state models.SchemaCompatibilityState
	if err := db.First(&state, "id = 'global'").Error; err != nil {
		return err
	}
	if state.TimelineID.String() != record.Restore.TimelineID {
		return errors.New("reviewed candidate timeline changed")
	}
	var marker models.RestoreRecoveryState
	if err := db.First(&marker, "id = 'global'").Error; err != nil {
		return err
	}
	if !marker.RecoveryRequired || marker.Owner != "release:"+record.Plan.ID {
		return errors.New("candidate lost its write fence")
	}
	if err := database.CheckTargetRelease(db, bundle); err != nil {
		return err
	}
	point, _, _, err := a.loadVerifiedRecoveryPoint(record.Plan.RecoveryPointID)
	if err != nil {
		return err
	}
	return a.verifyRestoredMedia(ctx, db, point)
}
