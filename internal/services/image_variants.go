package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/walnut-cms/walnutcms/internal/coordination"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/imageprocessing"
	"github.com/walnut-cms/walnutcms/internal/imageworker"
	"github.com/walnut-cms/walnutcms/internal/mediaupload"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Image renditions are produced by the browser whenever one is involved. The
// server only validates a rendition's header against the planned output size.
// Uploads without a browser (public API, plugins) queue a render job that the
// elected worker runs in a short-lived child process, so the server process
// never decodes pixels.

const (
	// maxRenderAttempts bounds retries of a render job. A job whose image can
	// never render is exhausted immediately.
	maxRenderAttempts = 5
	// MaxClientRenditionBytes caps a browser-rendered image. The largest
	// permitted output (40 MP) is far below this in every supported format.
	MaxClientRenditionBytes = 128 << 20
	// MaxClientThumbnailBytes caps a browser-rendered admin thumbnail sent
	// with an upload. A 480 px edge stays far below this.
	MaxClientThumbnailBytes = 4 << 20
)

var (
	ErrRenditionRejected = errors.New("rendered image does not match the requested transform")
	variantNamePattern   = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
)

type ImageVariantService struct {
	db           *gorm.DB
	eventContext webhooksvc.EventContext
	render       renderFunc
}

// rendition is a validated image ready to be stored. A browser-rendered one
// stays in its spooled upload.
type rendition struct {
	file          MediaFile
	size          int64
	width, height int
}

func renderedInMemory(result *imageprocessing.Result) *rendition {
	return &rendition{file: bytes.NewReader(result.Bytes), size: int64(len(result.Bytes)), width: result.Width, height: result.Height}
}

// digest hashes prefix followed by the image.
func (r *rendition) digest(prefix []byte) ([sha256.Size]byte, error) {
	hash := sha256.New()
	hash.Write(prefix)
	if _, err := io.Copy(hash, io.NewSectionReader(r.file, 0, r.size)); err != nil {
		return [sha256.Size]byte{}, err
	}
	return [sha256.Size]byte(hash.Sum(nil)), nil
}

func (r *rendition) upload(ctx context.Context, client storage.Client, key, mimeType string) (*storage.UploadResult, error) {
	if _, err := r.file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return client.Upload(ctx, key, mimeType, r.file, r.size)
}

// renderFunc produces a rendition from a stored original. Production uses the
// isolated worker process; tests may substitute it.
type renderFunc func(ctx context.Context, source storage.Client, asset models.Asset, spec imageprocessing.Transform) (*imageprocessing.Result, error)

func NewImageVariantService(db *gorm.DB, eventContext webhooksvc.EventContext) *ImageVariantService {
	return &ImageVariantService{db: db, eventContext: eventContext, render: renderInWorker}
}

func ValidateVariantName(name string) error {
	if len(name) == 0 || len(name) > 64 || !variantNamePattern.MatchString(name) {
		return errors.New("variant name must be a lowercase slug between 1 and 64 characters")
	}
	return nil
}

// PlanAssetRendition validates spec against a stored asset and returns the
// exact output size. It reads only persisted metadata.
func PlanAssetRendition(asset models.Asset, spec imageprocessing.Transform) (int, int, error) {
	transformable, reason := imageprocessing.Transformable(imageprocessing.Metadata{
		Width: valueOrZero(asset.Width), Height: valueOrZero(asset.Height), IsAnimated: asset.IsAnimated,
	})
	if !transformable {
		switch reason {
		case "animated":
			return 0, 0, imageprocessing.ErrAnimated
		case "pixel_limit":
			return 0, 0, imageprocessing.ErrPixelLimit
		default:
			return 0, 0, imageprocessing.ErrUnsupported
		}
	}
	if _, ok := mediaupload.Extension(asset.MimeType); !ok {
		return 0, 0, imageprocessing.ErrUnsupported
	}
	return imageprocessing.PlanOutput(valueOrZero(asset.Width), valueOrZero(asset.Height), spec)
}

