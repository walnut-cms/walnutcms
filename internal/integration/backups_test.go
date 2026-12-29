package integration

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/coordination"
	appcrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/restic"
	"github.com/walnut-cms/walnutcms/internal/restic/restictest"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

// backupTools replaces the PostgreSQL tools and keeps repositories in a local
// folder, so backups run through the real restic tool without a bucket.
type backupTools struct {
	root string
	mu   sync.Mutex
	// dumps counts pg_dump runs; each writes "dump-<n>".
	dumps    int
	dumpArgs []string
	// onDump runs inside the fake pg_dump, once the dump's snapshot is taken.
	onDump func() error
	// restored is the content of each dump given to pg_restore.
	restored    []string
	restoreArgs []string
	// onRestore runs inside the fake pg_restore.
	onRestore func() error
}

func useBackupTools(t *testing.T) *backupTools {
	t.Helper()
	restictest.Require(t)
	tools := &backupTools{root: t.TempDir()}
	t.Cleanup(plugins.SetBackupLookPathForTests(func(name string) (string, error) { return name, nil }))
	t.Cleanup(services.SetBackupRepositoryLocationForTests(func(repository *models.BackupRepository) string {
		return filepath.Join(tools.root, repository.Bucket, repository.Prefix)
	}))
	t.Cleanup(services.SetBackupCommandRunnerForTests(nil, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if len(args) == 1 && args[0] == "--version" {
			return []byte(name + " (PostgreSQL) 17.6"), nil
		}
		tools.mu.Lock()
		defer tools.mu.Unlock()
		switch name {
		case "pg_dump":
			tools.dumps++
			tools.dumpArgs = args
			index := slices.Index(args, "--file")
			if index < 0 {
				return nil, errors.New("pg_dump output path is missing")
			}
			if tools.onDump != nil {
				if err := tools.onDump(); err != nil {
					return nil, err
				}
			}
			return nil, os.WriteFile(args[index+1], []byte("dump-"+strconv.Itoa(tools.dumps)), 0o600)
		case "pg_restore":
			tools.restoreArgs = args
			// The dump predates the restore, so loading it removes the running
			// restore the way a real pg_restore does.
			if err := database.GetDB().Where("status = ?", models.RestoreStatusRunning).Delete(&models.RestoreRun{}).Error; err != nil {
				return nil, err
			}
			dump, err := os.ReadFile(args[len(args)-1])
			if err != nil {
				return nil, err
			}
			tools.restored = append(tools.restored, string(dump))
			if tools.onRestore != nil {
				return nil, tools.onRestore()
			}
		}
		return nil, nil
	}))
	return tools
}

func (tools *backupTools) repository(bucket, password string) restic.Repository {
	return restic.Repository{Location: filepath.Join(tools.root, bucket, "backups"), Password: password}
}

func backupSettings(bucket string, extra map[string]interface{}) map[string]interface{} {
	settings := map[string]interface{}{
		"enabled": true, "provider": "r2", "bucket": bucket, "endpoint": "https://r2.example.com", "prefix": "backups",
		"schedule_value": 24, "schedule_unit": "hours", "retention_value": 30, "retention_unit": "days",
		"access_key": "access", "secret_key": "secret",
	}
	for key, value := range extra {
		settings[key] = value
	}
	return settings
}

func saveBackupSettings(t *testing.T, env *testsupport.TestEnv, user *models.User, settings map[string]interface{}) {
	t.Helper()
	if response := env.Request(t, http.MethodPut, "/api/admin/backups/config", settings, user); response.Code != http.StatusOK {
		t.Fatalf("save backup settings: %d %s", response.Code, response.Body.String())
	}
}

func runBackup(t *testing.T, user *models.User) models.BackupRun {
	t.Helper()
	queued, err := services.GetBackupCoordinator().StartManualBackup(user.ID)
	if err != nil {
		t.Fatalf("queue backup: %v", err)
	}
	run := waitForBackupRunCompletion(t, queued.ID)
	if run.Status != models.BackupStatusSucceeded {
		t.Fatalf("backup status = %s (%s)", run.Status, valueOf(run.ErrorMessage))
	}
	return run
}

func valueOf(message *string) string {
	if message == nil {
		return ""
	}
	return *message
}

