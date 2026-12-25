package services

import (
	"time"

	"github.com/google/uuid"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// AssetService owns asset database mutations. Object storage remains in the
// handlers/deletion worker so large network operations never hold a DB lock.
type AssetService struct {
	db       *gorm.DB
	recorder *webhooksvc.Recorder
}

func NewAssetService(db *gorm.DB, eventContext webhooksvc.EventContext) *AssetService {
	return &AssetService{db: db, recorder: webhooksvc.NewRecorder(db, eventContext)}
}

func (s *AssetService) Create(asset *models.Asset) error {
	return s.CreateWith(asset, nil, nil)
}

// CreateWith persists an asset, its thumbnail, and any related caller-owned
// records in one transaction. A browser-rendered thumbnail from
// StageClientThumbnail is published directly; without one, a durable render
// job is queued for the server fallback.
func (s *AssetService) CreateWith(asset *models.Asset, thumbnail *models.AssetVariant, afterCreate func(tx *gorm.DB) error) error {
	queued := false
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(asset).Error; err != nil {
			return err
		}
		if thumbnail != nil {
			if err := tx.Create(thumbnail).Error; err != nil {
				return err
			}
		} else {
			var err error
			if queued, err = queueThumbnail(tx, *asset); err != nil {
				return err
			}
		}
		if afterCreate != nil {
			if err := afterCreate(tx); err != nil {
				return err
			}
		}
		return s.record(tx, webhooksvc.EventAssetCreated, *asset)
	})
	if err == nil && queued {
		WakeImageRenderer()
	}
	return err
}

func (s *AssetService) UpdateMetadata(siteID string, assetID uuid.UUID, altText, caption string) (*models.Asset, error) {
	var asset models.Asset
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ? AND site_id = ? AND deletion_pending = FALSE", assetID, siteID).First(&asset).Error; err != nil {
			return err
		}
		asset.AltText = altText
		asset.Caption = caption
		if err := tx.Save(&asset).Error; err != nil {
			return err
		}
		return s.record(tx, webhooksvc.EventAssetUpdated, asset)
	})
	return &asset, err
}

func (s *AssetService) Move(siteID string, assetID uuid.UUID, folderID *uuid.UUID) (*models.Asset, error) {
	var asset models.Asset
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ? AND site_id = ? AND deletion_pending = FALSE", assetID, siteID).First(&asset).Error; err != nil {
			return err
		}
		asset.FolderID = folderID
		if err := tx.Save(&asset).Error; err != nil {
			return err
		}
		return s.record(tx, webhooksvc.EventAssetMoved, asset)
	})
	return &asset, err
}

// MoveMany moves the assets into a folder, or to the root when folderID is
// nil, and returns the IDs it moved. Unknown IDs are ignored.
func (s *AssetService) MoveMany(siteID string, assetIDs []uuid.UUID, folderID *uuid.UUID) (moved []uuid.UUID, err error) {
	err = s.db.Transaction(func(tx *gorm.DB) error {
		moved, err = s.moveSelected(tx, siteID, folderID, func() *gorm.DB {
			return tx.Where("site_id = ? AND id IN ? AND deletion_pending = FALSE", siteID, assetIDs)
		})
		return err
	})
	return moved, err
}

func (s *AssetService) ReparentFolderAssets(tx *gorm.DB, siteID string, fromFolderID uuid.UUID, toFolderID *uuid.UUID) error {
	_, err := s.moveSelected(tx, siteID, toFolderID, func() *gorm.DB {
		return tx.Where("site_id = ? AND folder_id = ? AND deletion_pending = FALSE", siteID, fromFolderID)
	})
	return err
}