// validateClientRendition checks a browser-rendered image from its header:
// same format as the original and exactly the planned size.
func validateClientRendition(asset models.Asset, spec imageprocessing.Transform, file MediaFile) (*rendition, error) {
	width, height, err := PlanAssetRendition(asset, spec)
	if err != nil {
		return nil, err
	}
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if size == 0 || size > MaxClientRenditionBytes {
		return nil, ErrRenditionRejected
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	mimeType, _, err := mediaupload.Detect(file)
	if err != nil || mimeType != asset.MimeType {
		return nil, ErrRenditionRejected
	}
	if err := imageprocessing.ValidateRenditionReader(file, size, asset.MimeType, width, height); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRenditionRejected, err)
	}
	return &rendition{file: file, size: size, width: width, height: height}, nil
}

func (s *ImageVariantService) loadActiveAsset(ctx context.Context, siteID string, assetID uuid.UUID) (models.Asset, error) {
	var asset models.Asset
	err := s.db.WithContext(ctx).First(&asset, "id = ? AND site_id = ? AND deletion_pending = FALSE", assetID, siteID).Error
	return asset, err
}

// PublishClientVariant publishes a browser-rendered custom variant. It
// replaces the ready variant of the same name and supersedes a queued job.
func (s *ImageVariantService) PublishClientVariant(
	ctx context.Context,
	site *models.Site,
	assetID uuid.UUID,
	name string,
	spec imageprocessing.Transform,
	file MediaFile,
	clientFactory AssetDeletionClientFactory,
) (bool, error) {
	if err := ValidateVariantName(name); err != nil {
		return false, err
	}
	asset, err := s.loadActiveAsset(ctx, site.ID, assetID)
	if err != nil {
		return false, err
	}
	result, err := validateClientRendition(asset, spec, file)
	if err != nil {
		return false, err
	}
	return s.publish(ctx, site, asset, models.AssetVariantKindCustom, name, spec, nil, result, clientFactory)
}

// QueueVariant records a custom variant for the server fallback renderer. The
// current ready variant keeps serving until the new rendition is published.
func (s *ImageVariantService) QueueVariant(ctx context.Context, site *models.Site, assetID uuid.UUID, name string, spec imageprocessing.Transform) error {
	if err := ValidateVariantName(name); err != nil {
		return err
	}
	asset, err := s.loadActiveAsset(ctx, site.ID, assetID)
	if err != nil {
		return err
	}
	if _, _, err := PlanAssetRendition(asset, spec); err != nil {
		return err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var activeAsset models.Asset
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(
			&activeAsset, "id = ? AND site_id = ? AND deletion_pending = FALSE", asset.ID, asset.SiteID,
		).Error; err != nil {
			return err
		}
		transform := transformToJSONMap(spec)
		update := tx.Model(&models.AssetVariant{}).
			Where("asset_id = ? AND kind = ? AND name = ? AND deletion_pending = FALSE AND status <> ?",
				asset.ID, models.AssetVariantKindCustom, name, models.AssetVariantStatusReady).
			Updates(map[string]interface{}{
				"status": models.AssetVariantStatusPending, "transform": transform,
				"attempts": 0, "last_error": "", "next_retry_at": nil,
			})
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected == 0 {
			if err := tx.Create(&models.AssetVariant{
				SiteID: asset.SiteID, AssetID: asset.ID, Name: name, Kind: models.AssetVariantKindCustom,
				Status: models.AssetVariantStatusPending, Transform: transform,
			}).Error; err != nil {
				return err
			}
		}
		return notifyRenderQueued(tx)
	})
	if err != nil {
		return err
	}
	WakeImageRenderer()
	return nil
}