func TestBackupConfigAndManualBackup(t *testing.T) {
	env, fixtures := setupSeed(t)
	tools := useBackupTools(t)

	if forbidden := env.Request(t, http.MethodGet, "/api/admin/backups/config", nil, &fixtures.Admin); forbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", forbidden.Code, forbidden.Body.String())
	}
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("cms-backups", nil))
	started := env.Request(t, http.MethodPost, "/api/admin/backups", map[string]string{}, &fixtures.SuperAdmin)
	if started.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", started.Code, started.Body.String())
	}
	var queued models.BackupRun
	testsupport.DecodeJSON(t, started, &queued)

	// A queued backup keeps its destination when the settings change.
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("new-bucket", map[string]interface{}{
		"provider": "s3", "region": "eu-west-1", "access_key": "new-access", "secret_key": "new-secret",
	}))
	startBackupWorker(t)
	run := waitForBackupRunCompletion(t, queued.ID)
	if run.Status != models.BackupStatusSucceeded || run.SnapshotID == "" || run.DatabaseSizeBytes == 0 || run.SiteCount == 0 {
		t.Fatalf("backup = %+v (%s)", run, valueOf(run.ErrorMessage))
	}
	snapshots, err := tools.repository("cms-backups", "").Snapshots(context.Background())
	if err != nil || len(snapshots) != 1 || snapshots[0].ID != run.SnapshotID || !slices.Contains(snapshots[0].Tags, "run:"+run.ID) {
		t.Fatalf("snapshots in the first bucket = %+v, %v", snapshots, err)
	}
	if _, err := os.Stat(filepath.Join(tools.root, "new-bucket")); !os.IsNotExist(err) {
		t.Fatal("the queued backup went to the new destination")
	}

	var repositories []models.BackupRepository
	if err := env.DB.Order("created_at").Find(&repositories).Error; err != nil || len(repositories) != 2 {
		t.Fatalf("repositories = %+v, %v", repositories, err)
	}
	for _, repository := range repositories {
		if !appcrypto.IsEncrypted(repository.AccessKeyEncrypted) || !appcrypto.IsEncrypted(repository.SecretKeyEncrypted) {
			t.Fatal("storage credentials are not encrypted at rest")
		}
	}
	tools.mu.Lock()
	defer tools.mu.Unlock()
	for _, want := range []string{"--exclude-table=public.restore_recovery_states", "--compress=0"} {
		if !slices.Contains(tools.dumpArgs, want) {
			t.Fatalf("pg_dump arguments %v lack %s", tools.dumpArgs, want)
		}
	}
	if !slices.ContainsFunc(tools.dumpArgs, func(arg string) bool {
		return strings.HasPrefix(arg, "--snapshot=") && arg != "--snapshot="
	}) {
		t.Fatalf("pg_dump arguments %v lack the snapshot the files are looked up in", tools.dumpArgs)
	}
}

func TestBackupEncryptionPassword(t *testing.T) {
	env, fixtures := setupSeed(t)
	tools := useBackupTools(t)
	startBackupWorker(t)

	short := env.Request(t, http.MethodPut, "/api/admin/backups/config",
		backupSettings("secure", map[string]interface{}{"encryption_enabled": true, "encryption_password": "too short"}), &fixtures.SuperAdmin)
	if short.Code != http.StatusBadRequest || !strings.Contains(short.Body.String(), "15 characters") {
		t.Fatalf("short password: %d %s", short.Code, short.Body.String())
	}
	missing := env.Request(t, http.MethodPut, "/api/admin/backups/config",
		backupSettings("secure", map[string]interface{}{"encryption_enabled": true}), &fixtures.SuperAdmin)
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("enabling without a password: %d %s", missing.Code, missing.Body.String())
	}

	first := "first backup password"
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("secure", map[string]interface{}{
		"encryption_enabled": true, "encryption_password": first,
	}))
	runBackup(t, &fixtures.SuperAdmin)
	if err := tools.repository("secure", "").Open(context.Background()); !errors.Is(err, restic.ErrWrongPassword) {
		t.Fatalf("open without the password: %v", err)
	}
	if err := tools.repository("secure", first).Open(context.Background()); err != nil {
		t.Fatalf("open with the password: %v", err)
	}

	second := "second backup password"
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("secure", map[string]interface{}{"encryption_password": second}))
	if err := tools.repository("secure", second).Open(context.Background()); err != nil {
		t.Fatalf("open with the new password: %v", err)
	}
	if err := tools.repository("secure", first).Open(context.Background()); !errors.Is(err, restic.ErrWrongPassword) {
		t.Fatalf("the old password still opens the backups: %v", err)
	}
	config, err := services.GetBackupCoordinator().GetConfig()
	if err != nil || !config.EncryptionEnabled {
		t.Fatalf("config = %+v, %v", config, err)
	}

	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("secure", map[string]interface{}{"encryption_enabled": false}))
	if err := tools.repository("secure", "").Open(context.Background()); err != nil {
		t.Fatalf("open after removing the password: %v", err)
	}
	runBackup(t, &fixtures.SuperAdmin)

	// A new location takes over the password of the one it replaces.
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("secure", map[string]interface{}{
		"encryption_enabled": true, "encryption_password": first,
	}))
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("moved", nil))
	runBackup(t, &fixtures.SuperAdmin)
	if err := tools.repository("moved", first).Open(context.Background()); err != nil {
		t.Fatalf("the moved backups do not use the same password: %v", err)
	}
}

