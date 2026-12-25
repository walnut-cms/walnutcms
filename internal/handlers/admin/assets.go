package admin

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/mediaupload"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pagination"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

const multipartOverheadBytes int64 = 1 << 20

func (h *Handler) GetAssets(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	limit, offset := pagination.Parse(r.URL.Query(), 50, 1000)
	assets, total, err := services.ListAssets(h.db.WithContext(r.Context()), site.ID, services.AssetListFilter{
		Search:   r.URL.Query().Get("search"),
		FolderID: r.URL.Query().Get("folder_id"),
		Kind:     r.URL.Query().Get("type"),
		Limit:    limit,
		Offset:   offset,
	})
	if err != nil {
		response.InternalError(w, "Failed to fetch assets")
		return
	}

	response.Paginated(w, services.PresentAssets(assets), total, limit, offset)
}

func (h *Handler) GetAsset(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	assetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		response.Error(w, http.StatusBadRequest, "validation_error", "Invalid asset ID")
		return
	}

	var asset models.Asset
	if err := services.AdminAssetVariants(h.db.WithContext(r.Context())).First(&asset, "id = ? AND site_id = ? AND deletion_pending = FALSE", assetID, site.ID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			response.NotFound(w, "Asset")
			return
		}
		response.Error(w, http.StatusInternalServerError, "server_error", "Failed to fetch asset")
		return
	}

	response.JSON(w, http.StatusOK, services.PresentAsset(asset))
}

// GetAssetStats returns aggregate counts for the media library header and
// sidebar: total assets, total storage bytes, counts by broad media kind, and
// per-folder direct counts (folder_id null = assets at the top level).
func (h *Handler) GetAssetStats(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	totals, err := services.SiteAssetStorageTotals(h.db.WithContext(r.Context()), site.ID)
	if err != nil {
		response.InternalError(w, "Failed to compute asset stats")
		return
	}
	db := h.db.WithContext(r.Context()).Model(&models.Asset{}).Where("site_id = ? AND deletion_pending = FALSE", site.ID)

	var folderCounts []struct {
		FolderID *uuid.UUID `json:"folder_id"`
		Count    int64      `json:"count"`
	}
	if err := db.Session(&gorm.Session{}).
		Select("folder_id, COUNT(*) AS count").
		Group("folder_id").
		Scan(&folderCounts).Error; err != nil {
		response.InternalError(w, "Failed to compute asset stats")
		return
	}

	response.JSON(w, http.StatusOK, map[string]interface{}{
		"total":       totals.Total,
		"total_bytes": totals.TotalBytes,
		"types": map[string]int64{
			"image":    totals.Images,
			"document": totals.Total - totals.Images,
		},
		"folders": folderCounts,
	})
}

func (h *Handler) UploadAsset(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	maxUploadBytes := services.GetSettings().GetMaxUploadSizeBytes()

	// Cap the request body so an oversized upload cannot exhaust memory/disk.
	// The dashboard also sends its browser-rendered thumbnail in the same form.
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+services.MaxClientThumbnailBytes+multipartOverheadBytes)
	if err := r.ParseMultipartForm(mediaupload.MultipartMemoryBytes); err != nil {
		response.Error(w, http.StatusRequestEntityTooLarge, "request_failed", "File exceeds the maximum allowed size")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()

	file, header, err := r.FormFile("file")
	if err != nil {
		response.BadRequest(w, "file is required")
		return
	}
	defer file.Close()

	if header.Size > maxUploadBytes {
		response.Error(w, http.StatusRequestEntityTooLarge, "request_failed", "File exceeds the maximum allowed size")
		return
	}

	// Determine the MIME type from the file contents rather than trusting the
	// client-supplied Content-Type, and reject anything not on the allowlist.
	prepared, err := services.PrepareAssetIngestion(r.Context(), file, maxUploadBytes)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrAssetTooLarge):
			response.Error(w, http.StatusRequestEntityTooLarge, "request_failed", "File exceeds the maximum allowed size")
		case errors.Is(err, services.ErrUnsupportedAsset):
			response.Error(w, http.StatusUnsupportedMediaType, "request_failed", "Unsupported file type")
		case errors.Is(err, services.ErrInvalidImage):
			response.Error(w, http.StatusUnprocessableEntity, "invalid_image", "Uploaded image is invalid")
		default:
			response.BadRequest(w, "Failed to read uploaded file")
		}
		return
	}

	var folderID *uuid.UUID
	if raw := strings.TrimSpace(r.FormValue("folder_id")); raw != "" {
		if fid, err := uuid.Parse(raw); err == nil {
			folderID = &fid
		}
	}

	user := middleware.GetUser(r.Context())
	uploadedBy := "unknown"
	var uploaderID *string
	if user != nil {
		uploaderID = &user.ID
		if user.Email != "" {
			uploadedBy = user.Email
		} else {
			uploadedBy = user.ID
		}
	}

	storageClient := GetStorageClient(site)
	asset, err := services.StoreAsset(r.Context(), h.db, services.StoreAssetInput{
		Site:       site,
		Storage:    storageClient,
		Prepared:   prepared,
		Filename:   header.Filename,
		AltText:    r.FormValue("alt_text"),
		FolderID:   folderID,
		UploadedBy: uploadedBy,
		UploaderID: uploaderID,
		Events:     webhookEventContext(r),
		// A browser-rendered thumbnail is optional. If it is missing or does
		// not match the planned size, the server fallback renders it.
		Thumbnail: func(asset models.Asset) *models.AssetVariant {
			return stageUploadedThumbnail(r, asset, prepared, storageClient)
		},
	})
	if err != nil {
		if errors.Is(err, services.ErrAssetUpload) {
			response.InternalError(w, "Failed to upload file")
			return
		}
		if errors.Is(err, services.ErrAssetUnreadable) {
			response.BadRequest(w, "Failed to read uploaded file")
			return
		}
		response.InternalError(w, "Failed to save asset")
		return
	}

	middleware.AddMutationAuditValues(r.Context(), map[string]interface{}{"name": asset.Filename})
	middleware.InvalidateSiteResponseCache(site.ID)
	h.respondWithAsset(w, r, http.StatusCreated, *asset)
}