// StageClientThumbnail validates and stores a browser-rendered thumbnail for
// an asset that is about to be created. The returned variant is persisted by
// AssetService.CreateWithThumbnail; on failure the caller removes its object.
func StageClientThumbnail(ctx context.Context, asset models.Asset, file MediaFile, client storage.Client) (*models.AssetVariant, error) {
	result, err := validateClientRendition(asset, imageprocessing.ThumbnailTransform(), file)
	if err != nil {
		return nil, err
	}
	digest, err := result.digest(nil)
	if err != nil {
		return nil, err
	}
	extension, _ := mediaupload.Extension(asset.MimeType)
	key := imageVariantStorageKey(asset.ID, "system", "thumbnail", digest, extension)
	upload, err := result.upload(ctx, client, key, asset.MimeType)
	if err != nil {
		return nil, err
	}
	return &models.AssetVariant{
		SiteID: asset.SiteID, AssetID: asset.ID, Name: "thumbnail", Kind: models.AssetVariantKindAdminThumbnail,
		Status: models.AssetVariantStatusReady, StorageKey: upload.StorageKey, StorageProvider: asset.StorageProvider, URL: upload.PublicURL,
		MimeType: asset.MimeType, SizeBytes: result.size, Width: result.width, Height: result.height,
		Transform: transformToJSONMap(imageprocessing.ThumbnailTransform()),
	}, nil
}

// publish stores a rendition and makes it the ready variant of its name. When
// job is set, publication succeeds only if that job is still the current
// request for the name; a newer request or a competing publication wins. The
// rendition goes to the storage the site uses now.
func (s *ImageVariantService) publish(
	ctx context.Context,
	site *models.Site,
	asset models.Asset,
	kind, name string,
	spec imageprocessing.Transform,
	job *models.AssetVariant,
	result *rendition,
	clientFactory AssetDeletionClientFactory,
) (bool, error) {
	client := clientFactory(site)
	extension, ok := mediaupload.Extension(asset.MimeType)
	if !ok {
		return false, imageprocessing.ErrUnsupported
	}
	directory := "variants"
	if kind == models.AssetVariantKindAdminThumbnail {
		directory = "system"
	}
	transformJSON, err := json.Marshal(spec)
	if err != nil {
		return false, err
	}
	digest, err := result.digest(transformJSON)
	if err != nil {
		return false, err
	}
	key := imageVariantStorageKey(asset.ID, directory, name, digest, extension)
	upload, err := result.upload(ctx, client, key, asset.MimeType)
	if err != nil {
		return false, err
	}

	ready := map[string]interface{}{
		"status": models.AssetVariantStatusReady, "storage_key": upload.StorageKey, "storage_provider": site.StorageProvider, "url": upload.PublicURL,
		"mime_type": asset.MimeType, "size_bytes": result.size, "width": result.width, "height": result.height,
		"attempts": 0, "last_error": "", "next_retry_at": nil,
	}
	var previous models.AssetVariant
	replaced := false
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var activeAsset models.Asset
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(
			&activeAsset, "id = ? AND site_id = ? AND deletion_pending = FALSE", asset.ID, asset.SiteID,
		).Error; err != nil {
			return err
		}
		if job != nil {
			var current models.AssetVariant
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current,
				"id = ? AND deletion_pending = FALSE AND status IN ? AND transform = CAST(? AS jsonb)",
				job.ID, []string{models.AssetVariantStatusPending, models.AssetVariantStatusFailed}, string(transformJSON),
			).Error; err != nil {
				return err
			}
		} else if err := tx.Where(
			"asset_id = ? AND kind = ? AND name = ? AND deletion_pending = FALSE AND status <> ?",
			asset.ID, kind, name, models.AssetVariantStatusReady,
		).Delete(&models.AssetVariant{}).Error; err != nil {
			// A browser rendition supersedes any queued job for the name.
			return err
		}

		lookup := tx.Where("asset_id = ? AND kind = ? AND name = ? AND deletion_pending = FALSE AND status = ?",
			asset.ID, kind, name, models.AssetVariantStatusReady).First(&previous)
		if lookup.Error == nil {
			replaced = true
			if err := tx.Model(&previous).Updates(map[string]interface{}{
				"deletion_pending": true, "deletion_requested_at": time.Now(),
			}).Error; err != nil {
				return err
			}
		} else if !errors.Is(lookup.Error, gorm.ErrRecordNotFound) {
			return lookup.Error
		}

		if job != nil {
			if err := tx.Model(&models.AssetVariant{}).Where("id = ?", job.ID).Updates(ready).Error; err != nil {
				return err
			}
		} else if err := tx.Create(&models.AssetVariant{
			SiteID: asset.SiteID, AssetID: asset.ID, Name: name, Kind: kind,
			Status: models.AssetVariantStatusReady, StorageKey: upload.StorageKey, StorageProvider: site.StorageProvider, URL: upload.PublicURL,
			MimeType: asset.MimeType, SizeBytes: result.size, Width: result.width, Height: result.height,
			Transform: transformToJSONMap(spec),
		}).Error; err != nil {
			return err
		}
		if err := announcePublicChange(tx, asset.SiteID); err != nil {
			return err
		}
		return s.recordAssetUpdated(tx, activeAsset)
	})
	if err != nil {
		_ = storage.DeleteObjectForCleanup(client, upload.StorageKey)
		return false, err
	}
	if replaced {
		s.finalizeVariantDeletionUnlessDeferred(ctx, clientFactory, site, &previous)
	}
	invalidateLocalPublicResponses(asset.SiteID)
	return replaced, nil
}

