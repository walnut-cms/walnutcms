package systemupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

type RecoveryFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type RecoveryPoint struct {
	LedgerSHA256             string             `json:"ledger_sha256"`
	Protected                bool               `json:"protected"`
	Deployment               DeploymentSnapshot `json:"deployment"`
	OperationID              string             `json:"operation_id"`
	SourceVersion            string             `json:"source_version"`
	SourceCommit             string             `json:"source_commit"`
	TargetVersion            string             `json:"target_version"`
	DatabaseID               string             `json:"database_id"`
	TimelineID               string             `json:"timeline_id"`
	MigrationHead            int64              `json:"migration_head"`
	SchemaContract           uint               `json:"schema_contract"`
	CreatedAt                time.Time          `json:"created_at"`
	VerifiedAt               time.Time          `json:"verified_at"`
	Dump                     RecoveryFile       `json:"dump"`
	Files                    []RecoveryFile     `json:"files"`
	Media                    *RecoveryMedia     `json:"media,omitempty"`
	Archive                  RecoveryFile       `json:"archive,omitempty"`
	OffhostReference         string             `json:"offhost_reference,omitempty"`
	EncryptionKeyFingerprint string             `json:"encryption_key_fingerprint,omitempty"`
	// MissingReleaseArtifacts lists release files that could not be archived
	// because the release service was unreachable; restoring this point then
	// needs that service for them.
	MissingReleaseArtifacts []string `json:"missing_release_artifacts,omitempty"`
	Path                    string   `json:"-"`
}

func (a *Agent) createVerifiedRecoveryPoint(ctx context.Context, plan RollbackPlan) (RecoveryPoint, error) {
	productionURL, err := readEnvironmentValue(a.config.NativeEnvFile, "DATABASE_URL")
	if err != nil {
		return RecoveryPoint{}, err
	}
	scratchURL, err := a.scratchDatabaseURL(plan.DatabaseID)
	if err != nil {
		return RecoveryPoint{}, err
	}
	encryptionSecret, err := readEnvironmentValue(a.config.NativeEnvFile, "APP_ENCRYPTION_KEY")
	if err != nil {
		return RecoveryPoint{}, err
	}
	crypto.Init(encryptionSecret)
	root := filepath.Join(a.config.StateDir, "recovery", plan.ID)
	if err := os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		return RecoveryPoint{}, err
	}
	if err := os.Mkdir(root, 0700); err != nil {
		return RecoveryPoint{}, fmt.Errorf("create dedicated recovery point directory: %w", err)
	}
	point := RecoveryPoint{
		OperationID: plan.ID, SourceVersion: plan.SourceVersion, SourceCommit: plan.SourceCommit,
		TargetVersion: plan.TargetVersion, DatabaseID: plan.DatabaseID,
		TimelineID: plan.TimelineID, MigrationHead: plan.MigrationHead,
		SchemaContract: plan.SchemaContract, CreatedAt: time.Now().UTC(),
		Files: []RecoveryFile{}, Path: root, Protected: true, Deployment: plan.Deployment,
	}
	db, closeDB, err := a.openApplicationDatabase()
	if err != nil {
		return RecoveryPoint{}, err
	}
	defer closeDB()
	point.LedgerSHA256, err = recoveryLedgerDigest(db)
	if err != nil {
		return RecoveryPoint{}, err
	}
	dumpPath := filepath.Join(root, "database.dump")
	connection, password := database.PostgresToolConnection(productionURL)
	dump := exec.CommandContext(ctx, "pg_dump", "--dbname", connection, "--format=custom", "--file", dumpPath)
	dump.Env = append(os.Environ(), password...)
	if output, err := dump.CombinedOutput(); err != nil {
		return RecoveryPoint{}, fmt.Errorf("create recovery database dump: %w: %s", err, tailOutput(output, 2048))
	}
	point.Dump, err = inspectRecoveryFile(root, dumpPath)
	if err != nil || point.Dump.Size == 0 {
		return RecoveryPoint{}, errors.New("recovery database dump is empty or unreadable")
	}
	if err := a.snapshotLocalMedia(ctx, db, &point); err != nil {
		return RecoveryPoint{}, err
	}
	if err := a.snapshotReleaseArtifacts(ctx, db, root, plan, &point); err != nil {
		return RecoveryPoint{}, err
	}
	if err := a.snapshotNativeFiles(root, &point); err != nil {
		return RecoveryPoint{}, err
	}
	if err := verifyRecoveryPointFiles(root, point); err != nil {
		return RecoveryPoint{}, err
	}
	if err := a.verifyScratchRestore(ctx, db, scratchURL, dumpPath, point); err != nil {
		return RecoveryPoint{}, err
	}
	point.VerifiedAt = time.Now().UTC()
	body, err := json.MarshalIndent(point, "", "  ")
	if err != nil {
		return RecoveryPoint{}, err
	}
	if err := writePrivateState(filepath.Join(root, "point.json"), append(body, '\n')); err != nil {
		return RecoveryPoint{}, err
	}
	key, err := recoveryEncryptionKey(a.config.NativeEnvFile)
	if err != nil {
		return RecoveryPoint{}, err
	}
	archive, err := createEncryptedRecoveryArchive(root, point, key)
	if err != nil {
		return RecoveryPoint{}, fmt.Errorf("encrypt and verify recovery archive: %w", err)
	}
	reference, err := a.uploadRecoveryArchive(ctx, filepath.Join(root, archive.Path), archive, point)
	if err != nil {
		return RecoveryPoint{}, fmt.Errorf("upload and verify off-host recovery archive: %w", err)
	}
	keyHash := sha256.Sum256(key)
	point.Archive = archive
	point.OffhostReference = reference
	point.EncryptionKeyFingerprint = hex.EncodeToString(keyHash[:])
	body, err = json.MarshalIndent(point, "", "  ")
	if err != nil {
		return RecoveryPoint{}, err
	}
	if err := writePrivateState(filepath.Join(root, "point.json"), append(body, '\n')); err != nil {
		return RecoveryPoint{}, err
	}
	if err := removeRecoveryPlaintext(root, point); err != nil {
		return RecoveryPoint{}, err
	}
	return point, nil
}