func stageUploadedThumbnail(r *http.Request, asset models.Asset, prepared *services.PreparedAssetIngestion, client storage.Client) *models.AssetVariant {
	if !prepared.IsImage() {
		return nil
	}
	file, header, err := r.FormFile("thumbnail")
	if err != nil {
		return nil
	}
	defer file.Close()
	if header.Size > services.MaxClientThumbnailBytes {
		return nil
	}
	thumbnail, err := services.StageClientThumbnail(r.Context(), asset, file, client)
	if err != nil {
		slog.Warn("Browser thumbnail rejected; using server fallback", "asset_id", asset.ID, "error", err)
		return nil
	}
	return thumbnail
}

// respondWithAsset presents a just-written asset with its ready variants.
// Variants are presentation-only, so a failed reload still returns the asset.
func (h *Handler) respondWithAsset(w http.ResponseWriter, r *http.Request, status int, asset models.Asset) {
	_ = services.AdminAssetVariants(h.db.WithContext(r.Context())).First(&asset, "id = ?", asset.ID).Error
	response.JSON(w, status, services.PresentAsset(asset))
}

func (h *Handler) DeleteAsset(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	id := chi.URLParam(r, "id")
	assetID, err := uuid.Parse(id)
	if err != nil {
		response.BadRequest(w, "Invalid asset ID")
		return
	}

	result, err := h.assetDeletionService(r).RequestDeletion(r.Context(), site, []uuid.UUID{assetID})
	if err != nil {
		writeAssetDeletionError(w, err, "Failed to schedule asset deletion")
		return
	}
	if result.Found == 0 {
		response.NotFound(w, "Asset")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	if len(result.Pending) > 0 {
		response.JSON(w, http.StatusAccepted, map[string]interface{}{
			"status":  "pending",
			"message": "Asset deletion was queued and will be retried automatically",
		})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) UpdateAsset(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	id := chi.URLParam(r, "id")
	assetID, err := uuid.Parse(id)
	if err != nil {
		response.BadRequest(w, "Invalid asset ID")
		return
	}

	var asset models.Asset
	if err := h.db.WithContext(r.Context()).First(&asset, "id = ? AND site_id = ? AND deletion_pending = FALSE", assetID, site.ID).Error; err != nil {
		response.NotFound(w, "Asset")
		return
	}

	var req struct {
		AltText string `json:"alt_text"`
		Caption string `json:"caption"`
	}
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	updated, err := services.NewAssetService(h.db.WithContext(r.Context()), webhookEventContext(r)).
		UpdateMetadata(site.ID, assetID, req.AltText, req.Caption)
	if err != nil {
		response.InternalError(w, "Failed to update asset")
		return
	}
	asset = *updated

	middleware.InvalidateSiteResponseCache(site.ID)
	h.respondWithAsset(w, r, http.StatusOK, asset)
}

// MoveAsset relocates an asset to a folder (or to the root when folder_id is
// null/empty). A dedicated endpoint keeps folder moves distinct from alt/caption
// edits so neither can accidentally clobber the other.
func (h *Handler) MoveAsset(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	assetID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		response.BadRequest(w, "Invalid asset ID")
		return
	}

	var asset models.Asset
	if err := h.db.WithContext(r.Context()).First(&asset, "id = ? AND site_id = ? AND deletion_pending = FALSE", assetID, site.ID).Error; err != nil {
		response.NotFound(w, "Asset")
		return
	}

	var req struct {
		FolderID *string `json:"folder_id"`
	}
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	folderID, ok := h.destinationFolder(w, r, site.ID, req.FolderID)
	if !ok {
		return
	}

	moved, err := services.NewAssetService(h.db.WithContext(r.Context()), webhookEventContext(r)).Move(site.ID, assetID, folderID)
	if err != nil {
		response.InternalError(w, "Failed to move asset")
		return
	}
	asset = *moved

	middleware.InvalidateSiteResponseCache(site.ID)
	h.respondWithAsset(w, r, http.StatusOK, asset)
}

// destinationFolder resolves the folder a move names; nil is the root. It
// writes the error response itself and reports false when there is none.
func (h *Handler) destinationFolder(w http.ResponseWriter, r *http.Request, siteID string, requested *string) (*uuid.UUID, bool) {
	if requested == nil || strings.TrimSpace(*requested) == "" {
		return nil, true
	}
	id, err := uuid.Parse(strings.TrimSpace(*requested))
	if err != nil {
		response.BadRequest(w, "Invalid folder ID")
		return nil, false
	}
	var folder models.AssetFolder
	if err := h.db.WithContext(r.Context()).First(&folder, "id = ? AND site_id = ?", id, siteID).Error; err != nil {
		response.NotFound(w, "Folder")
		return nil, false
	}
	return &id, true
}

type BulkAssetsRequest struct {
	IDs []string `json:"ids"`
}

// assetIDs parses the request's IDs, ignoring invalid ones. It writes the
// error response itself and reports false when none is valid.
func (req BulkAssetsRequest) assetIDs(w http.ResponseWriter) ([]uuid.UUID, bool) {
	if len(req.IDs) == 0 {
		response.BadRequest(w, "No asset IDs provided")
		return nil, false
	}
	ids := make([]uuid.UUID, 0, len(req.IDs))
	for _, id := range req.IDs {
		if parsed, err := uuid.Parse(id); err == nil {
			ids = append(ids, parsed)
		}
	}
	if len(ids) == 0 {
		response.BadRequest(w, "No valid asset IDs provided")
		return nil, false
	}
	return ids, true
}

func (h *Handler) BulkMoveAssets(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	var req struct {
		BulkAssetsRequest
		FolderID *string `json:"folder_id"`
	}
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	ids, ok := req.assetIDs(w)
	if !ok {
		return
	}
	folderID, ok := h.destinationFolder(w, r, site.ID, req.FolderID)
	if !ok {
		return
	}
	moved, err := services.NewAssetService(h.db.WithContext(r.Context()), webhookEventContext(r)).MoveMany(site.ID, ids, folderID)
	if err != nil {
		response.InternalError(w, "Failed to move assets")
		return
	}
	if len(moved) == 0 {
		response.Error(w, http.StatusNotFound, "not_found", "No assets found")
		return
	}
	middleware.AddMutationAuditValues(r.Context(), map[string]interface{}{"entity_ids": moved, "folder_id": folderID})
	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusOK, map[string]int{"moved": len(moved)})
}

func (h *Handler) BulkDeleteAssets(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var req BulkAssetsRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	uuids, ok := req.assetIDs(w)
	if !ok {
		return
	}

	result, err := h.assetDeletionService(r).RequestDeletion(r.Context(), site, uuids)
	if err != nil {
		writeAssetDeletionError(w, err, "Failed to schedule asset deletions")
		return
	}
	if result.Found == 0 {
		response.Error(w, http.StatusNotFound, "not_found", "No assets found")
		return
	}

	middleware.AddMutationAuditValues(r.Context(), map[string]interface{}{
		"entity_ids": slices.Concat(result.Deleted, result.Pending),
	})
	middleware.InvalidateSiteResponseCache(site.ID)
	status := http.StatusOK
	if len(result.Pending) > 0 {
		status = http.StatusAccepted
	}
	response.JSON(w, status, map[string]int{
		"deleted": len(result.Deleted),
		"pending": len(result.Pending),
	})
}
