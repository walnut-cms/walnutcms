package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
	"github.com/google/uuid"
)

// After a rollback the database is ahead of the running release. Editing stays
// available; only work that would lose a newer release's data waits.
func TestOlderReleaseKeepsAuthoringOpenWhileProtectingNewerData(t *testing.T) {
	env, fixtures := setupSeed(t)
	head, err := database.ExpectedMigrationVersion()
	if err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Exec("UPDATE schema_migrations SET version=?", head+1).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = env.DB.Exec("UPDATE schema_migrations SET version=?", head).Error })
	content := services.NewContentService(env.DB)

	article := fixtures.ArticleType
	input := services.ContentTypeInput{
		Key: article.Key, Name: "Articles (edited after rollback)", Schema: article.Schema,
		TitleField: article.TitleField, SlugField: article.SlugField,
	}
	if _, err := content.CreateOrUpdateContentType(fixtures.Site.ID, input, true); err != nil {
		t.Fatalf("content type editing was blocked after a rollback: %v", err)
	}
	newerSchema := models.JSONMap{}
	for key, value := range article.Schema {
		newerSchema[key] = value
	}
	newerSchema["layout"] = "two_column"
	if err := env.DB.Model(&models.ContentType{}).Where("id = ?", article.ID).Update("schema", newerSchema).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := content.CreateOrUpdateContentType(fixtures.Site.ID, input, true); !errors.Is(err, database.ErrRetainedNewerData) {
		t.Fatalf("saving would have dropped a newer release's content type setting: %v", err)
	}

	if err := database.RequireRewritableTables(env.DB, &models.WorkflowStage{}); err != nil {
		t.Fatalf("workflow editing was blocked without newer columns: %v", err)
	}
	if err := env.DB.Exec("ALTER TABLE workflow_stages ADD COLUMN newer_stage_setting text").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = env.DB.Exec("ALTER TABLE workflow_stages DROP COLUMN IF EXISTS newer_stage_setting").Error })
	if err := database.RequireRewritableTables(env.DB, &models.WorkflowStage{}); !errors.Is(err, database.ErrRetainedNewerData) {
		t.Fatalf("recreating workflow stages would reset a newer column: %v", err)
	}

	fakeStorage := &fakeStorageClient{}
	assets := services.NewAssetDeletionService(env.DB, func(*models.Site) storage.Client { return fakeStorage })
	result, err := assets.RequestDeletion(context.Background(), &fixtures.Site, []uuid.UUID{fixtures.Asset.ID})
	if err != nil {
		t.Fatalf("asset deletion was blocked after a rollback: %v", err)
	}
	if len(result.Pending) != 1 || len(result.Deleted) != 0 || len(fakeStorage.deletedKeys) != 0 {
		t.Fatalf("asset bytes were purged while a newer release's data is retained: %+v %v", result, fakeStorage.deletedKeys)
	}
	var asset models.Asset
	if err := env.DB.First(&asset, "id = ?", fixtures.Asset.ID).Error; err != nil || !asset.DeletionPending {
		t.Fatalf("deleted asset is not hidden: %v", err)
	}

	if err := services.DeleteSiteGuarded(fixtures.SecondarySite.ID, services.SiteDeletionAudit{}); !errors.Is(err, database.ErrRetainedNewerData) {
		t.Fatalf("site deletion ran without seeing newer tables: %v", err)
	}
}
