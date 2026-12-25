package admin

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/imageprocessing"
	"github.com/walnut-cms/walnutcms/internal/mediaupload"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

type imageVariantRequest struct {
	Crop           *imageprocessing.Crop `json:"crop,omitempty"`
	Width          int                   `json:"width,omitempty"`
	Height         int                   `json:"height,omitempty"`
	Rotation       int                   `json:"rotation,omitempty"`
	FlipHorizontal bool                  `json:"flip_horizontal,omitempty"`
	FlipVertical   bool                  `json:"flip_vertical,omitempty"`
}

func (request imageVariantRequest) transform() imageprocessing.Transform {
	return imageprocessing.Transform{
		Crop: request.Crop, Width: request.Width, Height: request.Height, Rotation: request.Rotation,
		FlipHorizontal: request.FlipHorizontal, FlipVertical: request.FlipVertical,
	}
}

func IsMultipartRequest(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediaType == "multipart/form-data"
}

// PutImageVariant creates or replaces a custom variant. The dashboard renders
// the variant in the browser and uploads it as multipart (a "transform" JSON
// field and the rendered "file"); the server validates its header and publishes
// it. A JSON body carries only the transform: the variant is queued for the
// server fallback renderer and the response is 202 Accepted.
func (h *Handler) PutImageVariant(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	assetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		response.ValidationError(w, "Invalid asset ID", nil)
		return
	}
	name := chi.URLParam(r, "name")
	if err := services.ValidateVariantName(name); err != nil {
		response.ValidationError(w, err.Error(), nil)
		return
	}
	variantService := services.NewImageVariantService(h.db, webhookEventContext(r))

	if !IsMultipartRequest(r) {
		var request imageVariantRequest
		if !httprequest.DecodeStrictJSON(w, r, &request) {
			return
		}
		if err := variantService.QueueVariant(r.Context(), site, assetID, name, request.transform()); err != nil {
			respondImageVariantError(w, err)
			return
		}
		response.JSON(w, http.StatusAccepted, map[string]string{"status": "pending", "name": name})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, services.MaxClientRenditionBytes+multipartOverheadBytes)
	if err := r.ParseMultipartForm(mediaupload.MultipartMemoryBytes); err != nil {
		response.Error(w, http.StatusRequestEntityTooLarge, "request_failed", "Rendered image exceeds the maximum allowed size")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	var request imageVariantRequest
	if !httprequest.DecodeStrictJSONField(w, r.FormValue("transform"), &request) {
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		response.BadRequest(w, "file is required")
		return
	}
	defer file.Close()
	if header.Size > services.MaxClientRenditionBytes {
		response.Error(w, http.StatusRequestEntityTooLarge, "request_failed", "Rendered image exceeds the maximum allowed size")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	replaced, err := variantService.PublishClientVariant(ctx, site, assetID, name, request.transform(), file, GetStorageClient)
	if err != nil {
		respondImageVariantError(w, err)
		return
	}

	var asset models.Asset
	if err := services.AdminAssetVariants(h.db).First(&asset, "id = ? AND site_id = ?", assetID, site.ID).Error; err != nil {
		response.InternalError(w, "Failed to load updated asset")
		return
	}
	middleware.InvalidateSiteResponseCache(site.ID)
	status := http.StatusCreated
	if replaced {
		status = http.StatusOK
	}
	response.JSON(w, status, services.PresentAsset(asset))
}

func respondImageVariantError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.NotFound(w, "Asset")
	case errors.Is(err, services.ErrRenditionRejected):
		response.Error(w, http.StatusUnprocessableEntity, "invalid_rendition", "Rendered image does not match the requested transform")
	case errors.Is(err, imageprocessing.ErrAnimated), errors.Is(err, imageprocessing.ErrPixelLimit),
		errors.Is(err, imageprocessing.ErrInvalidCrop), errors.Is(err, imageprocessing.ErrInvalidOutput),
		errors.Is(err, imageprocessing.ErrInvalidRotation),
		errors.Is(err, imageprocessing.ErrUnsupported):
		response.Error(w, http.StatusUnprocessableEntity, "invalid_transformation", err.Error())
	default:
		response.InternalError(w, "Failed to create image variant")
	}
}

func (h *Handler) DeleteImageVariant(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	assetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		response.ValidationError(w, "Invalid asset ID", nil)
		return
	}
	name := chi.URLParam(r, "name")
	deleted, err := services.NewImageVariantService(h.db, webhookEventContext(r)).RequestDeletion(
		r.Context(), site, assetID, name, GetStorageClient,
	)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(w, "Image variant")
		} else if services.ValidateVariantName(name) != nil {
			response.ValidationError(w, "Invalid variant name", nil)
		} else {
			response.InternalError(w, "Failed to delete image variant")
		}
		return
	}
	middleware.InvalidateSiteResponseCache(site.ID)
	if !deleted {
		response.JSON(w, http.StatusAccepted, map[string]string{"status": "pending"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