func TestBackupIncludesLocalMediaAndRestoresAnOlderVersion(t *testing.T) {
	env, fixtures := setupSeed(t)
	tools := useBackupTools(t)
	mediaDir := enableLocalStorage(t)
	useRestoreInitializer(t)
	startBackupWorker(t)

	writeLocalAsset := func(name, content string) models.Asset {
		t.Helper()
		asset := models.Asset{
			SiteID: fixtures.Site.ID, Filename: name, StorageKey: "uploads/" + uuid.NewString() + "/" + name,
			StorageProvider: "local", URL: "/api/media/" + name, MimeType: "image/png", SizeBytes: int64(len(content)),
		}
		path := filepath.Join(mediaDir, fixtures.Site.ID, filepath.FromSlash(asset.StorageKey))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := env.DB.Create(&asset).Error; err != nil {
			t.Fatal(err)
		}
		return asset
	}
	// Real media dwarfs the folder records restic adds, so the first file is
	// large enough to tell a repeated upload from an incremental one.
	firstContent := make([]byte, 192<<10)
	if _, err := rand.Read(firstContent); err != nil {
		t.Fatal(err)
	}
	firstText := base64.StdEncoding.EncodeToString(firstContent)
	first := writeLocalAsset("first.png", firstText)
	missing := models.Asset{SiteID: fixtures.Site.ID, Filename: "gone.png", StorageKey: "uploads/gone.png",
		StorageProvider: "local", URL: "/gone.png", MimeType: "image/png", SizeBytes: 1}
	if err := env.DB.Create(&missing).Error; err != nil {
		t.Fatal(err)
	}

	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("media", nil))
	older := runBackup(t, &fixtures.SuperAdmin)
	if older.MissingFileCount != 1 || older.TotalSizeBytes <= int64(len(firstText)) {
		t.Fatalf("first backup = %+v", older)
	}
	second := writeLocalAsset("second.png", "second file")
	newer := runBackup(t, &fixtures.SuperAdmin)
	if newer.StoredSizeBytes >= older.StoredSizeBytes/4 || newer.StoredSizeBytes >= newer.TotalSizeBytes {
		t.Fatalf("an almost unchanged backup stored everything again: %+v", newer)
	}

	// The restore brings back the first file and keeps the newer one.
	firstPath := filepath.Join(mediaDir, fixtures.Site.ID, filepath.FromSlash(first.StorageKey))
	if err := os.Remove(firstPath); err != nil {
		t.Fatal(err)
	}
	restore, err := services.GetBackupCoordinator().StartRestore(older.ID, fixtures.SuperAdmin.ID)
	if err != nil {
		t.Fatalf("start restore: %v", err)
	}
	completed := waitForRestoreRunCompletion(t, restore.ID)
	if completed.Status != models.RestoreStatusSucceeded {
		t.Fatalf("restore = %s (%s)", completed.Status, valueOf(completed.ErrorMessage))
	}
	if content, err := os.ReadFile(firstPath); err != nil || string(content) != firstText {
		t.Fatalf("restored file = %q, %v", content, err)
	}
	secondPath := filepath.Join(mediaDir, fixtures.Site.ID, filepath.FromSlash(second.StorageKey))
	if _, err := os.Stat(secondPath); err != nil {
		t.Fatalf("a restore removed a newer file: %v", err)
	}
	tools.mu.Lock()
	defer tools.mu.Unlock()
	if len(tools.restored) != 1 || tools.restored[0] != "dump-1" || !slices.Contains(tools.restoreArgs, "--single-transaction") {
		t.Fatalf("pg_restore got %v with %v", tools.restored, tools.restoreArgs)
	}
	var safety models.BackupRun
	if completed.PreRestoreBackupID == nil {
		t.Fatal("the restore made no safety backup")
	}
	if err := env.DB.First(&safety, "id = ?", *completed.PreRestoreBackupID).Error; err != nil || safety.Status != models.BackupStatusSucceeded || !safety.Protected {
		t.Fatalf("safety backup = %+v, %v", safety, err)
	}
}

