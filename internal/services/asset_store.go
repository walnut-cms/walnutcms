package services

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
)

type AssetListFilter struct {
	Search string
	// FolderID is "" for every folder, "root" for assets outside folders, or
	// a folder UUID. An unparseable value is ignored.
	FolderID string
	// Kind is "image", "document", or "" for both.
	Kind   string
	Limit  int
	Offset int
}

// ListAssets returns one page of a site's live assets, newest first, with
// their ready variants.
func ListAssets(db *gorm.DB, siteID string, filter AssetListFilter) ([]models.Asset, int64, error) {
	query := db.Model(&models.Asset{}).Where("site_id = ? AND deletion_pending = FALSE", siteID)
	if filter.Search != "" {
		pattern := "%" + filter.Search + "%"
		query = query.Where("filename ILIKE ? OR alt_text ILIKE ?", pattern, pattern)
	}
	if filter.FolderID != "" {
		if filter.FolderID == "root" {
			query = query.Where("folder_id IS NULL")
		} else if folderID, err := uuid.Parse(filter.FolderID); err == nil {
			query = query.Where("folder_id = ?", folderID)
		}
	}
	switch filter.Kind {
	case "image":
		query = query.Where("mime_type LIKE 'image/%'")
	case "document":
		query = query.Where("mime_type NOT LIKE 'image/%'")
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var assets []models.Asset
	if err := AdminAssetVariants(query).Order("created_at DESC").Limit(filter.Limit).Offset(filter.Offset).Find(&assets).Error; err != nil {
		return nil, 0, err
	}
	return assets, total, nil
}

// ErrAssetUpload means the file could not be written to the site's storage.
var ErrAssetUpload = errors.New("failed to upload file")

// ErrAssetUnreadable means the prepared file could not be read back.
var ErrAssetUnreadable = errors.New("failed to read uploaded file")

type StoreAssetInput struct {
	Site     *models.Site
	Storage  storage.Client
	Prepared *PreparedAssetIngestion
	Filename string
	AltText  string
	// FolderID places the asset; a folder outside the site is ignored and
	// the asset lands at the root.
	FolderID   *uuid.UUID
	UploadedBy string
	UploaderID *string
	Events     webhooksvc.EventContext
	// Thumbnail optionally stages a pre-rendered thumbnail for the asset.
	// Without one, the server fallback renders it.
	Thumbnail func(asset models.Asset) *models.AssetVariant
	// AfterCreate runs inside the asset's transaction.
	AfterCreate func(tx *gorm.DB, asset models.Asset) error
}

// StoreAsset uploads a prepared file and records the asset. If the database
// write fails, the uploaded objects are removed so storage holds no orphans.
func StoreAsset(ctx context.Context, db *gorm.DB, input StoreAssetInput) (*models.Asset, error) {
	db = db.WithContext(ctx)
	assetID := uuid.New()
	reader, err := input.Prepared.Reader()
	if err != nil {
		return nil, ErrAssetUnreadable
	}
	result, err := input.Storage.Upload(ctx, input.Prepared.OriginalStorageKey(assetID), input.Prepared.MimeType, reader, input.Prepared.SizeBytes)
	if err != nil {
		return nil, ErrAssetUpload
	}

	var folderID *uuid.UUID
	if input.FolderID != nil {
		var folder models.AssetFolder
		if err := db.First(&folder, "id = ? AND site_id = ?", *input.FolderID, input.Site.ID).Error; err == nil {
			folderID = input.FolderID
		}
	}

	asset := models.Asset{
		ID:              assetID,
		SiteID:          input.Site.ID,
		Filename:        input.Filename,
		StorageKey:      result.StorageKey,
		StorageProvider: input.Site.StorageProvider,
		URL:             result.PublicURL,
		MimeType:        input.Prepared.MimeType,
		SizeBytes:       input.Prepared.SizeBytes,
		Width:           input.Prepared.Width,
		Height:          input.Prepared.Height,
		IsAnimated:      input.Prepared.IsAnimated,
		AltText:         input.AltText,
		UploadedBy:      input.UploadedBy,
		UploaderID:      input.UploaderID,
		FolderID:        folderID,
	}
	var thumbnail *models.AssetVariant
	if input.Thumbnail != nil {
		thumbnail = input.Thumbnail(asset)
	}
	var afterCreate func(tx *gorm.DB) error
	if input.AfterCreate != nil {
		afterCreate = func(tx *gorm.DB) error { return input.AfterCreate(tx, asset) }
	}
	if err := NewAssetService(db, input.Events).CreateWith(&asset, thumbnail, afterCreate); err != nil {
		cleanupKeys := []string{result.StorageKey}
		if thumbnail != nil {
			cleanupKeys = append(cleanupKeys, thumbnail.StorageKey)
		}
		for _, key := range cleanupKeys {
			if cleanupErr := storage.DeleteObjectForCleanup(input.Storage, key); cleanupErr != nil {
				slog.Error("Failed to remove orphaned upload after database error", "storage_key", key, "error", cleanupErr)
			}
		}
		return nil, err
	}
	return &asset, nil
}
