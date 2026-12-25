package systemupdate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/restic/restictest"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
	"github.com/walnut-cms/walnutcms/internal/testdatabase"
)

func TestRecoveryPointMediaIsSnapshottedVerifiedAndRestored(t *testing.T) {
	restictest.Require(t)
	t.Cleanup(func() { _ = storage.ConfigureLocal("", "") })
	ctx := context.Background()
	connection := testdatabase.IsolatedURL(t)
	if err := database.RunMigrations(connection); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenWithPool(ctx, connection, 2, 1, time.Minute, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	media := t.TempDir()
	agent := writeAgentEnv(t, "APP_URL=https://cms.example.com\nLOCAL_STORAGE_DIR="+media+"\n"+
		"WALNUTCMS_RECOVERY_STORAGE_PROVIDER=local\nWALNUTCMS_RECOVERY_ENCRYPTION_KEY="+strings.Repeat("ab", 32)+"\n")
	agent.config.StateDir = t.TempDir()

	for _, site := range []models.Site{
		{ID: "local-site", Name: "Local", StorageProvider: string(storage.ProviderLocal)},
		{ID: "bucket-site", Name: "Bucket", StorageProvider: string(storage.ProviderR2), R2Bucket: "bucket"},
	} {
		if err := db.Session(&gorm.Session{SkipHooks: true}).Create(&site).Error; err != nil {
			t.Fatal(err)
		}
	}
	writeFile := func(key, body string) string {
		path := filepath.Join(media, "local-site", filepath.FromSlash(key))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	addAsset := func(site, provider, key string) models.Asset {
		asset := models.Asset{ID: uuid.New(), SiteID: site, Filename: filepath.Base(key), StorageKey: key,
			StorageProvider: provider, MimeType: "image/png", URL: "/" + key}
		if err := db.Create(&asset).Error; err != nil {
			t.Fatal(err)
		}
		return asset
	}
	photo := writeFile("uploads/photo.png", "photo")
	addAsset("local-site", "local", "uploads/photo.png")
	writeFile("uploads/report.png", "report")
	addAsset("local-site", "local", "uploads/report.png")
	addAsset("local-site", "local", "uploads/gone.png")
	// A bucket's files stay in the bucket and are not part of the point.
	addAsset("bucket-site", "r2", "uploads/remote.png")
	// Unfinished uploads are not stored objects.
	writeFile("uploads/.upload-1234", "partial")

	point := RecoveryPoint{OperationID: "operation-1"}
	if err := agent.snapshotLocalMedia(ctx, db, &point); err != nil {
		t.Fatal(err)
	}
	if point.Media == nil || point.Media.SnapshotID == "" || point.Media.Files != 2 || point.Media.Missing != 1 {
		t.Fatalf("media = %+v", point.Media)
	}
	if err := agent.verifyRecoveryMedia(ctx, db, point); err != nil {
		t.Fatalf("verify the snapshot: %v", err)
	}
	repository, err := agent.recoveryMediaRepository()
	if err != nil {
		t.Fatal(err)
	}
	stored, err := repository.Files(ctx, point.Media.SnapshotID, point.Media.Directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 2 || !stored["local-site/uploads/photo.png"] || stored["local-site/uploads/.upload-1234"] {
		t.Fatalf("snapshot files = %v", stored)
	}

	// A database that references a file the snapshot lacks fails verification.
	late := addAsset("local-site", "local", "uploads/late.png")
	writeFile("uploads/late.png", "late")
	if err := agent.verifyRecoveryMedia(ctx, db, point); err == nil {
		t.Fatal("a file missing from the snapshot passed verification")
	}
	if err := db.Delete(&late).Error; err != nil {
		t.Fatal(err)
	}

	// A rollback brings back a deleted file and keeps a newer one.
	if err := os.Remove(photo); err != nil {
		t.Fatal(err)
	}
	if err := agent.verifyRestoredMedia(ctx, db, point); err == nil {
		t.Fatal("a removed file passed the activation check")
	}
	if err := agent.restoreLocalMedia(ctx, point); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(photo); err != nil || string(body) != "photo" {
		t.Fatalf("restored file = %q, %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(media, "local-site", "uploads", "late.png")); err != nil {
		t.Fatalf("a newer file was removed: %v", err)
	}
	if err := agent.verifyRestoredMedia(ctx, db, point); err != nil {
		t.Fatalf("activation check after the restore: %v", err)
	}

	// The next point builds on the same repository.
	next := RecoveryPoint{OperationID: "operation-2"}
	if err := agent.snapshotLocalMedia(ctx, db, &next); err != nil {
		t.Fatal(err)
	}
	if next.Media == nil || next.Media.SnapshotID == point.Media.SnapshotID {
		t.Fatalf("second point media = %+v", next.Media)
	}

	// Without a reachable directory, as in a Compose install, the point is
	// made without the files instead of blocking the update.
	unreachable := writeAgentEnv(t, "APP_URL=https://cms.example.com\n")
	skipped := RecoveryPoint{OperationID: "operation-3"}
	if err := unreachable.snapshotLocalMedia(ctx, db, &skipped); err != nil || skipped.Media != nil {
		t.Fatalf("unreachable media = %+v, %v", skipped.Media, err)
	}
}