// A backup must hold every file its database dump refers to, so files deleted
// while pg_dump runs still belong to it.
func TestBackupIncludesFilesDeletedDuringTheDump(t *testing.T) {
	env, fixtures := setupSeed(t)
	tools := useBackupTools(t)
	mediaDir := enableLocalStorage(t)
	startBackupWorker(t)

	key := "uploads/" + uuid.NewString() + "/only.png"
	assetPath := filepath.Join(mediaDir, fixtures.Site.ID, filepath.FromSlash(key))
	packageRoot, err := plugins.Get().PackageDirectory()
	if err != nil {
		t.Fatal(err)
	}
	pluginID := "sidecar.deleted-during-dump"
	packagePath := filepath.Join(packageRoot, pluginID, "package.zip")
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(packagePath)) })
	for _, path := range []string{assetPath, packagePath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("stored file"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	asset := models.Asset{SiteID: fixtures.Site.ID, Filename: "only.png", StorageKey: key, StorageProvider: "local",
		URL: "/only.png", MimeType: "image/png", SizeBytes: 11}
	if err := env.DB.Create(&asset).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Create(&models.Plugin{ID: pluginID, Name: "Deleted", Kind: string(models.PluginKindSidecar),
		Source: "upload", Version: "1.0.0", Managed: true, Lifecycle: "job"}).Error; err != nil {
		t.Fatal(err)
	}

	tools.onDump = func() error {
		result, err := services.NewAssetDeletionService(env.DB, nil).RequestDeletion(context.Background(), &fixtures.Site, []uuid.UUID{asset.ID})
		if err != nil {
			return err
		}
		if len(result.Pending) != 1 {
			return errors.New("the asset was deleted in spite of the backup")
		}
		return plugins.Get().DeleteSidecar(context.Background(), pluginID)
	}
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("deleted-during-dump", nil))
	run := runBackup(t, &fixtures.SuperAdmin)
	if run.MissingFileCount != 0 {
		t.Fatalf("backup = %+v", run)
	}

	repository := tools.repository("deleted-during-dump", "")
	for directory, file := range map[string]string{
		mediaDir:    fixtures.Site.ID + "/" + key,
		packageRoot: pluginID + "/package.zip",
	} {
		resolved, err := filepath.EvalSymlinks(directory)
		if err != nil {
			t.Fatal(err)
		}
		target := t.TempDir()
		if err := repository.Restore(context.Background(), run.SnapshotID, restic.SnapshotPath(resolved), target, nil); err != nil {
			t.Fatalf("restore %s: %v", directory, err)
		}
		if content, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(file))); err != nil || string(content) != "stored file" {
			t.Fatalf("%s in the backup = %q, %v", file, content, err)
		}
	}
}

func TestRestoreKeepsCurrentBackupSettings(t *testing.T) {
	env, fixtures := setupSeed(t)
	tools := useBackupTools(t)
	useRestoreInitializer(t)
	startBackupWorker(t)

	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("settings", nil))
	backup := runBackup(t, &fixtures.SuperAdmin)
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("settings", map[string]interface{}{
		"encryption_enabled": true, "encryption_password": "password set after the backup", "retention_value": 9,
	}))
	// The fake pg_restore rolls the settings back the way a real one would.
	tools.onRestore = func() error {
		db := database.GetDB()
		if err := db.Model(&models.BackupRepository{}).Where("TRUE").Update("password_encrypted", "").Error; err != nil {
			return err
		}
		return db.Exec("UPDATE plugin_configs SET config_json = jsonb_set(config_json, '{retention_value}', '30') WHERE plugin_id = ?", plugins.BackupPluginID).Error
	}
	restore, err := services.GetBackupCoordinator().StartRestore(backup.ID, fixtures.SuperAdmin.ID)
	if err != nil {
		t.Fatalf("start restore: %v", err)
	}
	if completed := waitForRestoreRunCompletion(t, restore.ID); completed.Status != models.RestoreStatusSucceeded {
		t.Fatalf("restore = %s (%s)", completed.Status, valueOf(completed.ErrorMessage))
	}
	config, err := services.GetBackupCoordinator().GetConfig()
	if err != nil || !config.EncryptionEnabled || config.RetentionValue != 9 || !config.Enabled {
		t.Fatalf("settings after restore = %+v, %v", config, err)
	}
}