// moveSelected moves the assets that selected matches with one update and
// returns their IDs.
func (s *AssetService) moveSelected(tx *gorm.DB, siteID string, toFolderID *uuid.UUID, selected func() *gorm.DB) ([]uuid.UUID, error) {
	// The events name the assets, so they are recorded before the move, which
	// may take the assets out of the selection.
	err := s.recorder.Record(tx, siteID, []string{webhooksvc.EventAssetMoved}, func() ([]webhooksvc.DomainEvent, error) {
		var assets []models.Asset
		if err := ReadyAssetVariants(selected()).Clauses(clause.Locking{Strength: "UPDATE"}).Find(&assets).Error; err != nil {
			return nil, err
		}
		events := make([]webhooksvc.DomainEvent, 0, len(assets))
		for _, asset := range assets {
			asset.FolderID = toFolderID
			events = append(events, assetEvent(webhooksvc.EventAssetMoved, asset, PresentAsset(asset)))
		}
		return events, nil
	})
	if err != nil {
		return nil, err
	}
	var moved []models.Asset
	if err := selected().Model(&moved).
		Clauses(database.ReturningID).
		Update("folder_id", toFolderID).Error; err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(moved))
	for _, asset := range moved {
		ids = append(ids, asset.ID)
	}
	return ids, nil
}

func (s *AssetService) FinalizeDeletion(tx *gorm.DB, asset models.Asset) error {
	result := tx.Where("id = ? AND deletion_pending = TRUE", asset.ID).Delete(&models.Asset{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return s.record(tx, webhooksvc.EventAssetDeleted, asset)
}

func (s *AssetService) record(tx *gorm.DB, eventType string, asset models.Asset) error {
	return s.recorder.Record(tx, asset.SiteID, []string{eventType}, func() ([]webhooksvc.DomainEvent, error) {
		presented := PresentAsset(asset)
		if eventType != webhooksvc.EventAssetDeleted {
			var enriched models.Asset
			if err := ReadyAssetVariants(tx).First(&enriched, "id = ? AND site_id = ?", asset.ID, asset.SiteID).Error; err != nil {
				return nil, err
			}
			presented = PresentAsset(enriched)
		}
		return []webhooksvc.DomainEvent{assetEvent(eventType, asset, presented)}, nil
	})
}

func assetEvent(eventType string, asset models.Asset, presented AssetResponse) webhooksvc.DomainEvent {
	return webhooksvc.DomainEvent{
		Type: eventType, AggregateType: "asset",
		AggregateID: asset.ID.String(), OccurredAt: time.Now().UTC(),
		Data: models.JSONMap{
			"id": asset.ID.String(), "filename": asset.Filename, "url": asset.URL,
			"mime_type": asset.MimeType, "size_bytes": asset.SizeBytes,
			"width": asset.Width, "height": asset.Height, "is_animated": asset.IsAnimated,
			"transformable": presented.Transformable, "transform_block_reason": presented.TransformBlockReason,
			"thumbnail": presented.Thumbnail, "variants": presented.Variants, "alt_text": asset.AltText,
			"caption": asset.Caption, "folder_id": asset.FolderID, "created_at": asset.CreatedAt,
		},
	}
}

// AssetStorageTotals summarizes a site's live assets. TotalBytes includes ready
// image variants because they occupy the same storage.
type AssetStorageTotals struct {
	Total      int64
	TotalBytes int64
	Images     int64
}

func SiteAssetStorageTotals(db *gorm.DB, siteID string) (AssetStorageTotals, error) {
	var totals AssetStorageTotals
	if err := db.Model(&models.Asset{}).Where("site_id = ? AND deletion_pending = FALSE", siteID).
		Select("COUNT(*) AS total, COALESCE(SUM(size_bytes), 0) AS total_bytes, COUNT(*) FILTER (WHERE mime_type LIKE 'image/%') AS images").
		Scan(&totals).Error; err != nil {
		return totals, err
	}
	var variantBytes int64
	if err := db.Model(&models.AssetVariant{}).
		Where("site_id = ? AND status = ? AND deletion_pending = FALSE", siteID, models.AssetVariantStatusReady).
		Select("COALESCE(SUM(size_bytes), 0)").Scan(&variantBytes).Error; err != nil {
		return totals, err
	}
	totals.TotalBytes += variantBytes
	return totals, nil
}
