package integration

import (
	"context"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
	"github.com/google/uuid"
)

func TestRestoredDeletionQueuesRetainTombstonesWithoutExternalDeletion(t *testing.T) {
	env, fixtures := setupSeed(t)
	if err := env.DB.Model(&fixtures.Asset).Updates(map[string]any{
		"deletion_pending": true, "deletion_last_error": services.RecoveryDeletionQuarantine,
	}).Error; err != nil {
		t.Fatal(err)
	}
	variant := models.AssetVariant{ID: uuid.New(), SiteID: fixtures.Site.ID, AssetID: fixtures.Asset.ID,
		Name: "retained", Kind: models.AssetVariantKindCustom, Status: models.AssetVariantStatusReady,
		StorageKey: "retained.png", URL: "https://cdn.example.com/retained.png", MimeType: "image/png",
		SizeBytes: 1, Width: 1, Height: 1, Transform: models.JSONMap{},
		DeletionPending: true, DeletionLastError: services.RecoveryDeletionQuarantine}
	if err := env.DB.Create(&variant).Error; err != nil {
		t.Fatal(err)
	}
	fakeStorage := &fakeStorageClient{}
	factory := func(*models.Site) storage.Client { return fakeStorage }
	assets := services.NewAssetDeletionService(env.DB, factory)
	variants := services.NewImageVariantService(env.DB, webhooksvc.EventContext{Suppress: true})
	if err := assets.RetryPending(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	if err := variants.RetryDeletions(context.Background(), 100, factory); err != nil {
		t.Fatal(err)
	}
	if len(fakeStorage.deletedKeys) != 0 {
		t.Fatal("restored pending work deleted objects in the abandoned timeline")
	}
	if err := env.DB.First(&variant, "id=?", variant.ID).Error; err != nil || !variant.DeletionPending {
		t.Fatalf("restore discarded or resurrected a deletion tombstone: %v", err)
	}
	if err := env.DB.First(&fixtures.Asset, "id=?", fixtures.Asset.ID).Error; err != nil || !fixtures.Asset.DeletionPending {
		t.Fatalf("restore resurrected an asset with potentially missing bytes: %v", err)
	}

	// The same background queues remain paused while an older writer is active,
	// even for work that does not carry a recovery quarantine marker.
	head, err := database.ExpectedMigrationVersion()
	if err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Exec("UPDATE schema_migrations SET version=?", head+1).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = env.DB.Exec("UPDATE schema_migrations SET version=?", head).Error })
	if err := env.DB.Model(&variant).Update("deletion_last_error", "").Error; err != nil {
		t.Fatal(err)
	}
	if err := variants.RetryDeletions(context.Background(), 100, factory); err != nil {
		t.Fatal(err)
	}
	if len(fakeStorage.deletedKeys) != 0 {
		t.Fatal("older application resumed destructive variant cleanup")
	}
}