func TestMaintenanceDrainWaitsForRunningBackup(t *testing.T) {
	env, fixtures := setupSeed(t)
	useBackupTools(t)

	dumpStarted := make(chan struct{})
	allowDump := make(chan struct{})
	var dumpStartedOnce sync.Once
	restoreCommands := services.SetBackupCommandRunnerForTests(nil, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if len(args) == 1 && args[0] == "--version" {
			return []byte(name + " (PostgreSQL) 17.6"), nil
		}
		if name != "pg_dump" {
			return nil, nil
		}
		dumpStartedOnce.Do(func() { close(dumpStarted) })
		select {
		case <-allowDump:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return nil, os.WriteFile(args[slices.Index(args, "--file")+1], []byte("dump"), 0o600)
	})
	t.Cleanup(restoreCommands)

	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("drain-test", nil))
	run, err := services.GetBackupCoordinator().StartManualBackup(fixtures.SuperAdmin.ID)
	if err != nil {
		t.Fatalf("queue manual backup: %v", err)
	}

	closeGate, _, err := services.InitializeMaintenanceWorkGate(context.Background(), env.DB, nil)
	if err != nil {
		t.Fatalf("initialize maintenance work gate: %v", err)
	}
	defer func() {
		if err := closeGate(); err != nil {
			t.Errorf("close maintenance work gate: %v", err)
		}
	}()
	startBackupWorker(t)

	select {
	case <-dumpStarted:
	case <-time.After(backupJobTimeout):
		t.Fatal("backup did not start pg_dump")
	}

	maintenanceCtx, releaseMaintenance, err := services.HoldMaintenanceLease(
		context.Background(), env.DB, "test-backup-drain", "test backup drain",
	)
	if err != nil {
		t.Fatalf("hold maintenance lease: %v", err)
	}
	maintenanceReleased := false
	defer func() {
		if !maintenanceReleased {
			releaseMaintenance()
		}
	}()

	refreshDone := make(chan error, 1)
	go func() { refreshDone <- services.RefreshMaintenanceState(env.DB) }()
	barrierAcquired := make(chan func(), 1)
	barrierErrors := make(chan error, 1)
	go func() {
		release, barrierErr := services.HoldRestoreTrafficBarrier(maintenanceCtx, env.DB)
		if barrierErr != nil {
			barrierErrors <- barrierErr
			return
		}
		barrierAcquired <- release
	}()

	select {
	case refreshErr := <-refreshDone:
		t.Fatalf("maintenance drain completed while pg_dump was running: %v", refreshErr)
	case release := <-barrierAcquired:
		release()
		t.Fatal("maintenance barrier opened while pg_dump was running")
	case barrierErr := <-barrierErrors:
		t.Fatalf("maintenance barrier failed while waiting for backup: %v", barrierErr)
	case <-time.After(200 * time.Millisecond):
	}

	close(allowDump)
	if err := <-refreshDone; err != nil {
		t.Fatalf("drain after backup completion: %v", err)
	}
	var releaseBarrier func()
	select {
	case releaseBarrier = <-barrierAcquired:
	case barrierErr := <-barrierErrors:
		t.Fatalf("acquire barrier after backup completion: %v", barrierErr)
	case <-time.After(backupJobTimeout):
		t.Fatal("maintenance barrier did not open after backup completed")
	}

	completed := waitForBackupRunCompletion(t, run.ID)
	if completed.Status != models.BackupStatusSucceeded {
		t.Fatalf("backup status before barrier opened = %s (%s)", completed.Status, valueOf(completed.ErrorMessage))
	}
	releaseBarrier()
	releaseMaintenance()
	maintenanceReleased = true
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("resume after backup drain test: %v", err)
	}
}

func TestExpiredBackupsAreRemovedFromTheRepositoryThatHoldsThem(t *testing.T) {
	env, fixtures := setupSeed(t)
	tools := useBackupTools(t)
	startBackupWorker(t)

	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("old-bucket", nil))
	old := runBackup(t, &fixtures.SuperAdmin)
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("new-bucket", nil))
	current := runBackup(t, &fixtures.SuperAdmin)

	expired := time.Now().UTC().Add(-time.Hour)
	if err := env.DB.Model(&models.BackupRun{}).Where("id = ?", old.ID).Update("retention_expires_at", expired).Error; err != nil {
		t.Fatal(err)
	}
	services.WakeBackupWorkerForTests(env.DB)
	waitForBackupRunsDeleted(t, []string{old.ID})
	if snapshots, err := tools.repository("old-bucket", "").Snapshots(context.Background()); err != nil || len(snapshots) != 0 {
		t.Fatalf("expired snapshot is still stored: %+v, %v", snapshots, err)
	}
	if snapshots, err := tools.repository("new-bucket", "").Snapshots(context.Background()); err != nil || len(snapshots) != 1 || snapshots[0].ID != current.SnapshotID {
		t.Fatalf("current snapshot = %+v, %v", snapshots, err)
	}
	var repository models.BackupRepository
	if err := env.DB.First(&repository, "bucket = ?", "old-bucket").Error; err != nil || repository.PruneRequestedAt == nil || repository.LockHost != "" {
		t.Fatalf("old repository = %+v, %v", repository, err)
	}
}

func TestDeleteBackupRemovesItsSnapshot(t *testing.T) {
	env, fixtures := setupSeed(t)
	tools := useBackupTools(t)
	startBackupWorker(t)
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("delete", nil))
	kept := runBackup(t, &fixtures.SuperAdmin)
	removed := runBackup(t, &fixtures.SuperAdmin)

	if response := env.Request(t, http.MethodDelete, "/api/admin/backups/"+removed.ID, nil, &fixtures.SuperAdmin); response.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", response.Code, response.Body.String())
	}
	snapshots, err := tools.repository("delete", "").Snapshots(context.Background())
	if err != nil || len(snapshots) != 1 || snapshots[0].ID != kept.SnapshotID {
		t.Fatalf("snapshots after delete = %+v, %v", snapshots, err)
	}
	var stored models.BackupRun
	if err := env.DB.First(&stored, "id = ?", removed.ID).Error; err != nil || stored.Status != models.BackupStatusDeleted {
		t.Fatalf("deleted run = %+v, %v", stored, err)
	}
}