// RequestDeletion removes a custom variant name: its ready rendition and any
// queued job. It reports whether storage cleanup completed immediately.
func (s *ImageVariantService) RequestDeletion(ctx context.Context, site *models.Site, assetID uuid.UUID, name string, clientFactory AssetDeletionClientFactory) (bool, error) {
	if err := ValidateVariantName(name); err != nil {
		return false, err
	}
	var variants []models.AssetVariant
	if err := s.db.WithContext(ctx).Where(
		"site_id = ? AND asset_id = ? AND kind = ? AND name = ? AND deletion_pending = FALSE",
		site.ID, assetID, models.AssetVariantKindCustom, name,
	).Find(&variants).Error; err != nil {
		return false, err
	}
	if len(variants) == 0 {
		return false, gorm.ErrRecordNotFound
	}
	ids := make([]uuid.UUID, len(variants))
	for i := range variants {
		ids[i] = variants[i].ID
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.AssetVariant{}).Where("id IN ?", ids).Updates(map[string]interface{}{
			"deletion_pending": true, "deletion_requested_at": time.Now(),
		}).Error; err != nil {
			return err
		}
		var asset models.Asset
		if err := tx.First(&asset, "id = ? AND site_id = ?", assetID, site.ID).Error; err != nil {
			return err
		}
		if err := announcePublicChange(tx, site.ID); err != nil {
			return err
		}
		return s.recordAssetUpdated(tx, asset)
	}); err != nil {
		return false, err
	}
	deleted := true
	for i := range variants {
		variants[i].DeletionPending = true
		if !s.finalizeVariantDeletionUnlessDeferred(ctx, clientFactory, site, &variants[i]) {
			deleted = false
		}
	}
	invalidateLocalPublicResponses(site.ID)
	return deleted, nil
}

// finalizeVariantDeletionUnlessDeferred purges a variant that is already
// hidden. After a rollback the purge waits for RetryDeletions under a release
// that knows the whole schema, because newer tables may reference its bytes.
func (s *ImageVariantService) finalizeVariantDeletionUnlessDeferred(ctx context.Context, clientFactory AssetDeletionClientFactory, site *models.Site, variant *models.AssetVariant) bool {
	if ahead, err := database.DatabaseAheadOfRuntime(s.db); err != nil || ahead {
		return false
	}
	return s.tryFinalizeVariantDeletion(ctx, clientFactory, site, variant)
}

