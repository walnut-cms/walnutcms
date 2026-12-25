package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/handlers/admin"
	"github.com/walnut-cms/walnutcms/internal/imageprocessing"
	"github.com/walnut-cms/walnutcms/internal/imageworker"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type fakeStorageClient struct {
	uploadedKeys   []string
	deletedKeys    []string
	deleteFailures int
	objects        map[string][]byte
	onUpload       func(string)
	onDownload     func(string)
	downloadError  error
}

func (f *fakeStorageClient) Upload(ctx context.Context, key string, contentType string, body io.Reader, contentLength int64) (*storage.UploadResult, error) {
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	if f.objects == nil {
		f.objects = map[string][]byte{}
	}
	f.objects[key] = data
	f.uploadedKeys = append(f.uploadedKeys, key)
	if f.onUpload != nil {
		f.onUpload(key)
	}
	return &storage.UploadResult{
		PublicURL:  "https://cdn.example.com/" + key,
		StorageKey: key,
	}, nil
}

func (f *fakeStorageClient) DeleteObject(ctx context.Context, key string) error {
	f.deletedKeys = append(f.deletedKeys, key)
	if f.deleteFailures > 0 {
		f.deleteFailures--
		return errors.New("temporary storage failure")
	}
	delete(f.objects, key)
	return nil
}

func (f *fakeStorageClient) Download(ctx context.Context, key string) (io.ReadCloser, error) {
	if f.onDownload != nil {
		f.onDownload(key)
	}
	if f.downloadError != nil {
		return nil, f.downloadError
	}
	data, ok := f.objects[key]
	if !ok {
		return nil, errors.New("object not found")
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func testPNGBytes() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 32; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 7), G: uint8(y * 11), B: 80, A: 255})
		}
	}
	var result bytes.Buffer
	_ = png.Encode(&result, img)
	return result.Bytes()
}

func (f *fakeStorageClient) GetPublicURL(key string) string {
	return "https://cdn.example.com/" + key
}

func (f *fakeStorageClient) GetSignedURL(ctx context.Context, key string, expiresIn int64) (string, error) {
	return "https://cdn.example.com/signed/" + key, nil
}

// fakeEmailService reports email as configured. Queued messages are read
// with deliverQueuedEmails.
type fakeEmailService struct{}

func (f *fakeEmailService) IsConfigured() bool {
	return true
}

func TestCategoriesTagsFormsAssetsUsersAndAPIKeys(t *testing.T) {
	env, fixtures := setupSeed(t)

	restoreStorage := admin.SetStorageClientFactoryForTests(func(site *models.Site) storage.Client {
		return &fakeStorageClient{}
	})
	defer restoreStorage()

	emailDouble := &fakeEmailService{}
	restoreEmail := admin.SetEmailServiceFactoryForTests(func() admin.EmailAvailability {
		return emailDouble
	})
	defer restoreEmail()

	contentTypes := env.Request(t, http.MethodGet, "/api/admin/site-1/content-types", nil, &fixtures.Author)
	if contentTypes.Code != http.StatusOK || !strings.Contains(contentTypes.Body.String(), `"key":"article"`) {
		t.Fatalf("expected content types, got %d: %s", contentTypes.Code, contentTypes.Body.String())
	}

	taxonomies := env.Request(t, http.MethodGet, "/api/admin/site-1/taxonomies", nil, &fixtures.Author)
	if taxonomies.Code != http.StatusOK || !strings.Contains(taxonomies.Body.String(), `"key":"categories"`) {
		t.Fatalf("expected taxonomy definitions, got %d: %s", taxonomies.Code, taxonomies.Body.String())
	}

	apiKeyHeader := fixtures.APIKeySecret
	publicArticles := httptest.NewRequest(http.MethodGet, "/api/v1/site-1/content/article?taxonomy[categories]=news", nil)
	publicArticles.Header.Set("Authorization", "Bearer "+apiKeyHeader)
	publicArticlesRes := httptest.NewRecorder()
	env.Router.ServeHTTP(publicArticlesRes, publicArticles)
	if publicArticlesRes.Code != http.StatusOK || !strings.Contains(publicArticlesRes.Body.String(), `"display_title":"Hello World"`) {
		t.Fatalf("expected public content success, got %d: %s", publicArticlesRes.Code, publicArticlesRes.Body.String())
	}

	createFormWithoutSchema := env.Request(t, http.MethodPost, "/api/admin/site-1/forms", map[string]interface{}{
		"name":        "Newsletter",
		"slug":        "newsletter",
		"description": "Newsletter form",
		"is_active":   true,
	}, &fixtures.Editor)
	if createFormWithoutSchema.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for form without fields, got %d: %s", createFormWithoutSchema.Code, createFormWithoutSchema.Body.String())
	}

	createFormWithHoneypotCollision := env.Request(t, http.MethodPost, "/api/admin/site-1/forms", map[string]interface{}{
		"name": "Invalid honeypot",
		"slug": "invalid-honeypot",
		"schema": map[string]interface{}{"fields": []interface{}{
			map[string]interface{}{"key": "website", "label": "Website", "type": "text"},
		}},
		"settings": map[string]interface{}{"honeypot_field": "website"},
	}, &fixtures.Editor)
	if createFormWithHoneypotCollision.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for honeypot collision, got %d: %s", createFormWithHoneypotCollision.Code, createFormWithHoneypotCollision.Body.String())
	}

	updateFormWithHoneypotCollision := env.Request(t, http.MethodPut, "/api/admin/site-1/forms/"+fixtures.Form.ID.String(), map[string]interface{}{
		"schema": map[string]interface{}{"fields": []interface{}{
			map[string]interface{}{"key": "website", "label": "Website", "type": "text"},
		}},
	}, &fixtures.Editor)
	if updateFormWithHoneypotCollision.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 updating to a honeypot collision, got %d: %s", updateFormWithHoneypotCollision.Code, updateFormWithHoneypotCollision.Body.String())
	}

	createForm := env.Request(t, http.MethodPost, "/api/admin/site-1/forms", map[string]interface{}{
		"name":        "Newsletter",
		"slug":        "newsletter",
		"description": "Newsletter form",
		"is_active":   true,
		"schema": map[string]interface{}{"fields": []interface{}{
			map[string]interface{}{"key": "email", "label": "Email", "type": "email", "required": true},
		}},
	}, &fixtures.Editor)
	if createForm.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", createForm.Code, createForm.Body.String())
	}

	getResponses := env.Request(t, http.MethodGet, "/api/admin/site-1/forms/"+fixtures.Form.ID.String()+"/responses", nil, &fixtures.Author)
	if getResponses.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", getResponses.Code, getResponses.Body.String())
	}

	fakeStorage := &fakeStorageClient{}
	restoreStorage = admin.SetStorageClientFactoryForTests(func(site *models.Site) storage.Client {
		return fakeStorage
	})
	defer restoreStorage()

	pngBytes := testPNGBytes()
	upload := env.MultipartRequest(t, http.MethodPost, "/api/admin/site-1/assets", "file", "payload.html", "image/png", pngBytes, map[string]string{
		"alt_text": "Hero image",
	}, &fixtures.Editor)
	if upload.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", upload.Code, upload.Body.String())
	}
	if len(fakeStorage.uploadedKeys) != 1 {
		t.Fatalf("upload must return after original storage, got %d writes", len(fakeStorage.uploadedKeys))
	}
	if _, err := services.NewImageVariantService(env.DB, webhooksvc.EventContext{Suppress: true}).ProcessRenderJobs(
		context.Background(), 100, func(*models.Site) storage.Client { return fakeStorage },
	); err != nil {
		t.Fatal(err)
	}
	if len(fakeStorage.uploadedKeys) != 2 {
		t.Fatal("worker did not generate thumbnail")
	}
	if !strings.HasSuffix(fakeStorage.uploadedKeys[0], ".png") {
		t.Fatalf("storage key must use detected MIME extension: %s", fakeStorage.uploadedKeys[0])
	}

	bulkDeleteAsset := env.Request(t, http.MethodDelete, "/api/admin/site-1/assets/bulk", map[string]interface{}{
		"ids": []string{fixtures.Asset.ID.String()},
	}, &fixtures.Admin)
	if bulkDeleteAsset.Code != http.StatusOK || !strings.Contains(bulkDeleteAsset.Body.String(), `"deleted":1`) {
		t.Fatalf("expected bulk asset delete, got %d: %s", bulkDeleteAsset.Code, bulkDeleteAsset.Body.String())
	}

	assignRole := env.Request(t, http.MethodPost, "/api/admin/users/"+fixtures.Viewer.ID+"/sites", map[string]string{
		"site_id": fixtures.SecondarySite.ID,
		"role":    string(models.RoleEditor),
	}, &fixtures.SuperAdmin)
	if assignRole.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", assignRole.Code, assignRole.Body.String())
	}

	approveUser := env.Request(t, http.MethodPost, "/api/admin/users/"+fixtures.PendingUser.ID+"/approve", nil, &fixtures.Admin)
	if approveUser.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", approveUser.Code, approveUser.Body.String())
	}

	createAPIKey := env.Request(t, http.MethodPost, "/api/admin/sites-management/site-1/api-keys", map[string]interface{}{
		"name":       "Deploy key",
		"expires_at": time.Now().Add(24 * time.Hour),
	}, &fixtures.SuperAdmin)
	if createAPIKey.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", createAPIKey.Code, createAPIKey.Body.String())
	}

	var createdKey struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, createAPIKey, &createdKey)

	revokeAPIKey := env.Request(t, http.MethodPost, "/api/admin/sites-management/site-1/api-keys/"+createdKey.Data.ID+"/revoke", nil, &fixtures.SuperAdmin)
	if revokeAPIKey.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", revokeAPIKey.Code, revokeAPIKey.Body.String())
	}

	deleteAPIKey := env.Request(t, http.MethodDelete, "/api/admin/sites-management/site-1/api-keys/"+createdKey.Data.ID, nil, &fixtures.SuperAdmin)
	if deleteAPIKey.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", deleteAPIKey.Code, deleteAPIKey.Body.String())
	}
}