func TestBackupHistoryIsRebuiltFromStorage(t *testing.T) {
	env, fixtures := setupSeed(t)
	useBackupTools(t)
	startBackupWorker(t)
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("history", nil))
	lost := runBackup(t, &fixtures.SuperAdmin)

	// The database that knew about the backup is gone.
	for _, statement := range []string{"DELETE FROM backup_runs", "DELETE FROM backup_repositories"} {
		if err := env.DB.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("history", nil))
	runBackup(t, &fixtures.SuperAdmin)

	var imported models.BackupRun
	if err := env.DB.First(&imported, "id = ?", lost.ID).Error; err != nil {
		t.Fatalf("the earlier backup was not found again: %v", err)
	}
	if imported.Status != models.BackupStatusSucceeded || imported.SnapshotID != lost.SnapshotID ||
		imported.SchemaVersion != lost.SchemaVersion || imported.RetentionExpiresAt == nil || imported.RetentionExpiresAt.Before(time.Now()) {
		t.Fatalf("imported backup = %+v", imported)
	}
}

func TestLocalFileDeletionWaitsForARunningBackup(t *testing.T) {
	env, fixtures := setupSeed(t)
	mediaDir := enableLocalStorage(t)
	key := "uploads/" + uuid.NewString() + "/original.png"
	path := filepath.Join(mediaDir, fixtures.Site.ID, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}
	asset := models.Asset{SiteID: fixtures.Site.ID, Filename: "a.png", StorageKey: key, StorageProvider: "local",
		URL: "/a.png", MimeType: "image/png", SizeBytes: 5}
	if err := env.DB.Create(&asset).Error; err != nil {
		t.Fatal(err)
	}

	_, release, err := coordination.TryHoldAdvisoryLock(context.Background(), env.DB, coordination.BackupRepositoryLock, 0)
	if err != nil {
		t.Fatalf("hold the backup lock: %v", err)
	}
	result, err := services.NewAssetDeletionService(env.DB, nil).RequestDeletion(context.Background(), &fixtures.Site, []uuid.UUID{asset.ID})
	if err != nil || len(result.Pending) != 1 {
		release()
		t.Fatalf("deletion during a backup = %+v, %v", result, err)
	}
	if _, err := os.Stat(path); err != nil {
		release()
		t.Fatalf("a file was deleted during a backup: %v", err)
	}
	var pending models.Asset
	if err := env.DB.First(&pending, "id = ?", asset.ID).Error; err != nil || pending.DeletionAttempts != 0 {
		release()
		t.Fatalf("a postponed deletion counted as a failure: %+v, %v", pending, err)
	}
	release()

	if err := services.NewAssetDeletionService(env.DB, nil).RetryPending(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the file was not deleted after the backup: %v", err)
	}
}

func TestDeleteBackupCannotRemovePendingRestoreTarget(t *testing.T) {
	env, fixtures := setupSeed(t)
	useBackupTools(t)
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("restore-target", nil))
	worker, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		services.GetBackupCoordinator().RunPending(worker, "integration-restore-target")
	}()
	target := runBackup(t, &fixtures.SuperAdmin)
	// The restore stays queued while no worker runs.
	stopWorker()
	<-workerDone

	coordinator := services.GetBackupCoordinator()
	if _, err := coordinator.StartRestore(target.ID, fixtures.SuperAdmin.ID); err != nil {
		t.Fatalf("queue restore: %v", err)
	}
	if err := coordinator.DeleteBackup(context.Background(), target.ID); !errors.Is(err, services.ErrBackupJobRunning) {
		t.Fatalf("delete queued restore target error = %v, want active-job conflict", err)
	}
	var stored models.BackupRun
	if err := env.DB.First(&stored, "id = ?", target.ID).Error; err != nil || stored.Status != models.BackupStatusSucceeded {
		t.Fatalf("queued restore target = %+v, %v", stored, err)
	}
}