// queueThumbnail records the admin thumbnail job for a new asset. Callers
// commit the transaction before waking the renderer.
func queueThumbnail(tx *gorm.DB, asset models.Asset) (bool, error) {
	if _, _, err := PlanAssetRendition(asset, imageprocessing.ThumbnailTransform()); err != nil {
		return false, nil
	}
	variant := models.AssetVariant{
		SiteID: asset.SiteID, AssetID: asset.ID, Name: "thumbnail", Kind: models.AssetVariantKindAdminThumbnail,
		Status:    models.AssetVariantStatusPending,
		Transform: transformToJSONMap(imageprocessing.ThumbnailTransform()),
	}
	result := tx.Where(
		"asset_id = ? AND kind = ? AND name = ? AND deletion_pending = FALSE",
		asset.ID, models.AssetVariantKindAdminThumbnail, "thumbnail",
	).FirstOrCreate(&variant)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		return false, nil
	}
	return true, notifyRenderQueued(tx)
}

// dueRenderJobs selects jobs whose next attempt is due, oldest first.
func (s *ImageVariantService) dueRenderJobs(ctx context.Context, limit int) ([]models.AssetVariant, error) {
	var jobs []models.AssetVariant
	err := s.db.WithContext(ctx).Where(
		"deletion_pending = FALSE AND status IN ? AND attempts < ? AND (next_retry_at IS NULL OR next_retry_at <= ?)",
		[]string{models.AssetVariantStatusPending, models.AssetVariantStatusFailed}, maxRenderAttempts, time.Now(),
	).Order("next_retry_at ASC NULLS FIRST, created_at ASC").Limit(limit).Find(&jobs).Error
	return jobs, err
}

// NextRenderDue returns when the earliest render job becomes due (now for a
// job never attempted), or nil when there is no render work.
func (s *ImageVariantService) NextRenderDue(ctx context.Context) (*time.Time, error) {
	// MIN over no rows is NULL. Scanning through sql.NullTime keeps an empty
	// queue from surfacing as a scan error.
	var next sql.NullTime
	err := s.db.WithContext(ctx).Model(&models.AssetVariant{}).
		Where("deletion_pending = FALSE AND status IN ? AND attempts < ?",
			[]string{models.AssetVariantStatusPending, models.AssetVariantStatusFailed}, maxRenderAttempts).
		Select("MIN(COALESCE(next_retry_at, now()))").Row().Scan(&next)
	if err != nil || !next.Valid {
		return nil, err
	}
	return &next.Time, nil
}

