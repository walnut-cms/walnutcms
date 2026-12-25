package admin

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// ListFolders returns every folder for the site as a flat list ordered by name.
// The client assembles the tree from parent_id.
func (h *Handler) ListFolders(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var folders []models.AssetFolder
	if err := h.db.
		Where("site_id = ?", site.ID).
		Order("name ASC").
		Find(&folders).Error; err != nil {
		response.InternalError(w, "Failed to fetch folders")
		return
	}

	response.JSON(w, http.StatusOK, folders)
}

type folderRequest struct {
	Name     string  `json:"name"`
	ParentID *string `json:"parent_id"`
}

// resolveParent validates that an optional parent folder id belongs to the site
// and returns the parsed UUID. A nil/empty parent means a root folder.
func (h *Handler) resolveParent(siteID string, raw *string) (*uuid.UUID, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	parentID, err := uuid.Parse(strings.TrimSpace(*raw))
	if err != nil {
		return nil, gorm.ErrRecordNotFound
	}
	var parent models.AssetFolder
	if err := h.db.First(&parent, "id = ? AND site_id = ?", parentID, siteID).Error; err != nil {
		return nil, err
	}
	return &parentID, nil
}

func (h *Handler) CreateFolder(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var req folderRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		response.Error(w, http.StatusBadRequest, "invalid_request", "Folder name is required")
		return
	}

	parentID, err := h.resolveParent(site.ID, req.ParentID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.Error(w, http.StatusBadRequest, "invalid_parent", "Parent folder not found")
		} else {
			response.InternalError(w, "Failed to resolve parent folder")
		}
		return
	}

	folder := models.AssetFolder{
		SiteID:   site.ID,
		Name:     req.Name,
		ParentID: parentID,
	}
	if err := h.db.Create(&folder).Error; err != nil {
		response.InternalError(w, "Failed to create folder")
		return
	}

	auditLog(r, models.AuditActionCreate, "asset_folder", folder.ID.String(), site.ID, nil, map[string]interface{}{"name": folder.Name})
	response.JSON(w, http.StatusCreated, folder)
}

func (h *Handler) RenameFolder(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		response.Error(w, http.StatusBadRequest, "invalid_request", "Invalid folder ID")
		return
	}

	var folder models.AssetFolder
	if err := h.db.First(&folder, "id = ? AND site_id = ?", id, site.ID).Error; err != nil {
		response.NotFound(w, "Folder")
		return
	}

	var req folderRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		response.Error(w, http.StatusBadRequest, "invalid_request", "Folder name is required")
		return
	}

	folder.Name = req.Name
	if err := h.db.Save(&folder).Error; err != nil {
		response.InternalError(w, "Failed to update folder")
		return
	}

	auditLog(r, models.AuditActionUpdate, "asset_folder", folder.ID.String(), site.ID, nil, map[string]interface{}{"name": folder.Name})
	response.JSON(w, http.StatusOK, folder)
}

// DeleteFolder removes a folder and reparents its contents up one level: direct
// child folders adopt the deleted folder's parent, and assets in the folder move
// to that parent (or the root when the deleted folder was top-level). This is
// done in a transaction so nothing is orphaned or lost.
func (h *Handler) DeleteFolder(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		response.Error(w, http.StatusBadRequest, "invalid_request", "Invalid folder ID")
		return
	}

	var folder models.AssetFolder
	if err := h.db.First(&folder, "id = ? AND site_id = ?", id, site.ID).Error; err != nil {
		response.NotFound(w, "Folder")
		return
	}

	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.AssetFolder{}).
			Where("parent_id = ? AND site_id = ?", folder.ID, site.ID).
			Update("parent_id", folder.ParentID).Error; err != nil {
			return err
		}
		// Move assets in this folder to the parent (NULL = root) and record each
		// move in the same transaction.
		if err := services.NewAssetService(h.db, webhookEventContext(r)).
			ReparentFolderAssets(tx, site.ID, folder.ID, folder.ParentID); err != nil {
			return err
		}
		return tx.Delete(&folder).Error
	})
	if err != nil {
		response.InternalError(w, "Failed to delete folder")
		return
	}

	auditLog(r, models.AuditActionDelete, "asset_folder", folder.ID.String(), site.ID, map[string]interface{}{"name": folder.Name}, nil)
	w.WriteHeader(http.StatusNoContent)
}