func TestRestoreOntoANewServerStaysPausedUntilActivated(t *testing.T) {
	env, fixtures := setupSeed(t)
	tools := useBackupTools(t)
	useRestoreInitializer(t)
	startBackupWorker(t)
	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("moving", nil))
	backup := runBackup(t, &fixtures.SuperAdmin)
	repository := tools.repository("moving", "")

	stored, err := services.ListStoredBackups(context.Background(), repository)
	if err != nil || len(stored) != 1 || stored[0].ID != backup.ID || stored[0].SnapshotID != backup.SnapshotID {
		t.Fatalf("stored backups = %+v, %v", stored, err)
	}
	coordinator := services.GetBackupCoordinator()
	if err := coordinator.RestoreOntoNewServer(context.Background(), repository, stored[0], func(string) {}); !errors.Is(err, services.ErrNewServerInUse) {
		t.Fatalf("restore over an instance in use: %v", err)
	}

	// A new server's database is empty until the dump brings the content back.
	var users []models.User
	if err := env.DB.Find(&users).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Exec("TRUNCATE users CASCADE").Error; err != nil {
		t.Fatal(err)
	}
	sessionID := uuid.NewString()
	tools.onRestore = func() error {
		db := database.GetDB()
		if err := db.Create(&users).Error; err != nil {
			return err
		}
		now := time.Now()
		if err := db.Create(&models.UserSession{ID: sessionID, UserID: users[0].ID, ExpiresAt: now.Add(time.Hour)}).Error; err != nil {
			return err
		}
		if err := db.Create(&models.SiteEmailOutboxMessage{SiteID: fixtures.Site.ID, Kind: models.EmailKindFormReply,
			Recipients: []string{"visitor@example.com"}, Subject: "Thanks", ExpiresAt: now.Add(time.Hour)}).Error; err != nil {
			return err
		}
		return db.Create(&models.EmailOutboxMessage{UserID: users[0].ID, Kind: models.EmailKindPasswordReset,
			Recipient: "queued@example.com", Subject: "Reset", ExpiresAt: now.Add(time.Hour)}).Error
	}
	if err := coordinator.RestoreOntoNewServer(context.Background(), repository, stored[0], func(string) {}); err != nil {
		t.Fatalf("restore onto a new server: %v", err)
	}
	if !services.IsInstancePaused() {
		t.Fatal("the restored copy is not paused")
	}
	var session models.UserSession
	if err := env.DB.First(&session, "id = ?", sessionID).Error; err != nil || session.RevokedAt == nil {
		t.Fatalf("restored session = %+v, %v", session, err)
	}
	var message models.EmailOutboxMessage
	if err := env.DB.First(&message, "recipient = ?", "queued@example.com").Error; err != nil || message.Status != models.EmailOutboxStatusFailed {
		t.Fatalf("queued email = %+v, %v", message, err)
	}
	var siteMessage models.SiteEmailOutboxMessage
	if err := env.DB.First(&siteMessage).Error; err != nil || siteMessage.Status != models.EmailOutboxStatusFailed {
		t.Fatalf("queued site email = %+v, %v", siteMessage, err)
	}
	var run models.BackupRun
	if err := env.DB.First(&run, "id = ?", backup.ID).Error; err != nil || run.Status != models.BackupStatusSucceeded || run.SnapshotID != backup.SnapshotID {
		t.Fatalf("restored backup history = %+v, %v", run, err)
	}
	var plugin models.Plugin
	if err := env.DB.First(&plugin, "id = ?", plugins.BackupPluginID).Error; err != nil || plugin.Enabled {
		t.Fatalf("backups stayed on in the copy: %+v, %v", plugin, err)
	}
	if _, err := coordinator.StartManualBackup(fixtures.SuperAdmin.ID); !errors.Is(err, services.ErrBackupDisabled) {
		t.Fatalf("backup in a paused copy: %v", err)
	}
	// Restoring here would load an instance that is not paused.
	refused := env.Request(t, http.MethodPost, "/api/admin/backups/"+backup.ID+"/restore", map[string]string{}, &fixtures.SuperAdmin)
	if refused.Code != http.StatusBadRequest || !strings.Contains(refused.Body.String(), services.ErrRestorePaused.Error()) {
		t.Fatalf("restore in a paused copy: %d %s", refused.Code, refused.Body.String())
	}
	var queued int64
	if err := env.DB.Model(&models.RestoreRun{}).Count(&queued).Error; err != nil || queued != 0 {
		t.Fatalf("restores queued in a paused copy = %d, %v", queued, err)
	}

	if err := services.ActivateInstance(env.DB); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatal(err)
	}
	if services.IsInstancePaused() {
		t.Fatal("the copy is still paused after activation")
	}
	if err := services.ActivateInstance(env.DB); !errors.Is(err, services.ErrNotPaused) {
		t.Fatalf("second activation: %v", err)
	}
}

func TestBackupConfigCannotEnableWithoutCredentials(t *testing.T) {
	env, fixtures := setupSeed(t)

	updated := env.Request(t, http.MethodPut, "/api/admin/backups/config", backupSettings("cms-backups", map[string]interface{}{
		"access_key": "", "secret_key": "",
	}), &fixtures.SuperAdmin)
	if updated.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", updated.Code, updated.Body.String())
	}
	if !strings.Contains(updated.Body.String(), "access_key") || !strings.Contains(updated.Body.String(), "secret_key") {
		t.Fatalf("expected missing credential details, got %s", updated.Body.String())
	}
}