// removeRecoveryPlaintext deletes the plaintext inputs of a recovery point
// whose encrypted archive is verified. It is idempotent so a resumed
// operation finishes a cleanup that a crash interrupted.
func removeRecoveryPlaintext(root string, point RecoveryPoint) error {
	for _, file := range append([]RecoveryFile{point.Dump}, point.Files...) {
		if err := os.Remove(filepath.Join(root, file.Path)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove plaintext recovery file: %w", err)
		}
	}
	return nil
}

func (a *Agent) snapshotNativeFiles(root string, point *RecoveryPoint) error {
	if err := copyRecoveryFile(root, a.config.NativeEnvFile, "config/walnutcms.env", point); err != nil {
		return err
	}
	if a.deploymentMode() == "native" {
		if err := copyRecoveryFile(root, a.config.ApplicationBinaryPath, "artifacts/walnutcms", point); err != nil {
			return err
		}
	}
	// Preserve controller history and deployment configuration with this point.
	paths := []string{a.transitionPath(point.OperationID)}
	if a.deploymentMode() == "compose" {
		paths = append(paths, a.composeFiles()...)
		paths = append(paths, a.config.Deployment.ComposeEnvFile)
	}
	for index, path := range paths {
		if err := copyRecoveryFile(root, path, fmt.Sprintf("controller/file-%d", index), point); err != nil {
			return err
		}
	}
	deploymentBody, _ := json.Marshal(a.config.Deployment)
	configPath := filepath.Join(root, "controller", "deployment.json")
	if err := writePrivateState(configPath, deploymentBody); err != nil {
		return err
	}
	configFile, err := inspectRecoveryFile(root, configPath)
	if err != nil {
		return err
	}
	point.Files = append(point.Files, configFile)
	pluginRoot := "/var/lib/walnutcms/plugins"
	if value, err := readEnvironmentValue(a.config.NativeEnvFile, "PLUGIN_DIR"); err == nil {
		pluginRoot = value
	}
	if a.config.Deployment.PluginDirectory != "" {
		pluginRoot = a.config.Deployment.PluginDirectory
	}
	if _, err := os.Stat(pluginRoot); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return filepath.WalkDir(pluginRoot, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("plugin data contains an unsupported file type: %s", path)
		}
		relative, err := filepath.Rel(pluginRoot, path)
		if err != nil {
			return err
		}
		return copyRecoveryFile(root, path, filepath.Join("plugins", relative), point)
	})
}

