package services

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/coordination"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const maxAssetDeletionErrorLength = 2000

// Recovery retains deletion tombstones but must not replay external deletions.
// An explicit new deletion request clears this marker after operator review.
const RecoveryDeletionQuarantine = "Recovery timeline: deletion requires explicit review"

type AssetDeletionClientFactory func(*models.Site) storage.Client

type AssetDeletionResult struct {
	Found   int
	Deleted []uuid.UUID
	Pending []uuid.UUID
}

type AssetDeletionService struct {
	db            *gorm.DB
	clientFactory AssetDeletionClientFactory
	eventContext  webhooksvc.EventContext
	keepUsed      bool
}

// KeepingUsed returns a copy that refuses, with an InUseError, to delete
// assets that entries use.
func (s *AssetDeletionService) KeepingUsed() *AssetDeletionService {
	copy := *s
	copy.keepUsed = true
	return &copy
}

func (s *AssetDeletionService) WithWebhookEvents(eventContext webhooksvc.EventContext) *AssetDeletionService {
	copy := *s
	copy.eventContext = eventContext
	return &copy
}

func NewAssetDeletionService(db *gorm.DB, factory AssetDeletionClientFactory) *AssetDeletionService {
	if factory == nil {
		factory = storage.NewClientForSite
	}
	return &AssetDeletionService{
		db: db, clientFactory: factory,
		eventContext: webhooksvc.EventContext{Suppress: true},
	}
}

// storedObject names one file by where it was written.
type storedObject struct {
	provider string
	key      string
}

// deleteStoredObject removes one file of a site. It returns
// coordination.ErrLockHeld when the file has to stay for now: while a backup may
// read it from this server's disk, or until a restored copy is activated.
func deleteStoredObject(ctx context.Context, db *gorm.DB, factory AssetDeletionClientFactory, site *models.Site, object storedObject) error {
	// The server this copy was made from still uses the same buckets.
	if IsInstancePaused() {
		return coordination.ErrLockHeld
	}
	client := factory(storage.SiteForObject(site, object.provider))
	if object.provider != string(models.StorageProviderLocal) {
		return client.DeleteObject(ctx, object.key)
	}
	return coordination.WhileStoredFilesRemovable(ctx, db, func() error {
		return client.DeleteObject(ctx, object.key)
	})
}

// RequestDeletion persists intent before touching object storage. If the
// process stops at any later point, RetryPending can safely continue because
// object deletion is idempotent and the asset row remains until finalization.
func (s *AssetDeletionService) RequestDeletion(ctx context.Context, site *models.Site, ids []uuid.UUID) (AssetDeletionResult, error) {
	result := AssetDeletionResult{}
	if len(ids) == 0 {
		return result, nil
	}

	now := time.Now()
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if s.keepUsed {
			// A save that uses an asset holds a lock on it until it commits, so
			// under this lock no new use can be missed.
			if err := tx.Exec("SELECT 1 FROM assets WHERE site_id = ? AND id IN ? ORDER BY id FOR UPDATE", site.ID, ids).Error; err != nil {
				return err
			}
			if err := requireUnused(NewContentService(tx).AssetUsage(site.ID, ids)); err != nil {
				return err
			}
		}
		if err := tx.Model(&models.Asset{}).
			Where("site_id = ? AND id IN ?", site.ID, ids).
			Updates(map[string]interface{}{
				"deletion_pending": true, "deletion_requested_at": now, "deletion_last_error": "",
			}).Error; err != nil {
			return err
		}
		return tx.Model(&models.AssetVariant{}).
			Where("site_id = ? AND asset_id IN ? AND deletion_pending = FALSE", site.ID, ids).
			Updates(map[string]interface{}{
				"deletion_pending": true, "deletion_requested_at": now, "deletion_last_error": "",
			}).Error
	}); err != nil {
		return result, err
	}

	var assets []models.Asset
	if err := s.db.WithContext(ctx).
		Where("site_id = ? AND id IN ? AND deletion_pending = TRUE", site.ID, ids).
		Find(&assets).Error; err != nil {
		return result, err
	}
	result.Found = len(assets)
	// After a rollback, newer releases may reference these objects from tables
	// this build cannot see. The assets are hidden now and their bytes are
	// purged by RetryPending once a release that knows the whole schema runs.
	if ahead, err := database.DatabaseAheadOfRuntime(s.db); err != nil {
		return result, err
	} else if ahead {
		for i := range assets {
			result.Pending = append(result.Pending, assets[i].ID)
		}
		return result, nil
	}
	for i := range assets {
		s.processOne(ctx, site, &assets[i], &result)
	}
	return result, nil
}

