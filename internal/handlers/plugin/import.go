// Package plugin exposes the /api/plugin/v1 surface used by sidecar plugins
// (e.g. migration tools). Authentication is a cmsp_ machine token, validated
// by middleware.PluginTokenAuth.
package plugin

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/handlers/admin"
	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/mediaupload"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
)

const (
	maxTermsPerBatch   = 500
	maxEntriesPerBatch = 100
)

func (h *Handler) getSiteFromPath(r *http.Request) (*models.Site, error) {
	info := middleware.GetPluginToken(r.Context())
	if info == nil {
		return nil, errors.New("missing plugin token")
	}
	var site models.Site
	if err := h.db.First(&site, "id = ?", info.SiteID).Error; err != nil {
		return nil, err
	}
	return &site, nil
}

type importTermsRequest struct {
	Source   string                     `json:"source"`
	Taxonomy string                     `json:"taxonomy"`
	Terms    []services.ImportTermInput `json:"terms"`
}

func (h *Handler) ImportTerms(w http.ResponseWriter, r *http.Request) {
	info := middleware.GetPluginToken(r.Context())

	var req importTermsRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Source) == "" || strings.TrimSpace(req.Taxonomy) == "" {
		response.BadRequest(w, "source and taxonomy are required")
		return
	}
	if len(req.Terms) == 0 {
		response.BadRequest(w, "terms is empty")
		return
	}
	if len(req.Terms) > maxTermsPerBatch {
		response.BadRequest(w, fmt.Sprintf("too many terms in one batch (max %d)", maxTermsPerBatch))
		return
	}

	results, err := services.NewImportService(h.db).
		UpsertTerms(info.SiteID, req.Source, req.Taxonomy, req.Terms)
	if err != nil {
		response.ServiceError(w, r, err, "Failed to import terms")
		return
	}

	middleware.InvalidateSiteResponseCache(info.SiteID)
	response.JSON(w, http.StatusOK, map[string]interface{}{"results": results})
}

type importEntriesRequest struct {
	Source  string                      `json:"source"`
	TypeKey string                      `json:"type_key"`
	Entries []services.ImportEntryInput `json:"entries"`
}

func (h *Handler) ImportEntries(w http.ResponseWriter, r *http.Request) {
	info := middleware.GetPluginToken(r.Context())

	var req importEntriesRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Source) == "" {
		response.BadRequest(w, "source is required")
		return
	}
	if strings.TrimSpace(req.TypeKey) == "" {
		req.TypeKey = "article"
	}
	if len(req.Entries) == 0 {
		response.BadRequest(w, "entries is empty")
		return
	}
	if len(req.Entries) > maxEntriesPerBatch {
		response.BadRequest(w, fmt.Sprintf("too many entries in one batch (max %d)", maxEntriesPerBatch))
		return
	}
	if info.CreatedBy == "" {
		response.Forbidden(w, "Token has no associated admin user; rotate the token")
		return
	}

	results, err := services.NewImportService(h.db).
		UpsertEntries(info.SiteID, req.TypeKey, req.Source, info.CreatedBy, req.Entries)
	if err != nil {
		response.ServiceError(w, r, err, "Failed to import entries")
		return
	}

	middleware.InvalidateSiteResponseCache(info.SiteID)
	response.JSON(w, http.StatusOK, map[string]interface{}{"results": results})
}