// ProcessRenderJobs renders up to limit due jobs, one at a time. It returns how
// many it attempted and the joined failures of individual jobs; each failure
// is already recorded on its job for retry.
func (s *ImageVariantService) ProcessRenderJobs(ctx context.Context, limit int, clientFactory AssetDeletionClientFactory) (int, error) {
	if ahead, err := database.DatabaseAheadOfRuntime(s.db); err != nil {
		return 0, err
	} else if ahead {
		return 0, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	if clientFactory == nil {
		clientFactory = storage.NewClientForSite
	}
	jobs, err := s.dueRenderJobs(ctx, limit)
	if err != nil {
		return 0, err
	}
	sites := map[string]*models.Site{}
	var failures []error
	for i := range jobs {
		if ctx.Err() != nil {
			return i, errors.Join(append(failures, ctx.Err())...)
		}
		job := &jobs[i]
		site := sites[job.SiteID]
		if site == nil {
			var loaded models.Site
			if err := s.db.WithContext(ctx).First(&loaded, "id = ?", job.SiteID).Error; err != nil {
				s.recordRenderFailure(job, err, false)
				failures = append(failures, fmt.Errorf("load site %s for render job: %w", job.SiteID, err))
				continue
			}
			site = &loaded
			sites[job.SiteID] = site
		}
		if err := s.runRenderJob(ctx, site, job, clientFactory); err != nil {
			failures = append(failures, fmt.Errorf("render %s %s for asset %s: %w", job.Kind, job.Name, job.AssetID, err))
		}
	}
	return len(jobs), errors.Join(failures...)
}

// runRenderJob attempts one job. Every attempt either publishes, records a
// failure with its next retry time, or loses to a newer request for the same
// name, so the dispatcher never re-selects a job it cannot make progress on.
func (s *ImageVariantService) runRenderJob(ctx context.Context, site *models.Site, job *models.AssetVariant, clientFactory AssetDeletionClientFactory) error {
	asset, err := s.loadActiveAsset(ctx, site.ID, job.AssetID)
	if err != nil {
		// An asset being deleted takes its jobs with it; back off until then.
		s.recordRenderFailure(job, err, false)
		return err
	}
	spec, err := transformFromJSONMap(job.Transform)
	if err != nil {
		s.recordRenderFailure(job, err, true)
		return err
	}
	if _, _, err := PlanAssetRendition(asset, spec); err != nil {
		s.recordRenderFailure(job, err, true)
		return err
	}
	result, err := s.render(ctx, clientFactory(storage.SiteForObject(site, asset.StorageProvider)), asset, spec)
	if err != nil {
		permanent := errors.Is(err, imageworker.ErrInvalidImage) ||
			// Another job may have been using the memory the first time.
			errors.Is(err, imageworker.ErrKilled) && job.Attempts > 0
		s.recordRenderFailure(job, err, permanent)
		return err
	}
	if _, err := s.publish(ctx, site, asset, job.Kind, job.Name, spec, job, renderedInMemory(result), clientFactory); err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			s.recordRenderFailure(job, err, false)
		}
		return err
	}
	return nil
}

func renderInWorker(ctx context.Context, client storage.Client, asset models.Asset, spec imageprocessing.Transform) (*imageprocessing.Result, error) {
	if asset.SizeBytes <= 0 {
		return nil, fmt.Errorf("%w: stored image has an invalid size", imageworker.ErrInvalidImage)
	}
	renderCtx, cancel := context.WithTimeout(ctx, imageworker.DefaultTimeout)
	defer cancel()
	source, err := client.Download(renderCtx, asset.StorageKey)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	return imageworker.Render(renderCtx, source, asset.MimeType, spec, asset.SizeBytes)
}

// recordRenderFailure schedules a retry with exponential backoff, or exhausts
// the job when the failure is permanent. A job already published or replaced
// by a competing request is left untouched.
func (s *ImageVariantService) recordRenderFailure(job *models.AssetVariant, failure error, permanent bool) {
	updates := map[string]interface{}{
		"status": models.AssetVariantStatusFailed, "last_error": truncateError(failure),
	}
	if permanent || job.Attempts+1 >= maxRenderAttempts {
		updates["attempts"] = maxRenderAttempts
		updates["next_retry_at"] = nil
	} else {
		updates["attempts"] = gorm.Expr("attempts + 1")
		updates["next_retry_at"] = time.Now().Add(time.Duration(min(60, 1<<min(job.Attempts, 5))) * time.Minute)
	}
	_ = s.db.Model(&models.AssetVariant{}).
		Where("id = ? AND deletion_pending = FALSE AND status IN ?", job.ID, []string{
			models.AssetVariantStatusPending,
			models.AssetVariantStatusFailed,
		}).Updates(updates).Error
}