// RetryPending processes a bounded batch for the background scheduler.
func (s *AssetDeletionService) RetryPending(ctx context.Context, limit int) error {
	if ahead, err := database.DatabaseAheadOfRuntime(s.db); err != nil {
		return err
	} else if ahead {
		return nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	var assets []models.Asset
	if err := s.db.WithContext(ctx).
		Where("deletion_pending = TRUE").
		Where("deletion_last_error <> ?", RecoveryDeletionQuarantine).
		Order("deletion_requested_at ASC NULLS FIRST").
		Limit(limit).
		Find(&assets).Error; err != nil {
		return err
	}

	sites := make(map[string]*models.Site)
	for i := range assets {
		asset := &assets[i]
		site := sites[asset.SiteID]
		if site == nil {
			var loaded models.Site
			if err := s.db.WithContext(ctx).First(&loaded, "id = ?", asset.SiteID).Error; err != nil {
				s.recordFailure(ctx, asset.ID, err)
				continue
			}
			site = &loaded
			sites[asset.SiteID] = site
		}
		result := AssetDeletionResult{}
		s.processOne(ctx, site, asset, &result)
	}
	return nil
}

func (s *AssetDeletionService) processOne(ctx context.Context, site *models.Site, asset *models.Asset, result *AssetDeletionResult) {
	var variants []models.AssetVariant
	if err := s.db.WithContext(ctx).Where("asset_id = ?", asset.ID).Find(&variants).Error; err != nil {
		s.recordFailure(ctx, asset.ID, err)
		result.Pending = append(result.Pending, asset.ID)
		return
	}
	objects := make([]storedObject, 0, len(variants)+1)
	for i := range variants {
		if strings.TrimSpace(variants[i].StorageKey) != "" {
			objects = append(objects, storedObject{variants[i].StorageProvider, variants[i].StorageKey})
		}
	}
	objects = append(objects, storedObject{asset.StorageProvider, asset.StorageKey})
	for _, object := range objects {
		err := deleteStoredObject(ctx, s.db, s.clientFactory, site, object)
		if err == nil {
			continue
		}
		// A file that has to stay for now is not a failure.
		if !errors.Is(err, coordination.ErrLockHeld) {
			s.recordFailure(ctx, asset.ID, err)
		}
		result.Pending = append(result.Pending, asset.ID)
		return
	}

	assetService := NewAssetService(s.db.WithContext(ctx), s.eventContext)
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return assetService.FinalizeDeletion(tx, *asset)
	}); err != nil {
		s.recordFailure(ctx, asset.ID, err)
		result.Pending = append(result.Pending, asset.ID)
		return
	}
	result.Deleted = append(result.Deleted, asset.ID)
}

func (s *AssetDeletionService) recordFailure(ctx context.Context, id uuid.UUID, failure error) {
	message := strings.TrimSpace(failure.Error())
	if len(message) > maxAssetDeletionErrorLength {
		message = message[:maxAssetDeletionErrorLength]
	}
	_ = s.db.WithContext(ctx).Model(&models.Asset{}).
		Where("id = ? AND deletion_pending = TRUE", id).
		Updates(map[string]interface{}{
			"deletion_attempts":   gorm.Expr("deletion_attempts + 1"),
			"deletion_last_error": message,
		}).Error
}
