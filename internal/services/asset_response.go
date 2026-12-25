package services

import (
	"time"

	"github.com/google/uuid"
	"github.com/walnut-cms/walnutcms/internal/imageprocessing"
	"github.com/walnut-cms/walnutcms/internal/models"
	"gorm.io/gorm"
)

type AssetRenditionResponse struct {
	ID        uuid.UUID      `json:"id"`
	Name      string         `json:"name"`
	URL       string         `json:"url"`
	MimeType  string         `json:"mime_type"`
	SizeBytes int64          `json:"size_bytes"`
	Width     int            `json:"width"`
	Height    int            `json:"height"`
	Transform models.JSONMap `json:"transform"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

type AssetResponse struct {
	ID                   uuid.UUID                         `json:"id"`
	SiteID               string                            `json:"site_id"`
	Filename             string                            `json:"filename"`
	StorageKey           string                            `json:"storage_key"`
	URL                  string                            `json:"url"`
	MimeType             string                            `json:"mime_type"`
	SizeBytes            int64                             `json:"size_bytes"`
	Width                *int                              `json:"width"`
	Height               *int                              `json:"height"`
	IsAnimated           bool                              `json:"is_animated"`
	Transformable        bool                              `json:"transformable"`
	TransformBlockReason *string                           `json:"transform_block_reason"`
	Thumbnail            *AssetRenditionResponse           `json:"thumbnail"`
	Variants             map[string]AssetRenditionResponse `json:"variants"`
	AltText              string                            `json:"alt_text"`
	Caption              string                            `json:"caption"`
	UploadedBy           string                            `json:"uploaded_by"`
	UploaderID           *string                           `json:"uploader_id,omitempty"`
	FolderID             *uuid.UUID                        `json:"folder_id"`
	CreatedAt            time.Time                         `json:"created_at"`
	// RenderJobs lists custom variants waiting for the server fallback
	// renderer. Only admin reads load jobs; public and event payloads omit it.
	RenderJobs map[string]AssetRenderJobResponse `json:"render_jobs,omitempty"`
}

// AssetRenderJobResponse is a queued server rendition. A failed job with
// retrying false has exhausted its attempts and needs a new request.
type AssetRenderJobResponse struct {
	Status    string         `json:"status"`
	Retrying  bool           `json:"retrying"`
	Transform models.JSONMap `json:"transform"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// ReadyAssetVariants loads only published renditions, for public reads and
// event payloads.
func ReadyAssetVariants(db *gorm.DB) *gorm.DB {
	return db.Preload("Variants", "status = ? AND deletion_pending = FALSE", models.AssetVariantStatusReady)
}

// AdminAssetVariants also loads render jobs so the dashboard can show
// variants still waiting for the server fallback renderer.
func AdminAssetVariants(db *gorm.DB) *gorm.DB {
	return db.Preload("Variants", "deletion_pending = FALSE")
}

func PresentAsset(asset models.Asset) AssetResponse {
	response := AssetResponse{
		ID: asset.ID, SiteID: asset.SiteID, Filename: asset.Filename, StorageKey: asset.StorageKey,
		URL: asset.URL, MimeType: asset.MimeType, SizeBytes: asset.SizeBytes, Width: asset.Width, Height: asset.Height,
		IsAnimated: asset.IsAnimated, AltText: asset.AltText, Caption: asset.Caption, UploadedBy: asset.UploadedBy,
		UploaderID: asset.UploaderID, FolderID: asset.FolderID, CreatedAt: asset.CreatedAt,
		Variants: make(map[string]AssetRenditionResponse),
	}
	if asset.Width != nil && asset.Height != nil {
		response.Transformable, _ = imageprocessing.Transformable(imageprocessing.Metadata{
			Width: *asset.Width, Height: *asset.Height, IsAnimated: asset.IsAnimated,
		})
		if !response.Transformable {
			_, reason := imageprocessing.Transformable(imageprocessing.Metadata{
				Width: *asset.Width, Height: *asset.Height, IsAnimated: asset.IsAnimated,
			})
			response.TransformBlockReason = &reason
		}
	} else if len(asset.MimeType) < 6 || asset.MimeType[:6] != "image/" {
		reason := "not_image"
		response.TransformBlockReason = &reason
	} else {
		reason := "unsupported"
		response.TransformBlockReason = &reason
	}
	for _, variant := range asset.Variants {
		if variant.DeletionPending {
			continue
		}
		if variant.Status != models.AssetVariantStatusReady {
			if variant.Kind == models.AssetVariantKindCustom {
				if response.RenderJobs == nil {
					response.RenderJobs = make(map[string]AssetRenderJobResponse)
				}
				response.RenderJobs[variant.Name] = AssetRenderJobResponse{
					Status: variant.Status, Retrying: variant.Attempts < maxRenderAttempts,
					Transform: variant.Transform, UpdatedAt: variant.UpdatedAt,
				}
			}
			continue
		}
		rendition := AssetRenditionResponse{
			ID: variant.ID, Name: variant.Name, URL: variant.URL, MimeType: variant.MimeType,
			SizeBytes: variant.SizeBytes, Width: variant.Width, Height: variant.Height,
			Transform: variant.Transform, CreatedAt: variant.CreatedAt, UpdatedAt: variant.UpdatedAt,
		}
		if variant.Kind == models.AssetVariantKindAdminThumbnail {
			response.Thumbnail = &rendition
		} else if variant.Kind == models.AssetVariantKindCustom {
			response.Variants[variant.Name] = rendition
		}
	}
	return response
}

func PresentAssets(assets []models.Asset) []AssetResponse {
	responses := make([]AssetResponse, len(assets))
	for i := range assets {
		responses[i] = PresentAsset(assets[i])
	}
	return responses
}