// RetryDeletions finalizes variants whose storage cleanup was deferred or
// failed.
func (s *ImageVariantService) RetryDeletions(ctx context.Context, limit int, clientFactory AssetDeletionClientFactory) error {
	if ahead, err := database.DatabaseAheadOfRuntime(s.db); err != nil {
		return err
	} else if ahead {
		return nil
	}
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	if clientFactory == nil {
		clientFactory = storage.NewClientForSite
	}
	// Failed items move behind less-attempted work so a persistent storage
	// failure cannot block the queue.
	var variants []models.AssetVariant
	if err := s.db.WithContext(ctx).
		Where("deletion_pending = TRUE").
		Where("deletion_last_error <> ?", RecoveryDeletionQuarantine).
		Order("deletion_attempts ASC, deletion_requested_at ASC NULLS FIRST, created_at ASC").
		Limit(limit).
		Find(&variants).Error; err != nil {
		return err
	}
	sites := map[string]*models.Site{}
	for i := range variants {
		variant := &variants[i]
		site := sites[variant.SiteID]
		if site == nil {
			var loaded models.Site
			if err := s.db.WithContext(ctx).First(&loaded, "id = ?", variant.SiteID).Error; err != nil {
				continue
			}
			site = &loaded
			sites[variant.SiteID] = site
		}
		s.tryFinalizeVariantDeletion(ctx, clientFactory, site, variant)
	}
	return nil
}

func (s *ImageVariantService) tryFinalizeVariantDeletion(ctx context.Context, clientFactory AssetDeletionClientFactory, site *models.Site, variant *models.AssetVariant) bool {
	if strings.TrimSpace(variant.StorageKey) != "" {
		var activeReferences int64
		if err := s.db.WithContext(ctx).Model(&models.AssetVariant{}).
			Where("storage_key = ? AND deletion_pending = FALSE", variant.StorageKey).
			Count(&activeReferences).Error; err != nil {
			s.recordVariantDeletionFailure(ctx, variant, err)
			return false
		}
		if activeReferences == 0 {
			err := deleteStoredObject(ctx, s.db, clientFactory, site, storedObject{variant.StorageProvider, variant.StorageKey})
			if errors.Is(err, coordination.ErrLockHeld) {
				return false
			}
			if err != nil {
				s.recordVariantDeletionFailure(ctx, variant, err)
				return false
			}
		}
	}
	return s.db.WithContext(ctx).Where("id = ? AND deletion_pending = TRUE", variant.ID).Delete(&models.AssetVariant{}).Error == nil
}

func (s *ImageVariantService) recordVariantDeletionFailure(ctx context.Context, variant *models.AssetVariant, failure error) {
	_ = s.db.WithContext(ctx).Model(variant).Updates(map[string]interface{}{
		"deletion_attempts": gorm.Expr("deletion_attempts + 1"), "deletion_last_error": truncateError(failure),
	}).Error
}

func (s *ImageVariantService) recordAssetUpdated(tx *gorm.DB, asset models.Asset) error {
	return NewAssetService(tx, s.eventContext).record(tx, webhooksvc.EventAssetUpdated, asset)
}

func transformToJSONMap(spec imageprocessing.Transform) models.JSONMap {
	data, _ := json.Marshal(spec)
	var result models.JSONMap
	_ = json.Unmarshal(data, &result)
	return result
}

func transformFromJSONMap(transform models.JSONMap) (imageprocessing.Transform, error) {
	data, err := json.Marshal(transform)
	if err != nil {
		return imageprocessing.Transform{}, err
	}
	var spec imageprocessing.Transform
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&spec); err != nil {
		return imageprocessing.Transform{}, fmt.Errorf("invalid stored transform: %w", err)
	}
	return spec, nil
}

// imageVariantStorageKey gives every upload attempt ownership of its object.
// A losing database transaction can then clean up its key without deleting an
// identical object already published by another replica.
func imageVariantStorageKey(assetID uuid.UUID, directory, name string, digest [sha256.Size]byte, extension string) string {
	return fmt.Sprintf(
		"uploads/%s/%s/%s-%s-%s%s",
		assetID,
		directory,
		name,
		hex.EncodeToString(digest[:6]),
		uuid.NewString(),
		extension,
	)
}

func valueOrZero(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func truncateError(err error) string {
	message := strings.TrimSpace(err.Error())
	if len(message) > maxAssetDeletionErrorLength {
		message = message[:maxAssetDeletionErrorLength]
	}
	return message
}