func copyRecoveryFile(root, source, relative string, point *RecoveryPoint) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("recovery source is not a regular file: %s", source)
	}
	path := filepath.Join(root, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	output, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, input)
	if err := errors.Join(copyErr, output.Close()); err != nil {
		return err
	}
	file, err := inspectRecoveryFile(root, path)
	if err != nil {
		return err
	}
	point.Files = append(point.Files, file)
	return nil
}

func inspectRecoveryFile(root, path string) (RecoveryFile, error) {
	file, err := os.Open(path)
	if err != nil {
		return RecoveryFile{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return RecoveryFile{}, fmt.Errorf("recovery file is not regular: %s", path)
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return RecoveryFile{}, err
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return RecoveryFile{}, err
	}
	return RecoveryFile{Path: relative, Size: info.Size(), SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

func verifyRecoveryPointFiles(root string, point RecoveryPoint) error {
	for _, expected := range append([]RecoveryFile{point.Dump}, point.Files...) {
		actual, err := inspectRecoveryFile(root, filepath.Join(root, expected.Path))
		if err != nil || actual.Size != expected.Size || actual.SHA256 != expected.SHA256 {
			return fmt.Errorf("recovery file %s failed integrity verification", expected.Path)
		}
	}
	return nil
}

func (a *Agent) verifyScratchRestore(ctx context.Context, production *gorm.DB, scratchURL, dumpPath string, point RecoveryPoint) error {
	db, err := database.OpenWithPool(ctx, scratchURL, 2, 1, time.Minute, time.Minute)
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	if err := checkScratchDatabase(ctx, production, db); err != nil {
		return err
	}
	connection, password := database.PostgresToolConnection(scratchURL)
	command := exec.CommandContext(ctx, "pg_restore", "--clean", "--if-exists", "--no-owner", "--no-acl", "--exit-on-error", "--dbname", connection, dumpPath)
	command.Env = append(os.Environ(), password...)
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("scratch database restore failed: %w: %s", err, tailOutput(output, 2048))
	}
	if point.LedgerSHA256 != "" {
		ledger, err := recoveryLedgerDigest(db)
		if err != nil || ledger != point.LedgerSHA256 {
			return errors.New("scratch restore migration ledger differs from recovery point")
		}
	}
	var cursor struct {
		Version int64
		Dirty   bool
	}
	if err := db.Raw("SELECT version, dirty FROM schema_migrations LIMIT 1").Scan(&cursor).Error; err != nil {
		return err
	}
	var state models.SchemaCompatibilityState
	if err := db.First(&state, "id = 'global'").Error; err != nil {
		return err
	}
	if cursor.Dirty || cursor.Version != point.MigrationHead || state.DatabaseID.String() != point.DatabaseID ||
		state.TimelineID.String() != point.TimelineID || state.SchemaContract != point.SchemaContract {
		return errors.New("scratch database state differs from the recovery point")
	}
	return a.verifyRecoveryMedia(ctx, db, point)
}

// Retry only at a pre-mutation checkpoint. Incomplete attempts remain available
// for diagnostics and are never mistaken for protected recovery points.
func (a *Agent) ensureRecoveryPoint(ctx context.Context, plan RollbackPlan) (RecoveryPoint, error) {
	root := filepath.Join(a.config.StateDir, "recovery", plan.ID)
	if point, _, _, err := a.loadVerifiedRecoveryPoint(plan.ID); err == nil {
		if err := removeRecoveryPlaintext(root, point); err != nil {
			return RecoveryPoint{}, err
		}
		return point, nil
	}
	if _, err := os.Stat(root); err == nil {
		if err := os.Rename(root, root+".incomplete-"+time.Now().UTC().Format("20060102T150405.000000000")); err != nil {
			return RecoveryPoint{}, err
		}
	}
	return a.createVerifiedRecoveryPoint(ctx, plan)
}

func recoveryLedgerDigest(db *gorm.DB) (string, error) {
	var receipts []models.MigrationReceipt
	if err := db.Order("migration_id").Find(&receipts).Error; err != nil {
		return "", err
	}
	for i := range receipts {
		receipts[i].AppliedAt = receipts[i].AppliedAt.UTC()
	}
	body, err := json.Marshal(receipts)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

// snapshotReleaseArtifacts archives the running release so restoring this
// point does not depend on the release service. While that service is
// unreachable, the signed manifest and compatibility artifact come from the
// installed release history, and artifacts that cannot be fetched are recorded
// as missing instead of blocking the protective recovery point.
func (a *Agent) snapshotReleaseArtifacts(ctx context.Context, db *gorm.DB, root string, plan RollbackPlan, point *RecoveryPoint) error {
	manifest, bundle, compatibility, warning, err := a.runningReleaseBundle(ctx, db, plan.SourceVersion)
	if err != nil {
		return err
	}
	offline := warning != ""
	if bundle.SourceBuildCommit != plan.SourceCommit {
		return errors.New("source artifact no longer matches running release")
	}
	if err := os.MkdirAll(filepath.Join(root, "artifacts"), 0700); err != nil {
		return err
	}
	verified := map[string][]byte{"update.json": manifest.SignedBody, "update.json.sig": []byte(manifest.SignatureBase64), manifest.Artifacts["compatibility"].Filename: compatibility}
	for name, body := range verified {
		path := filepath.Join(root, "artifacts", name)
		if err := writePrivateState(path, body); err != nil {
			return err
		}
		file, err := inspectRecoveryFile(root, path)
		if err != nil {
			return err
		}
		point.Files = append(point.Files, file)
	}
	missing := func(name string, err error) bool {
		if !offline {
			return false
		}
		slog.Warn("Recovery point lacks release artifact", "operation_id", point.OperationID, "artifact", name, "error", err)
		point.MissingReleaseArtifacts = append(point.MissingReleaseArtifacts, name)
		return true
	}
	for _, key := range []string{"walnutcms_deploy", "helm_chart"} {
		artifact, ok := manifest.Artifacts[key]
		if !ok {
			return fmt.Errorf("source recovery artifact %s is absent", key)
		}
		path := filepath.Join(root, "artifacts", artifact.Filename)
		if err := a.downloadArtifact(ctx, artifact, path); err != nil {
			if errors.Is(err, errReleaseSourceUnavailable) && missing(artifact.Filename, err) {
				continue
			}
			return err
		}
		file, err := inspectRecoveryFile(root, path)
		if err != nil {
			return err
		}
		point.Files = append(point.Files, file)
	}
	if a.deploymentMode() != "native" {
		if manifest.Image != plan.Deployment.Image || !immutableImage.MatchString(manifest.Image) {
			return errors.New("source deployment must use its signed immutable image")
		}
		// Docker keeps the source image on this server, and the registry keeps
		// every release, so a Compose server does not store a third copy of it
		// with each recovery point.
		if a.deploymentMode() == "compose" {
			return nil
		}
		path := filepath.Join(root, "artifacts", "application.oci")
		// Copy the complete OCI graph, including all architectures, without a Docker
		// socket. The encrypted off-host archive no longer depends on tag retention.
		if _, err := a.command(ctx, nil, nil, "skopeo", "copy", "--all", "--preserve-digests", "docker://"+manifest.Image, "oci-archive:"+path); err != nil {
			if missing("application.oci", err) {
				_ = os.Remove(path)
				return nil
			}
			return err
		}
		file, err := inspectRecoveryFile(root, path)
		if err != nil {
			return err
		}
		point.Files = append(point.Files, file)
	}
	return nil
}