func TestAssetUploadHonorsConfiguredMaxUploadSize(t *testing.T) {
	env, fixtures := setupSeed(t)

	fakeStorage := &fakeStorageClient{}
	restoreStorage := admin.SetStorageClientFactoryForTests(func(site *models.Site) storage.Client {
		return fakeStorage
	})
	defer restoreStorage()

	content := make([]byte, 26<<20)
	copy(content, []byte("%PDF-1.7\n"))

	upload := env.MultipartRequest(t, http.MethodPost, "/api/admin/site-1/assets", "file", "large.pdf", "application/pdf", content, nil, &fixtures.Admin)
	if upload.Code != http.StatusCreated {
		t.Fatalf("expected configured 50 MiB upload limit to accept 26 MiB file, got %d: %s", upload.Code, upload.Body.String())
	}
	if len(fakeStorage.uploadedKeys) != 1 {
		t.Fatalf("expected upload to hit fake storage")
	}

	testsupport.SetSetting(t, "max_upload_size_mb", 1)
	tooLarge := env.MultipartRequest(t, http.MethodPost, "/api/admin/site-1/assets", "file", "large.pdf", "application/pdf", content, nil, &fixtures.Admin)
	if tooLarge.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 when file exceeds configured 1 MiB upload limit, got %d: %s", tooLarge.Code, tooLarge.Body.String())
	}
}

func TestAssetCreateQueuesThumbnailAtomically(t *testing.T) {
	env, fixtures := setupSeed(t)
	width, height := 32, 20
	asset := models.Asset{
		ID: uuid.New(), SiteID: fixtures.Site.ID, Filename: "atomic.png",
		StorageKey: "uploads/atomic.png", URL: "https://cdn.example.com/atomic.png",
		MimeType: "image/png", SizeBytes: 128, Width: &width, Height: &height, UploadedBy: fixtures.Admin.Email,
	}
	rollback := errors.New("force related-record rollback")
	jobVisible := false
	err := services.NewAssetService(env.DB, webhooksvc.EventContext{Suppress: true}).CreateWith(&asset, nil, func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&models.AssetVariant{}).Where(
			"asset_id = ? AND kind = ? AND status = ?", asset.ID, models.AssetVariantKindAdminThumbnail, models.AssetVariantStatusPending,
		).Count(&count).Error; err != nil {
			return err
		}
		jobVisible = count == 1
		return rollback
	})
	if !errors.Is(err, rollback) || !jobVisible {
		t.Fatalf("create error = %v, thumbnail visible in transaction = %v", err, jobVisible)
	}
	var assets, variants int64
	if err := env.DB.Model(&models.Asset{}).Where("id = ?", asset.ID).Count(&assets).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Model(&models.AssetVariant{}).Where("asset_id = ?", asset.ID).Count(&variants).Error; err != nil {
		t.Fatal(err)
	}
	if assets != 0 || variants != 0 {
		t.Fatalf("rolled-back asset state: assets=%d variants=%d", assets, variants)
	}
}

