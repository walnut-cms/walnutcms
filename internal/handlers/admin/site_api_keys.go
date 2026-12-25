package admin

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
)

type APIKeyResponse struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	KeyPrefix  string     `json:"key_prefix"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	IsActive   bool       `json:"is_active"`
}

type APIKeyWithSecret struct {
	APIKeyResponse
	Key string `json:"key"`
}

type CreateAPIKeyRequest struct {
	Name      string     `json:"name"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

func apiKeyToResponse(key *models.SiteAPIKey) APIKeyResponse {
	return APIKeyResponse{
		ID:         key.ID,
		Name:       key.Name,
		KeyPrefix:  key.KeyPrefix,
		ExpiresAt:  key.ExpiresAt,
		RevokedAt:  key.RevokedAt,
		LastUsedAt: key.LastUsedAt,
		CreatedAt:  key.CreatedAt,
		IsActive:   key.IsActive(),
	}
}

func (h *Handler) GetAPIKeys(w http.ResponseWriter, r *http.Request) {
	siteID := chi.URLParam(r, "id")

	var keys []models.SiteAPIKey
	if err := h.db.Where("site_id = ?", siteID).Order("created_at DESC").Find(&keys).Error; err != nil {
		response.InternalError(w, "Failed to fetch API keys")
		return
	}

	result := make([]APIKeyResponse, len(keys))
	for i, key := range keys {
		result[i] = apiKeyToResponse(&key)
	}

	response.JSON(w, http.StatusOK, result)
}

func (h *Handler) CreateAPIKey(w http.ResponseWriter, r *http.Request) {
	siteID := chi.URLParam(r, "id")

	var site models.Site
	if err := h.db.First(&site, "id = ?", siteID).Error; err != nil {
		response.NotFound(w, "Site")
		return
	}

	var req CreateAPIKeyRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if req.Name == "" {
		response.ValidationError(w, "Name is required", nil)
		return
	}

	if req.ExpiresAt != nil && req.ExpiresAt.Before(time.Now()) {
		response.ValidationError(w, "Expiration date must be in the future", nil)
		return
	}

	fullKey, keyPrefix, keyHash, err := models.GenerateAPIKey()
	if err != nil {
		response.InternalError(w, "Failed to generate API key")
		return
	}

	user := middleware.GetUser(r.Context())
	var createdBy *string
	if user != nil {
		createdBy = &user.ID
	}

	apiKey := models.SiteAPIKey{
		SiteID:    siteID,
		Name:      req.Name,
		KeyPrefix: keyPrefix,
		KeyHash:   keyHash,
		ExpiresAt: req.ExpiresAt,
		CreatedBy: createdBy,
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&apiKey).Error; err != nil {
			return err
		}
		return tx.Model(&models.Site{}).
			Where("id = ?", siteID).
			Update("api_access_mode", string(models.APIAccessKeyRequired)).Error
	}); err != nil {
		response.InternalError(w, "Failed to create API key")
		return
	}
	middleware.InvalidatePublicSiteCache(siteID)
	middleware.InvalidateSiteResponseCache(siteID)

	auditLog(r, models.AuditActionCreate, "site_api_key", apiKey.ID, siteID, nil, map[string]interface{}{
		"name":       apiKey.Name,
		"key_prefix": apiKey.KeyPrefix,
	})

	result := APIKeyWithSecret{
		APIKeyResponse: apiKeyToResponse(&apiKey),
		Key:            fullKey,
	}

	response.JSON(w, http.StatusCreated, result)
}

func (h *Handler) RevokeAPIKey(w http.ResponseWriter, r *http.Request) {
	siteID := chi.URLParam(r, "id")
	keyID := chi.URLParam(r, "keyId")

	var apiKey models.SiteAPIKey
	if err := h.db.Where("id = ? AND site_id = ?", keyID, siteID).First(&apiKey).Error; err != nil {
		response.NotFound(w, "API key")
		return
	}

	if apiKey.IsRevoked() {
		response.BadRequest(w, "API key is already revoked")
		return
	}

	now := time.Now()
	apiKey.RevokedAt = &now

	if err := h.db.Save(&apiKey).Error; err != nil {
		response.InternalError(w, "Failed to revoke API key")
		return
	}

	auditLog(r, models.AuditActionUpdate, "site_api_key", apiKey.ID, siteID,
		map[string]interface{}{"revoked_at": nil},
		map[string]interface{}{"revoked_at": now},
	)
	response.JSON(w, http.StatusOK, apiKeyToResponse(&apiKey))
}

func (h *Handler) DeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	siteID := chi.URLParam(r, "id")
	keyID := chi.URLParam(r, "keyId")

	var apiKey models.SiteAPIKey
	if err := h.db.Where("id = ? AND site_id = ?", keyID, siteID).First(&apiKey).Error; err != nil {
		response.NotFound(w, "API key")
		return
	}

	result := h.db.Delete(&apiKey)
	if result.Error != nil {
		response.InternalError(w, "Failed to delete API key")
		return
	}

	auditLog(r, models.AuditActionDelete, "site_api_key", apiKey.ID, siteID,
		map[string]interface{}{"name": apiKey.Name, "key_prefix": apiKey.KeyPrefix},
		nil,
	)
	response.NoContent(w)
}