// ImportAsset handles POST /api/plugin/v1/{site}/import/assets (multipart).
// Fields: source, external_id, checksum, alt_text, filename; file part "file".
// A matching (external_id, checksum) ref short-circuits without re-uploading.
func (h *Handler) ImportAsset(w http.ResponseWriter, r *http.Request) {
	info := middleware.GetPluginToken(r.Context())

	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	maxUploadBytes := services.GetSettings().GetMaxUploadSizeBytes()
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(mediaupload.MultipartMemoryBytes); err != nil {
		response.Error(w, http.StatusRequestEntityTooLarge, "too_large", "File exceeds the maximum allowed size")
		return
	}

	source := strings.TrimSpace(r.FormValue("source"))
	externalID := strings.TrimSpace(r.FormValue("external_id"))
	checksum := strings.TrimSpace(r.FormValue("checksum"))
	if source == "" || externalID == "" {
		response.BadRequest(w, "source and external_id are required")
		return
	}

	importService := services.NewImportService(h.db)

	if checksum != "" {
		internalID, storedChecksum, err := importService.LookupImportRef(site.ID, source, models.ImportRefKindAsset, externalID)
		if err != nil {
			response.InternalError(w, "Failed to check import ledger")
			return
		}
		if internalID != "" && storedChecksum == checksum {
			var asset models.Asset
			if err := h.db.First(&asset, "id = ? AND site_id = ? AND deletion_pending = FALSE", internalID, site.ID).Error; err == nil {
				response.JSON(w, http.StatusOK, map[string]interface{}{
					"asset_id": asset.ID.String(),
					"url":      asset.URL,
					"action":   services.ImportActionUnchanged,
				})
				return
			}
			// Asset deleted since: fall through and re-upload.
		}
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		response.BadRequest(w, "file is required")
		return
	}
	defer file.Close()

	if header.Size > maxUploadBytes {
		response.Error(w, http.StatusRequestEntityTooLarge, "too_large", "File exceeds the maximum allowed size")
		return
	}

	prepared, err := services.PrepareAssetIngestion(r.Context(), file, maxUploadBytes)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrAssetTooLarge):
			response.Error(w, http.StatusRequestEntityTooLarge, "too_large", "File exceeds the maximum allowed size")
		case errors.Is(err, services.ErrUnsupportedAsset):
			response.Error(w, http.StatusUnsupportedMediaType, "unsupported_type", "Unsupported file type")
		case errors.Is(err, services.ErrInvalidImage):
			response.Error(w, http.StatusUnprocessableEntity, "invalid_image", "Uploaded image is invalid")
		default:
			response.BadRequest(w, "Failed to read uploaded file")
		}
		return
	}

	filename := strings.TrimSpace(r.FormValue("filename"))
	if filename == "" {
		filename = header.Filename
	}

	var uploaderID *string
	if info.CreatedBy != "" {
		uploaderID = &info.CreatedBy
	}
	// No browser is involved, so the thumbnail is queued for the server
	// fallback renderer on the elected worker.
	asset, err := services.StoreAsset(r.Context(), h.db, services.StoreAssetInput{
		Site:       site,
		Storage:    admin.GetStorageClient(site),
		Prepared:   prepared,
		Filename:   filename,
		AltText:    r.FormValue("alt_text"),
		UploadedBy: "plugin:" + info.PluginID,
		UploaderID: uploaderID,
		Events:     webhooksvc.EventContext{Suppress: true},
		AfterCreate: func(tx *gorm.DB, asset models.Asset) error {
			return services.NewImportService(tx).RecordImportRef(site.ID, source, models.ImportRefKindAsset, externalID, asset.ID.String(), checksum)
		},
	})
	if err != nil {
		switch {
		case errors.Is(err, services.ErrAssetUpload):
			response.InternalError(w, "Failed to upload file")
		case errors.Is(err, services.ErrAssetUnreadable):
			response.BadRequest(w, "Failed to read uploaded file")
		default:
			response.InternalError(w, "Failed to save imported asset")
		}
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusCreated, map[string]interface{}{
		"asset_id": asset.ID.String(),
		"url":      asset.URL,
		"action":   services.ImportActionCreated,
	})
}

// ListImportRefs handles GET /api/plugin/v1/{site}/import/refs — the
// server-side ledger dump a sidecar uses to reconcile lost local state.
func (h *Handler) ListImportRefs(w http.ResponseWriter, r *http.Request) {
	info := middleware.GetPluginToken(r.Context())

	source := strings.TrimSpace(r.URL.Query().Get("source"))
	if source == "" {
		response.BadRequest(w, "source is required")
		return
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	cursor := r.URL.Query().Get("cursor")
	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}

	page, err := services.NewImportService(h.db).
		ListImportRefs(info.SiteID, source, kind, cursor, limit)
	if err != nil {
		response.InternalError(w, "Failed to list import refs")
		return
	}

	response.JSON(w, http.StatusOK, page)
}

func (h *Handler) GetLimits(w http.ResponseWriter, r *http.Request) {
	if _, err := h.getSiteFromPath(r); err != nil {
		response.NotFound(w, "Site")
		return
	}
	response.JSON(w, http.StatusOK, map[string]interface{}{
		"asset_upload_max_bytes": services.GetSettings().GetMaxUploadSizeBytes(),
	})
}