// renderStoredImageJobs runs the server fallback renderer against fakeStorage,
// which must hold each job's original.
func renderStoredImageJobs(env *testsupport.TestEnv, fakeStorage *fakeStorageClient) error {
	_, err := services.NewImageVariantService(env.DB, webhooksvc.EventContext{Suppress: true}).
		ProcessRenderJobs(context.Background(), 100, func(*models.Site) storage.Client { return fakeStorage })
	return err
}

func TestThumbnailUploadIsCleanedWhenAssetDeletionWins(t *testing.T) {
	env, fixtures := setupSeed(t)
	data := testPNGBytes()
	width, height := 32, 20
	asset := models.Asset{
		ID: uuid.New(), SiteID: fixtures.Site.ID, Filename: "thumbnail-race.png",
		StorageKey: "uploads/thumbnail-race.png", URL: "https://cdn.example.com/thumbnail-race.png",
		MimeType: "image/png", SizeBytes: int64(len(data)), Width: &width, Height: &height, UploadedBy: fixtures.Admin.Email,
	}
	if err := services.NewAssetService(env.DB, webhooksvc.EventContext{Suppress: true}).Create(&asset); err != nil {
		t.Fatal(err)
	}

	fakeStorage := &fakeStorageClient{objects: map[string][]byte{asset.StorageKey: data}}
	var deletionErr error
	fakeStorage.onUpload = func(string) {
		now := time.Now()
		deletionErr = env.DB.Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&models.Asset{}).Where("id = ?", asset.ID).Updates(map[string]interface{}{
				"deletion_pending": true, "deletion_requested_at": now,
			}).Error; err != nil {
				return err
			}
			return tx.Model(&models.AssetVariant{}).Where("asset_id = ?", asset.ID).Updates(map[string]interface{}{
				"deletion_pending": true, "deletion_requested_at": now,
			}).Error
		})
	}

	err := renderStoredImageJobs(env, fakeStorage)
	if deletionErr != nil {
		t.Fatalf("mark asset for deletion: %v", deletionErr)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("thumbnail publication error = %v, want record not found", err)
	}
	if len(fakeStorage.uploadedKeys) != 1 || len(fakeStorage.deletedKeys) != 1 {
		t.Fatalf("uploaded keys = %v, deleted keys = %v", fakeStorage.uploadedKeys, fakeStorage.deletedKeys)
	}
	thumbnailKey := fakeStorage.uploadedKeys[0]
	if fakeStorage.deletedKeys[0] != thumbnailKey {
		t.Fatalf("cleaned key = %q, want %q", fakeStorage.deletedKeys[0], thumbnailKey)
	}
	if _, exists := fakeStorage.objects[thumbnailKey]; exists {
		t.Fatalf("orphaned thumbnail remained in storage: %s", thumbnailKey)
	}
}

func TestThumbnailUploadCleanupPreservesCompetingPublication(t *testing.T) {
	env, fixtures := setupSeed(t)
	data := testPNGBytes()
	width, height := 32, 20
	asset := models.Asset{
		ID: uuid.New(), SiteID: fixtures.Site.ID, Filename: "thumbnail-publication-race.png",
		StorageKey: "uploads/thumbnail-publication-race.png", URL: "https://cdn.example.com/thumbnail-publication-race.png",
		MimeType: "image/png", SizeBytes: int64(len(data)), Width: &width, Height: &height, UploadedBy: fixtures.Admin.Email,
	}
	if err := services.NewAssetService(env.DB, webhooksvc.EventContext{Suppress: true}).Create(&asset); err != nil {
		t.Fatal(err)
	}

	fakeStorage := &fakeStorageClient{objects: map[string][]byte{asset.StorageKey: data}}
	winnerKey := "uploads/" + asset.ID.String() + "/system/thumbnail-winner.png"
	var publicationErr error
	fakeStorage.onUpload = func(loserKey string) {
		fakeStorage.objects[winnerKey] = []byte("winner")
		publicationErr = env.DB.Model(&models.AssetVariant{}).
			Where("asset_id = ? AND kind = ?", asset.ID, models.AssetVariantKindAdminThumbnail).
			Updates(map[string]interface{}{
				"status": models.AssetVariantStatusReady, "storage_key": winnerKey,
				"url": "https://cdn.example.com/" + winnerKey,
			}).Error
	}

	err := renderStoredImageJobs(env, fakeStorage)
	if publicationErr != nil {
		t.Fatalf("publish competing thumbnail: %v", publicationErr)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("losing thumbnail publication error = %v, want record not found", err)
	}
	if len(fakeStorage.uploadedKeys) != 1 || len(fakeStorage.deletedKeys) != 1 {
		t.Fatalf("uploaded keys = %v, deleted keys = %v", fakeStorage.uploadedKeys, fakeStorage.deletedKeys)
	}
	loserKey := fakeStorage.uploadedKeys[0]
	if loserKey == winnerKey || fakeStorage.deletedKeys[0] != loserKey {
		t.Fatalf("loser key = %q, winner key = %q, deleted keys = %v", loserKey, winnerKey, fakeStorage.deletedKeys)
	}
	if _, exists := fakeStorage.objects[loserKey]; exists {
		t.Fatalf("losing thumbnail remained in storage: %s", loserKey)
	}
	if _, exists := fakeStorage.objects[winnerKey]; !exists {
		t.Fatalf("competing thumbnail was removed from storage: %s", winnerKey)
	}
}