func TestBackupConfigCanDisableFromIncompleteEnabledState(t *testing.T) {
	env, fixtures := setupSeed(t)

	if err := env.DB.Create(&models.PluginConfig{
		PluginID:  plugins.BackupPluginID,
		ScopeType: string(models.PluginScopeGlobal),
		ScopeID:   "",
		ConfigJSON: models.JSONMap{
			"provider": "r2", "bucket": "cms-backups", "endpoint": "https://r2.example.com", "prefix": "backups",
			"schedule_value": 24, "schedule_unit": "hours", "retention_value": 30, "retention_unit": "days",
		},
		SecretJSONEncrypted: "",
	}).Error; err != nil {
		t.Fatalf("seed invalid backup config: %v", err)
	}
	if err := env.DB.Model(&models.Plugin{}).
		Where("id = ?", plugins.BackupPluginID).
		Updates(map[string]interface{}{
			"enabled":       true,
			"runtime_state": string(models.PluginRuntimeStateFailed),
			"health_status": string(models.PluginHealthFailed),
		}).Error; err != nil {
		t.Fatalf("enable backup plugin: %v", err)
	}

	updated := env.Request(t, http.MethodPut, "/api/admin/backups/config", map[string]interface{}{
		"enabled": false,
	}, &fixtures.SuperAdmin)
	if updated.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", updated.Code, updated.Body.String())
	}
	if !strings.Contains(updated.Body.String(), `"enabled":false`) {
		t.Fatalf("expected backup plugin to be disabled, got %s", updated.Body.String())
	}
}

func TestBackupRunFailsWhenPostgresClientIsOutdated(t *testing.T) {
	env, fixtures := setupSeed(t)
	useBackupTools(t)

	var dumped atomic.Bool
	restoreCommands := services.SetBackupCommandRunnerForTests(nil, func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if len(args) == 1 && args[0] == "--version" {
			return []byte(name + " (PostgreSQL) 9.6.24"), nil
		}
		dumped.Store(true)
		return []byte(""), nil
	})
	t.Cleanup(restoreCommands)

	saveBackupSettings(t, env, &fixtures.SuperAdmin, backupSettings("cms-backups", nil))
	started := env.Request(t, http.MethodPost, "/api/admin/backups", map[string]string{}, &fixtures.SuperAdmin)
	if started.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", started.Code, started.Body.String())
	}
	var queued models.BackupRun
	testsupport.DecodeJSON(t, started, &queued)
	startBackupWorker(t)

	run := waitForBackupRunCompletion(t, queued.ID)
	if run.Status != models.BackupStatusFailed || !strings.Contains(valueOf(run.ErrorMessage), "pg_dump 9.6 is older than PostgreSQL") {
		t.Fatalf("expected the run to fail on the outdated client, got status %s error %s", run.Status, valueOf(run.ErrorMessage))
	}
	if dumped.Load() {
		t.Fatal("expected no dump with an outdated client")
	}
}

func useRestoreInitializer(t *testing.T) {
	t.Helper()
	t.Cleanup(services.GetBackupCoordinator().SetSharedInitializer(services.SharedInitializer{
		EnsureSystemRoles: middleware.EnsureSystemRoles,
		SyncPlugins:       func() error { return plugins.Get().SyncRegistry() },
	}))
}

// Restic runs take a few seconds each, so jobs get more time than queries.
const backupJobTimeout = 60 * time.Second

func waitForBackupRunsDeleted(t *testing.T, runIDs []string) {
	t.Helper()
	deadline := time.Now().Add(backupJobTimeout)
	for time.Now().Before(deadline) {
		var count int64
		if err := database.GetDB().Model(&models.BackupRun{}).
			Where("id IN ? AND status = ?", runIDs, models.BackupStatusDeleted).
			Count(&count).Error; err != nil {
			t.Fatalf("count removed backup runs: %v", err)
		}
		if int(count) == len(runIDs) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d backup runs to be removed", len(runIDs))
}

func startBackupWorker(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		services.GetBackupCoordinator().RunPending(ctx, "integration-"+strings.ReplaceAll(t.Name(), "/", "-"))
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(backupJobTimeout):
			t.Errorf("backup worker did not stop")
		}
	})
}

func waitForBackupRunCompletion(t *testing.T, runID string) models.BackupRun {
	t.Helper()
	deadline := time.Now().Add(backupJobTimeout)
	for time.Now().Before(deadline) {
		var run models.BackupRun
		if err := database.GetDB().First(&run, "id = ?", runID).Error; err != nil {
			t.Fatalf("load backup run: %v", err)
		}
		if run.Status != models.BackupStatusPending && run.Status != models.BackupStatusRunning {
			return run
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for backup run %s", runID)
	return models.BackupRun{}
}

func waitForRestoreRunCompletion(t *testing.T, runID string) models.RestoreRun {
	t.Helper()
	deadline := time.Now().Add(backupJobTimeout)
	for time.Now().Before(deadline) {
		var run models.RestoreRun
		if database.GetDB() == nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if err := database.GetDB().First(&run, "id = ?", runID).Error; err != nil {
			// The row is briefly missing between pg_restore and the merge that
			// brings it back, and the pool is closed while the schema reloads.
			if errors.Is(err, gorm.ErrRecordNotFound) || strings.Contains(err.Error(), "database is closed") {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			t.Fatalf("load restore run: %v", err)
		}
		if run.Status != models.RestoreStatusPending && run.Status != models.RestoreStatusRunning {
			return run
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for restore run %s", runID)
	return models.RestoreRun{}
}