func TestThumbnailFailurePreservesCompetingPublication(t *testing.T) {
	env, fixtures := setupSeed(t)
	width, height := 32, 20
	asset := models.Asset{
		ID: uuid.New(), SiteID: fixtures.Site.ID, Filename: "thumbnail-failure-race.png",
		StorageKey: "uploads/thumbnail-failure-race.png", URL: "https://cdn.example.com/thumbnail-failure-race.png",
		MimeType: "image/png", SizeBytes: 128, Width: &width, Height: &height, UploadedBy: fixtures.Admin.Email,
	}
	if err := services.NewAssetService(env.DB, webhooksvc.EventContext{Suppress: true}).Create(&asset); err != nil {
		t.Fatal(err)
	}

	winnerKey := "uploads/" + asset.ID.String() + "/system/thumbnail-winner.png"
	downloadFailure := errors.New("competing thumbnail attempt failed")
	fakeStorage := &fakeStorageClient{downloadError: downloadFailure}
	var publicationErr error
	fakeStorage.onDownload = func(string) {
		publicationErr = env.DB.Model(&models.AssetVariant{}).
			Where("asset_id = ? AND kind = ?", asset.ID, models.AssetVariantKindAdminThumbnail).
			Updates(map[string]interface{}{
				"status": models.AssetVariantStatusReady, "storage_key": winnerKey,
				"url": "https://cdn.example.com/" + winnerKey,
			}).Error
	}

	err := renderStoredImageJobs(env, fakeStorage)
	if publicationErr != nil {
		t.Fatalf("publish competing thumbnail: %v", publicationErr)
	}
	if !errors.Is(err, downloadFailure) {
		t.Fatalf("thumbnail generation error = %v, want download failure", err)
	}
	var variant models.AssetVariant
	if err := env.DB.First(&variant, "asset_id = ? AND kind = ?", asset.ID, models.AssetVariantKindAdminThumbnail).Error; err != nil {
		t.Fatal(err)
	}
	if variant.Status != models.AssetVariantStatusReady || variant.StorageKey != winnerKey {
		t.Fatalf("competing thumbnail state = status %q key %q", variant.Status, variant.StorageKey)
	}
}

func TestThumbnailPublicationRecordsAssetUpdated(t *testing.T) {
	env, fixtures := setupSeed(t)
	endpoint := models.WebhookEndpoint{
		ID: uuid.New(), SiteID: fixtures.Site.ID, Name: "thumbnail-events",
		URL: "https://hooks.example.com/assets", Status: models.WebhookStatusActive,
		APIVersion: models.WebhookAPIVersion, PayloadMode: models.WebhookPayloadFull,
		Filters: models.JSONMap{}, PayloadMappings: models.JSONMap{},
		SigningSecretCiphertext: "test-ciphertext", LogRetentionDays: 30,
	}
	if err := env.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&endpoint).Error; err != nil {
			return err
		}
		return tx.Create(&models.WebhookEventSubscription{
			ID: uuid.New(), WebhookEndpointID: endpoint.ID, EventType: webhooksvc.EventAssetUpdated,
		}).Error
	}); err != nil {
		t.Fatal(err)
	}

	data := testPNGBytes()
	width, height := 32, 20
	asset := models.Asset{
		ID: uuid.New(), SiteID: fixtures.Site.ID, Filename: "thumbnail-event.png",
		StorageKey: "uploads/thumbnail-event.png", URL: "https://cdn.example.com/thumbnail-event.png",
		MimeType: "image/png", SizeBytes: int64(len(data)), Width: &width, Height: &height, UploadedBy: fixtures.Admin.Email,
	}
	if err := services.NewAssetService(env.DB, webhooksvc.EventContext{Suppress: true}).Create(&asset); err != nil {
		t.Fatal(err)
	}
	fakeStorage := &fakeStorageClient{objects: map[string][]byte{asset.StorageKey: data}}
	if _, err := services.NewImageVariantService(env.DB, webhooksvc.SystemEventContext("asset_worker")).
		ProcessRenderJobs(context.Background(), 100, func(*models.Site) storage.Client { return fakeStorage }); err != nil {
		t.Fatal(err)
	}
	if len(fakeStorage.uploadedKeys) != 1 {
		t.Fatalf("thumbnail uploads = %v", fakeStorage.uploadedKeys)
	}

	var event models.WebhookOutboxEvent
	if err := env.DB.First(
		&event,
		"site_id = ? AND event_type = ? AND aggregate_id = ?",
		asset.SiteID,
		webhooksvc.EventAssetUpdated,
		asset.ID.String(),
	).Error; err != nil {
		t.Fatal(err)
	}
	var thumbnail struct {
		URL string `json:"url"`
	}
	encoded, err := json.Marshal(event.Data["thumbnail"])
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &thumbnail); err != nil {
		t.Fatal(err)
	}
	if thumbnail.URL == "" || thumbnail.URL != fakeStorage.GetPublicURL(fakeStorage.uploadedKeys[0]) {
		t.Fatalf("asset.updated thumbnail URL = %q, uploaded keys = %v", thumbnail.URL, fakeStorage.uploadedKeys)
	}
}

func TestCustomVariantUploadIsCleanedWhenAssetDeletionStarts(t *testing.T) {
	env, fixtures := setupSeed(t)
	data := testPNGBytes()
	width, height := 32, 20
	asset := models.Asset{
		ID: uuid.New(), SiteID: fixtures.Site.ID, Filename: "custom-variant-deletion-race.png",
		StorageKey: "uploads/custom-variant-deletion-race.png", URL: "https://cdn.example.com/custom-variant-deletion-race.png",
		MimeType: "image/png", SizeBytes: int64(len(data)), Width: &width, Height: &height, UploadedBy: fixtures.Admin.Email,
	}
	if err := services.NewAssetService(env.DB, webhooksvc.EventContext{Suppress: true}).Create(&asset); err != nil {
		t.Fatal(err)
	}

	fakeStorage := &fakeStorageClient{objects: map[string][]byte{asset.StorageKey: data}}
	var deletionErr error
	fakeStorage.onUpload = func(string) {
		deletionErr = env.DB.Model(&models.Asset{}).Where("id = ?", asset.ID).Update("deletion_pending", true).Error
	}

	spec := imageprocessing.Transform{Width: 12}
	rendition := browserRendition(t, data, "image/png", spec)
	_, err := services.NewImageVariantService(env.DB, webhooksvc.EventContext{Suppress: true}).PublishClientVariant(
		context.Background(), &fixtures.Site, asset.ID, "deletion-race", spec, bytes.NewReader(rendition), func(*models.Site) storage.Client { return fakeStorage },
	)
	if deletionErr != nil {
		t.Fatalf("start asset deletion: %v", deletionErr)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("variant publication error = %v, want record not found", err)
	}
	if len(fakeStorage.uploadedKeys) != 1 || len(fakeStorage.deletedKeys) != 1 || fakeStorage.deletedKeys[0] != fakeStorage.uploadedKeys[0] {
		t.Fatalf("uploaded keys = %v, deleted keys = %v", fakeStorage.uploadedKeys, fakeStorage.deletedKeys)
	}
	if _, exists := fakeStorage.objects[fakeStorage.uploadedKeys[0]]; exists {
		t.Fatalf("orphaned custom variant remained in storage: %s", fakeStorage.uploadedKeys[0])
	}
}

func TestFormatPreservingImageVariantLifecycle(t *testing.T) {
	env, fixtures := setupSeed(t)
	fakeStorage := &fakeStorageClient{}
	restoreStorage := admin.SetStorageClientFactoryForTests(func(site *models.Site) storage.Client {
		return fakeStorage
	})
	defer restoreStorage()

	upload := env.MultipartRequest(t, http.MethodPost, "/api/admin/site-1/assets", "file", "hero.png", "image/png", testPNGBytes(), nil, &fixtures.Editor)
	if upload.Code != http.StatusCreated {
		t.Fatalf("upload image: %d: %s", upload.Code, upload.Body.String())
	}
	var uploaded struct {
		Data struct {
			ID        string                           `json:"id"`
			MimeType  string                           `json:"mime_type"`
			Thumbnail *services.AssetRenditionResponse `json:"thumbnail"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, upload, &uploaded)
	if uploaded.Data.MimeType != "image/png" || uploaded.Data.Thumbnail != nil || len(fakeStorage.uploadedKeys) != 1 {
		t.Fatalf("upload did not defer thumbnail: %+v", uploaded.Data)
	}
	// Reconstructing the processor exercises durable work discovery rather than
	// carrying an upload request or its image buffer into background processing.
	fakeStorage.downloadError = errors.New("temporary thumbnail storage failure")
	if err := renderStoredImageJobs(env, fakeStorage); !errors.Is(err, fakeStorage.downloadError) {
		t.Fatalf("render error = %v, want storage failure", err)
	}
	var pendingThumbnail models.AssetVariant
	if err := env.DB.Where("asset_id = ? AND name = ?", uploaded.Data.ID, "thumbnail").First(&pendingThumbnail).Error; err != nil {
		t.Fatal(err)
	}
	if pendingThumbnail.Status != models.AssetVariantStatusFailed || pendingThumbnail.NextRetryAt == nil {
		t.Fatalf("failure not durable: %+v", pendingThumbnail)
	}
	fakeStorage.downloadError = nil
	if err := env.DB.Model(&pendingThumbnail).Update("next_retry_at", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if err := renderStoredImageJobs(env, fakeStorage); err != nil {
		t.Fatal(err)
	}
	ready := env.Request(t, http.MethodGet, "/api/admin/site-1/assets/"+uploaded.Data.ID, nil, &fixtures.Editor)
	if ready.Code != http.StatusOK {
		t.Fatalf("ready asset: %s", ready.Body.String())
	}
	testsupport.DecodeJSON(t, ready, &uploaded)
	if uploaded.Data.MimeType != "image/png" || uploaded.Data.Thumbnail == nil || uploaded.Data.Thumbnail.MimeType != "image/png" {
		t.Fatalf("original/thumbnail formats not preserved: %+v", uploaded.Data)
	}
	assetID := uploaded.Data.ID

	for _, forbidden := range []map[string]interface{}{
		{"width": 12, "format": "image/webp"},
		{"width": 12, "quality": 70},
	} {
		result := env.Request(t, http.MethodPut, "/api/admin/site-1/assets/"+assetID+"/variants/hero-16x9", forbidden, &fixtures.Editor)
		if result.Code != http.StatusBadRequest {
			t.Fatalf("unknown format/quality field returned %d: %s", result.Code, result.Body.String())
		}
	}

	denied := env.Request(t, http.MethodPut, "/api/admin/site-1/assets/"+assetID+"/variants/hero-16x9", map[string]interface{}{"width": 12}, &fixtures.Viewer)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("viewer variant mutation = %d, want 403", denied.Code)
	}
	isolation := env.Request(t, http.MethodPut, "/api/admin/site-2/assets/"+assetID+"/variants/hero-16x9", map[string]interface{}{"width": 12}, &fixtures.SuperAdmin)
	if isolation.Code != http.StatusNotFound {
		t.Fatalf("cross-site variant mutation = %d, want 404", isolation.Code)
	}
	invalidRotation := env.Request(t, http.MethodPut, "/api/admin/site-1/assets/"+assetID+"/variants/hero-16x9", map[string]interface{}{"rotation": 45}, &fixtures.Editor)
	if invalidRotation.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid rotation = %d, want 422: %s", invalidRotation.Code, invalidRotation.Body.String())
	}

	// API clients send only the transform: the variant is queued for the server
	// fallback renderer and the response is 202.
	cropTransform := map[string]interface{}{
		"crop":  map[string]int{"x": 0, "y": 0, "width": 24, "height": 16},
		"width": 12,
	}
	queued := env.Request(t, http.MethodPut, "/api/admin/site-1/assets/"+assetID+"/variants/hero-16x9", cropTransform, &fixtures.Editor)
	if queued.Code != http.StatusAccepted || !strings.Contains(queued.Body.String(), `"pending"`) {
		t.Fatalf("queue variant: %d: %s", queued.Code, queued.Body.String())
	}
	pendingView := env.Request(t, http.MethodGet, "/api/admin/site-1/assets/"+assetID, nil, &fixtures.Editor)
	var pendingAsset struct {
		Data services.AssetResponse `json:"data"`
	}
	testsupport.DecodeJSON(t, pendingView, &pendingAsset)
	if _, ready := pendingAsset.Data.Variants["hero-16x9"]; ready || pendingAsset.Data.RenderJobs["hero-16x9"].Status != models.AssetVariantStatusPending {
		t.Fatalf("queued variant state: %s", pendingView.Body.String())
	}
	if err := renderStoredImageJobs(env, fakeStorage); err != nil {
		t.Fatal(err)
	}
	created := env.Request(t, http.MethodGet, "/api/admin/site-1/assets/"+assetID, nil, &fixtures.Editor)
	if !strings.Contains(created.Body.String(), `"hero-16x9"`) || strings.Contains(created.Body.String(), `"render_jobs"`) {
		t.Fatalf("rendered variant: %s", created.Body.String())
	}
	firstVariantKey := fakeStorage.uploadedKeys[len(fakeStorage.uploadedKeys)-1]
	if !strings.HasSuffix(firstVariantKey, ".png") || !strings.Contains(firstVariantKey, "/variants/hero-16x9-") {
		t.Fatalf("variant storage key changed format: %s", firstVariantKey)
	}

	// Re-queueing keeps serving the current rendition until its replacement is
	// published.
	requeued := env.Request(t, http.MethodPut, "/api/admin/site-1/assets/"+assetID+"/variants/hero-16x9", cropTransform, &fixtures.Editor)
	if requeued.Code != http.StatusAccepted {
		t.Fatalf("requeue variant: %d: %s", requeued.Code, requeued.Body.String())
	}
	stillServing := env.Request(t, http.MethodGet, "/api/admin/site-1/assets/"+assetID, nil, &fixtures.Editor)
	var servingAsset struct {
		Data services.AssetResponse `json:"data"`
	}
	testsupport.DecodeJSON(t, stillServing, &servingAsset)
	if servingAsset.Data.Variants["hero-16x9"].URL != fakeStorage.GetPublicURL(firstVariantKey) || servingAsset.Data.RenderJobs["hero-16x9"].Status != models.AssetVariantStatusPending {
		t.Fatalf("current rendition hidden while its replacement is queued: %s", stillServing.Body.String())
	}
	if err := renderStoredImageJobs(env, fakeStorage); err != nil {
		t.Fatal(err)
	}
	secondVariantKey := fakeStorage.uploadedKeys[len(fakeStorage.uploadedKeys)-1]
	if secondVariantKey == firstVariantKey {
		t.Fatalf("replacement reused mutable storage key: %s", secondVariantKey)
	}
	if _, exists := fakeStorage.objects[firstVariantKey]; exists {
		t.Fatalf("superseded variant remained in storage: %s", firstVariantKey)
	}
	if _, exists := fakeStorage.objects[secondVariantKey]; !exists {
		t.Fatalf("replacement variant was removed from storage: %s", secondVariantKey)
	}

	// The dashboard renders in the browser and uploads the result. It is
	// validated from its header and supersedes any queued job for the name.
	if queued := env.Request(t, http.MethodPut, "/api/admin/site-1/assets/"+assetID+"/variants/hero-16x9", map[string]interface{}{"width": 8}, &fixtures.Editor); queued.Code != http.StatusAccepted {
		t.Fatalf("queue superseded job: %d: %s", queued.Code, queued.Body.String())
	}
	rotated := imageprocessing.Transform{Rotation: 90, Width: 10}
	rotatedJSON, _ := json.Marshal(rotated)
	mismatched := env.MultipartRequest(t, http.MethodPut, "/api/admin/site-1/assets/"+assetID+"/variants/hero-16x9", "file", "variant.png", "image/png",
		browserRendition(t, testPNGBytes(), "image/png", imageprocessing.Transform{Width: 10}), map[string]string{"transform": string(rotatedJSON)}, &fixtures.Editor)
	if mismatched.Code != http.StatusUnprocessableEntity || !strings.Contains(mismatched.Body.String(), "invalid_rendition") {
		t.Fatalf("mismatched browser rendition: %d: %s", mismatched.Code, mismatched.Body.String())
	}
	replaced := env.MultipartRequest(t, http.MethodPut, "/api/admin/site-1/assets/"+assetID+"/variants/hero-16x9", "file", "variant.png", "image/png",
		browserRendition(t, testPNGBytes(), "image/png", rotated), map[string]string{"transform": string(rotatedJSON)}, &fixtures.Editor)
	if replaced.Code != http.StatusOK || strings.Contains(replaced.Body.String(), `"render_jobs"`) {
		t.Fatalf("replace with browser rendition: %d: %s", replaced.Code, replaced.Body.String())
	}
	var jobs int64
	if err := env.DB.Model(&models.AssetVariant{}).Where("asset_id = ? AND kind = ? AND status <> ?", assetID, models.AssetVariantKindCustom, models.AssetVariantStatusReady).Count(&jobs).Error; err != nil || jobs != 0 {
		t.Fatalf("browser rendition left %d queued jobs: %v", jobs, err)
	}

	fakeStorage.deleteFailures = 1
	deleted := env.Request(t, http.MethodDelete, "/api/admin/site-1/assets/"+assetID+"/variants/hero-16x9", nil, &fixtures.Editor)
	if deleted.Code != http.StatusAccepted {
		t.Fatalf("queued variant deletion: %d: %s", deleted.Code, deleted.Body.String())
	}
	visible := env.Request(t, http.MethodGet, "/api/admin/site-1/assets/"+assetID, nil, &fixtures.Editor)
	if strings.Contains(visible.Body.String(), `"hero-16x9"`) {
		t.Fatalf("pending variant remained visible: %s", visible.Body.String())
	}
	if err := services.NewImageVariantService(env.DB, webhooksvc.EventContext{Suppress: true}).RetryDeletions(context.Background(), 100, func(site *models.Site) storage.Client {
		return fakeStorage
	}); err != nil {
		t.Fatalf("retry variant deletion: %v", err)
	}
	var pending int64
	if err := env.DB.Model(&models.AssetVariant{}).Where("asset_id = ? AND kind = ?", assetID, models.AssetVariantKindCustom).Count(&pending).Error; err != nil || pending != 0 {
		t.Fatalf("custom variant cleanup count=%d err=%v", pending, err)
	}
}

func TestUploadPublishesBrowserThumbnail(t *testing.T) {
	env, fixtures := setupSeed(t)
	fakeStorage := &fakeStorageClient{}
	restoreStorage := admin.SetStorageClientFactoryForTests(func(site *models.Site) storage.Client {
		return fakeStorage
	})
	defer restoreStorage()

	original := testPNGBytes()
	upload := env.MultipartFilesRequest(t, http.MethodPost, "/api/admin/site-1/assets", []testsupport.MultipartFile{
		{Field: "file", Name: "hero.png", Content: original},
		{Field: "thumbnail", Name: "thumbnail.png", Content: browserRendition(t, original, "image/png", imageprocessing.ThumbnailTransform())},
	}, nil, &fixtures.Editor)
	if upload.Code != http.StatusCreated {
		t.Fatalf("upload with thumbnail: %d: %s", upload.Code, upload.Body.String())
	}
	var uploaded struct {
		Data services.AssetResponse `json:"data"`
	}
	testsupport.DecodeJSON(t, upload, &uploaded)
	if uploaded.Data.Thumbnail == nil || uploaded.Data.Thumbnail.Width != 32 || uploaded.Data.Thumbnail.MimeType != "image/png" {
		t.Fatalf("browser thumbnail not published: %s", upload.Body.String())
	}
	var jobs int64
	if err := env.DB.Model(&models.AssetVariant{}).Where("asset_id = ? AND status <> ?", uploaded.Data.ID, models.AssetVariantStatusReady).Count(&jobs).Error; err != nil || jobs != 0 {
		t.Fatalf("browser thumbnail still queued %d server jobs: %v", jobs, err)
	}

	// A thumbnail that does not match the plan is discarded; the upload still
	// succeeds and the server fallback renders the thumbnail.
	wrongSize := env.MultipartFilesRequest(t, http.MethodPost, "/api/admin/site-1/assets", []testsupport.MultipartFile{
		{Field: "file", Name: "hero.png", Content: original},
		{Field: "thumbnail", Name: "thumbnail.png", Content: browserRendition(t, original, "image/png", imageprocessing.Transform{Width: 16})},
	}, nil, &fixtures.Editor)
	if wrongSize.Code != http.StatusCreated {
		t.Fatalf("upload with rejected thumbnail: %d: %s", wrongSize.Code, wrongSize.Body.String())
	}
	testsupport.DecodeJSON(t, wrongSize, &uploaded)
	if uploaded.Data.Thumbnail != nil {
		t.Fatalf("mismatched browser thumbnail was published: %s", wrongSize.Body.String())
	}
	if err := renderStoredImageJobs(env, fakeStorage); err != nil {
		t.Fatal(err)
	}
	var thumbnail models.AssetVariant
	if err := env.DB.First(&thumbnail, "asset_id = ? AND kind = ?", uploaded.Data.ID, models.AssetVariantKindAdminThumbnail).Error; err != nil || thumbnail.Status != models.AssetVariantStatusReady {
		t.Fatalf("server fallback thumbnail = %+v, %v", thumbnail, err)
	}
}

func TestPermanentRenderFailureStopsRetrying(t *testing.T) {
	env, fixtures := setupSeed(t)
	corrupt := testPNGBytes()
	corrupt[len(corrupt)/2] ^= 0xff
	width, height := 32, 20
	asset := models.Asset{
		ID: uuid.New(), SiteID: fixtures.Site.ID, Filename: "corrupt.png",
		StorageKey: "uploads/corrupt.png", URL: "https://cdn.example.com/corrupt.png",
		MimeType: "image/png", SizeBytes: int64(len(corrupt)), Width: &width, Height: &height, UploadedBy: fixtures.Admin.Email,
	}
	if err := services.NewAssetService(env.DB, webhooksvc.EventContext{Suppress: true}).Create(&asset); err != nil {
		t.Fatal(err)
	}
	fakeStorage := &fakeStorageClient{objects: map[string][]byte{asset.StorageKey: corrupt}}
	if err := renderStoredImageJobs(env, fakeStorage); !errors.Is(err, imageworker.ErrInvalidImage) {
		t.Fatalf("render error = %v, want invalid image", err)
	}
	var job models.AssetVariant
	if err := env.DB.First(&job, "asset_id = ? AND kind = ?", asset.ID, models.AssetVariantKindAdminThumbnail).Error; err != nil {
		t.Fatal(err)
	}
	if job.Status != models.AssetVariantStatusFailed || job.NextRetryAt != nil {
		t.Fatalf("permanent failure state = status %q next retry %v", job.Status, job.NextRetryAt)
	}
	processed, err := services.NewImageVariantService(env.DB, webhooksvc.EventContext{Suppress: true}).
		ProcessRenderJobs(context.Background(), 100, func(*models.Site) storage.Client { return fakeStorage })
	if err != nil || processed != 0 {
		t.Fatalf("exhausted job was retried: processed %d, %v", processed, err)
	}
}

// browserRendition stands in for the dashboard's renderer: the same plan and
// format, produced outside the server process.
func browserRendition(t *testing.T, source []byte, mimeType string, spec imageprocessing.Transform) []byte {
	t.Helper()
	result, err := imageprocessing.TransformImage(source, mimeType, spec)
	if err != nil {
		t.Fatal(err)
	}
	return result.Bytes
}

func TestFailedVariantDeletionDoesNotBlockThumbnailRender(t *testing.T) {
	env, fixtures := setupSeed(t)
	data := testPNGBytes()
	width, height := 32, 20
	asset := models.Asset{
		ID: uuid.New(), SiteID: fixtures.Site.ID, Filename: "retry-fairness.png",
		StorageKey: "uploads/retry-fairness.png", URL: "https://cdn.example.com/retry-fairness.png",
		MimeType: "image/png", SizeBytes: int64(len(data)), Width: &width, Height: &height, UploadedBy: fixtures.Admin.Email,
	}
	if err := env.DB.Create(&asset).Error; err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	deletion := models.AssetVariant{
		ID: uuid.New(), SiteID: asset.SiteID, AssetID: asset.ID, Name: "old-deletion",
		Kind: models.AssetVariantKindCustom, Status: models.AssetVariantStatusReady,
		StorageKey: "uploads/old-deletion.png", URL: "https://cdn.example.com/old-deletion.png",
		MimeType: "image/png", SizeBytes: 1, Width: 1, Height: 1, Transform: models.JSONMap{},
		DeletionPending: true, DeletionRequestedAt: &old, CreatedAt: old,
	}
	thumbnail := models.AssetVariant{
		ID: uuid.New(), SiteID: asset.SiteID, AssetID: asset.ID, Name: "thumbnail",
		Kind: models.AssetVariantKindAdminThumbnail, Status: models.AssetVariantStatusPending,
		Transform: models.JSONMap{"width": imageprocessing.ThumbnailEdge, "height": imageprocessing.ThumbnailEdge},
		CreatedAt: time.Now(),
	}
	if err := env.DB.Create(&deletion).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Create(&thumbnail).Error; err != nil {
		t.Fatal(err)
	}
	fakeStorage := &fakeStorageClient{
		deleteFailures: 1,
		objects: map[string][]byte{
			asset.StorageKey:    data,
			deletion.StorageKey: {1},
		},
	}
	// Render jobs and deletion retries are separate queues: a failing storage
	// deletion cannot hold back thumbnail rendering.
	service := services.NewImageVariantService(env.DB, webhooksvc.EventContext{Suppress: true})
	factory := func(*models.Site) storage.Client { return fakeStorage }
	if err := service.RetryDeletions(context.Background(), 1, factory); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ProcessRenderJobs(context.Background(), 1, factory); err != nil {
		t.Fatal(err)
	}
	if err := env.DB.First(&thumbnail, "id = ?", thumbnail.ID).Error; err != nil {
		t.Fatal(err)
	}
	if thumbnail.Status != models.AssetVariantStatusReady || thumbnail.StorageKey == "" {
		t.Fatalf("thumbnail retry state = status %q key %q", thumbnail.Status, thumbnail.StorageKey)
	}
	if err := env.DB.First(&deletion, "id = ?", deletion.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !deletion.DeletionPending || deletion.DeletionAttempts != 1 {
		t.Fatalf("deletion retry state = pending %v attempts %d", deletion.DeletionPending, deletion.DeletionAttempts)
	}
}

func TestFailedVariantDeletionAdvancesQueue(t *testing.T) {
	env, fixtures := setupSeed(t)
	asset := models.Asset{
		ID: uuid.New(), SiteID: fixtures.Site.ID, Filename: "deletion-queue.png",
		StorageKey: "uploads/deletion-queue.png", URL: "https://cdn.example.com/deletion-queue.png",
		MimeType: "image/png", SizeBytes: 1, UploadedBy: fixtures.Admin.Email,
	}
	if err := env.DB.Create(&asset).Error; err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	newer := old.Add(time.Minute)
	variants := []models.AssetVariant{
		{
			ID: uuid.New(), SiteID: asset.SiteID, AssetID: asset.ID, Name: "old-deletion",
			Kind: models.AssetVariantKindCustom, Status: models.AssetVariantStatusReady,
			StorageKey: "uploads/old-deletion.png", MimeType: "image/png", SizeBytes: 1,
			Width: 1, Height: 1, Transform: models.JSONMap{}, DeletionPending: true,
			DeletionRequestedAt: &old, CreatedAt: old,
		},
		{
			ID: uuid.New(), SiteID: asset.SiteID, AssetID: asset.ID, Name: "newer-deletion",
			Kind: models.AssetVariantKindCustom, Status: models.AssetVariantStatusReady,
			StorageKey: "uploads/newer-deletion.png", MimeType: "image/png", SizeBytes: 1,
			Width: 1, Height: 1, Transform: models.JSONMap{}, DeletionPending: true,
			DeletionRequestedAt: &newer, CreatedAt: newer,
		},
	}
	if err := env.DB.Create(&variants).Error; err != nil {
		t.Fatal(err)
	}
	fakeStorage := &fakeStorageClient{
		deleteFailures: 2,
		objects: map[string][]byte{
			variants[0].StorageKey: {1},
			variants[1].StorageKey: {1},
		},
	}
	service := services.NewImageVariantService(env.DB, webhooksvc.EventContext{Suppress: true})
	for range 2 {
		if err := service.RetryDeletions(context.Background(), 1, func(*models.Site) storage.Client { return fakeStorage }); err != nil {
			t.Fatal(err)
		}
	}
	for i := range variants {
		if err := env.DB.First(&variants[i], "id = ?", variants[i].ID).Error; err != nil {
			t.Fatal(err)
		}
		if variants[i].DeletionAttempts != 1 {
			t.Fatalf("variant %q deletion attempts = %d, want 1", variants[i].Name, variants[i].DeletionAttempts)
		}
	}
}

func TestAssetDeletionPersistsIntentAndRetriesStorageFailure(t *testing.T) {
	env, fixtures := setupSeed(t)
	fakeStorage := &fakeStorageClient{deleteFailures: 1}
	restoreStorage := admin.SetStorageClientFactoryForTests(func(site *models.Site) storage.Client {
		return fakeStorage
	})
	defer restoreStorage()

	deleted := env.Request(t, http.MethodDelete, "/api/admin/site-1/assets/"+fixtures.Asset.ID.String(), nil, &fixtures.Admin)
	if deleted.Code != http.StatusAccepted {
		t.Fatalf("expected queued deletion after storage failure, got %d: %s", deleted.Code, deleted.Body.String())
	}

	var pending models.Asset
	if err := env.DB.First(&pending, "id = ?", fixtures.Asset.ID).Error; err != nil {
		t.Fatalf("load pending asset: %v", err)
	}
	if !pending.DeletionPending || pending.DeletionAttempts != 1 {
		t.Fatalf("expected durable pending deletion, got pending=%v attempts=%d", pending.DeletionPending, pending.DeletionAttempts)
	}

	list := env.Request(t, http.MethodGet, "/api/admin/site-1/assets", nil, &fixtures.Admin)
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), fixtures.Asset.ID.String()) {
		t.Fatalf("expected pending asset to be hidden, got %d: %s", list.Code, list.Body.String())
	}

	service := services.NewAssetDeletionService(env.DB, func(site *models.Site) storage.Client { return fakeStorage })
	if err := service.RetryPending(context.Background(), 100); err != nil {
		t.Fatalf("retry pending deletion: %v", err)
	}
	if err := env.DB.First(&models.Asset{}, "id = ?", fixtures.Asset.ID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("expected asset row removed after retry, got %v", err)
	}
}

func TestCreateSiteBootstrapsContentDefaults(t *testing.T) {
	env, fixtures := setupSeed(t)

	createSite := env.Request(t, http.MethodPost, "/api/admin/sites-management", map[string]interface{}{
		"id":               "fresh-site",
		"name":             "Fresh Site",
		"domain":           "fresh.example.com",
		"storage_provider": "r2",
		"r2_bucket":        "fresh-bucket",
		"r2_access_key":    "access-key",
		"r2_secret_key":    "secret-key",
		"r2_endpoint":      "https://account.r2.cloudflarestorage.com",
		"r2_public_url":    "https://cdn.example.com",
	}, &fixtures.SuperAdmin)
	if createSite.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", createSite.Code, createSite.Body.String())
	}

	contentTypes := env.Request(t, http.MethodGet, "/api/admin/fresh-site/content-types", nil, &fixtures.SuperAdmin)
	if contentTypes.Code != http.StatusOK || !strings.Contains(contentTypes.Body.String(), `"key":"article"`) {
		t.Fatalf("expected default article content type, got %d: %s", contentTypes.Code, contentTypes.Body.String())
	}

	taxonomies := env.Request(t, http.MethodGet, "/api/admin/fresh-site/taxonomies", nil, &fixtures.SuperAdmin)
	if taxonomies.Code != http.StatusOK ||
		!strings.Contains(taxonomies.Body.String(), `"key":"categories"`) ||
		!strings.Contains(taxonomies.Body.String(), `"key":"tags"`) {
		t.Fatalf("expected default taxonomies, got %d: %s", taxonomies.Code, taxonomies.Body.String())
	}
}
