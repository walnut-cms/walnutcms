package admin

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/security/clientip"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

type SiteResponse struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Domain          string `json:"domain"`
	Description     string `json:"description,omitempty"`
	LogoURL         string `json:"logo_url,omitempty"`
	StorageProvider string `json:"storage_provider"`
	IsActive        bool   `json:"is_active"`
	// AIAvailable reflects the global AI plugin's runtime health. It is a
	// global capability flag folded into the sites bootstrap payload, so it
	// carries the same value on every row.
	AIAvailable bool      `json:"ai_available"`
	Role        string    `json:"role"`
	Permissions []string  `json:"permissions"`
	CreatedAt   time.Time `json:"created_at"`
}

type siteAccessRow struct {
	ID              string
	Name            string
	Domain          string
	Description     string
	LogoURL         string
	StorageProvider string
	IsActive        bool
	CreatedAt       time.Time
	EffectiveRole   string
}

type SiteDetailsResponse struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Domain            string  `json:"domain"`
	Description       string  `json:"description,omitempty"`
	LogoURL           string  `json:"logo_url,omitempty"`
	APIModeOverride   *string `json:"api_mode_override,omitempty"`
	EffectiveAPIMode  string  `json:"effective_api_mode"`
	APIAccessMode     string  `json:"api_access_mode"`
	StorageProvider   string  `json:"storage_provider"`
	R2Bucket          string  `json:"r2_bucket"`
	R2Endpoint        string  `json:"r2_endpoint"`
	R2PublicURL       string  `json:"r2_public_url"`
	S3Bucket          string  `json:"s3_bucket"`
	S3Region          string  `json:"s3_region"`
	S3Endpoint        string  `json:"s3_endpoint"`
	S3IsPrivate       bool    `json:"s3_is_private"`
	CloudFrontURL     string  `json:"cloudfront_url"`
	PublicAPIBaseURL  string  `json:"public_api_base_url"`
	PublicRESTBaseURL string  `json:"public_rest_base_url"`
	PublicGraphQLURL  string  `json:"public_graphql_url"`
	// PreviewURL is the frontend route that starts a preview session. Empty
	// turns preview off.
	PreviewURL string `json:"preview_url"`
	// AgentAccessEnabled and AgentPublishEnabled control AI apps connected
	// through the MCP server on this site.
	AgentAccessEnabled  bool      `json:"agent_access_enabled"`
	AgentPublishEnabled bool      `json:"agent_publish_enabled"`
	IsActive            bool      `json:"is_active"`
	CreatedAt           time.Time `json:"created_at"`
}

type CreateSiteRequest struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Domain          string  `json:"domain,omitempty"`
	Description     string  `json:"description,omitempty"`
	LogoURL         string  `json:"logo_url,omitempty"`
	APIModeOverride *string `json:"api_mode_override,omitempty"`
	APIAccessMode   string  `json:"api_access_mode,omitempty"`
	StorageProvider string  `json:"storage_provider"`
	// DefaultLocale and DefaultLocaleName set the site's first language.
	// Empty means en.
	DefaultLocale     string `json:"default_locale,omitempty"`
	DefaultLocaleName string `json:"default_locale_name,omitempty"`
	PreviewURL        string `json:"preview_url,omitempty"`

	R2Bucket    string `json:"r2_bucket"`
	R2AccessKey string `json:"r2_access_key"`
	R2SecretKey string `json:"r2_secret_key"`
	R2Endpoint  string `json:"r2_endpoint"`
	R2PublicURL string `json:"r2_public_url"`

	S3Bucket        string `json:"s3_bucket"`
	S3AccessKey     string `json:"s3_access_key"`
	S3SecretKey     string `json:"s3_secret_key"`
	S3Region        string `json:"s3_region"`
	S3Endpoint      string `json:"s3_endpoint"`
	S3IsPrivate     bool   `json:"s3_is_private"`
	CloudFrontURL   string `json:"cloudfront_url"`
	CloudFrontKeyID string `json:"cloudfront_key_id"`
}

type UpdateSiteRequest struct {
	Name            *string `json:"name,omitempty"`
	Domain          *string `json:"domain,omitempty"`
	Description     *string `json:"description,omitempty"`
	LogoURL         *string `json:"logo_url,omitempty"`
	APIModeOverride *string `json:"api_mode_override,omitempty"`
	APIAccessMode   *string `json:"api_access_mode,omitempty"`
	StorageProvider *string `json:"storage_provider,omitempty"`

	R2Bucket    *string `json:"r2_bucket,omitempty"`
	R2AccessKey *string `json:"r2_access_key,omitempty"`
	R2SecretKey *string `json:"r2_secret_key,omitempty"`
	R2Endpoint  *string `json:"r2_endpoint,omitempty"`
	R2PublicURL *string `json:"r2_public_url,omitempty"`

	S3Bucket        *string `json:"s3_bucket,omitempty"`
	S3AccessKey     *string `json:"s3_access_key,omitempty"`
	S3SecretKey     *string `json:"s3_secret_key,omitempty"`
	S3Region        *string `json:"s3_region,omitempty"`
	S3Endpoint      *string `json:"s3_endpoint,omitempty"`
	S3IsPrivate     *bool   `json:"s3_is_private,omitempty"`
	CloudFrontURL   *string `json:"cloudfront_url,omitempty"`
	CloudFrontKeyID *string `json:"cloudfront_key_id,omitempty"`

	AgentAccessEnabled  *bool `json:"agent_access_enabled,omitempty"`
	AgentPublishEnabled *bool `json:"agent_publish_enabled,omitempty"`

	PreviewURL *string `json:"preview_url,omitempty"`

	IsActive *bool `json:"is_active,omitempty"`
}

func siteAccessToResponse(site *siteAccessRow) SiteResponse {
	return SiteResponse{
		ID:              site.ID,
		Name:            site.Name,
		Domain:          site.Domain,
		Description:     site.Description,
		LogoURL:         site.LogoURL,
		StorageProvider: site.StorageProvider,
		IsActive:        site.IsActive,
		Role:            site.EffectiveRole,
		Permissions:     middleware.PermissionsForRole(site.EffectiveRole),
		CreatedAt:       site.CreatedAt,
	}
}

func siteToDetailsResponse(site *models.Site, publicAPIBaseURL string) SiteDetailsResponse {
	effectiveMode, err := services.ResolveSiteAPIMode(site.ID)
	if err != nil {
		effectiveMode = services.GetDefaultAPIMode()
	}
	return SiteDetailsResponse{
		ID:                  site.ID,
		Name:                site.Name,
		Domain:              site.Domain,
		Description:         site.Description,
		LogoURL:             site.LogoURL,
		APIModeOverride:     site.APIModeOverride,
		EffectiveAPIMode:    effectiveMode,
		APIAccessMode:       site.APIAccessMode,
		StorageProvider:     site.StorageProvider,
		R2Bucket:            site.R2Bucket,
		R2Endpoint:          site.R2Endpoint,
		R2PublicURL:         site.R2PublicURL,
		S3Bucket:            site.S3Bucket,
		S3Region:            site.S3Region,
		S3Endpoint:          site.S3Endpoint,
		S3IsPrivate:         site.S3IsPrivate,
		CloudFrontURL:       site.CloudFrontURL,
		PublicAPIBaseURL:    publicAPIBaseURL,
		PublicRESTBaseURL:   publicAPIBaseURL,
		PublicGraphQLURL:    publicAPIBaseURL + "/graphql",
		PreviewURL:          site.PreviewURL,
		AgentAccessEnabled:  site.AgentAccessEnabled,
		AgentPublishEnabled: site.AgentPublishEnabled,
		IsActive:            site.IsActive,
		CreatedAt:           site.CreatedAt,
	}
}

const invalidStorageProviderMessage = "Invalid storage provider. Use 'r2', 's3', or 'local'"

// checkLocalStorage reports why a site cannot use the local storage provider,
// or "" when it can. The reason is written for the client; the underlying
// filesystem error stays in the server log.
func checkLocalStorage(r *http.Request, siteID string) string {
	if !storage.LocalEnabled() {
		return "Local storage is not enabled on this server. Set LOCAL_STORAGE_DIR to a persistent directory and restart."
	}
	if err := storage.NewLocalClient(siteID).CheckWritable(); err != nil {
		if errors.Is(err, storage.ErrInvalidLocalPath) {
			return "This site ID cannot be used with local storage. Use letters, numbers, and hyphens."
		}
		slog.ErrorContext(r.Context(), "Local storage directory is not usable", "site_id", siteID, "error", err)
		return "The local storage directory on this server is not writable."
	}
	return ""
}

func normalizeSiteStorageURLs(site *models.Site) error {
	switch site.StorageProvider {
	case string(models.StorageProviderR2):
		normalized, err := storage.NormalizePublicURL(site.R2PublicURL)
		if err != nil {
			return fmt.Errorf("r2_public_url: %w", err)
		}
		site.R2PublicURL = normalized
	case string(models.StorageProviderS3):
		if strings.TrimSpace(site.CloudFrontURL) == "" {
			site.CloudFrontURL = ""
			return nil
		}
		normalized, err := storage.NormalizePublicURL(site.CloudFrontURL)
		if err != nil {
			return fmt.Errorf("cloudfront_url: %w", err)
		}
		site.CloudFrontURL = normalized
	}
	return nil
}

func (h *Handler) GetSites(w http.ResponseWriter, r *http.Request) {
	var sites []siteAccessRow
	query := h.db.Table("sites")

	user := middleware.GetUser(r.Context())
	if user != nil && user.Role != string(models.RoleSuperAdmin) {
		query = query.Select("sites.id, sites.name, sites.domain, sites.description, sites.logo_url, sites.storage_provider, sites.is_active, sites.created_at, user_sites.role AS effective_role").
			Joins("JOIN user_sites ON user_sites.site_id = sites.id").
			Where("user_sites.user_id = ?", user.ID)
	} else {
		role := ""
		if user != nil {
			role = user.Role
		}
		query = query.Select("sites.id, sites.name, sites.domain, sites.description, sites.logo_url, sites.storage_provider, sites.is_active, sites.created_at, ? AS effective_role", role)
	}

	if err := query.Order("sites.created_at DESC").Scan(&sites).Error; err != nil {
		response.InternalError(w, "Failed to fetch sites")
		return
	}

	// AI availability is a global plugin capability, computed once for the
	// whole payload rather than per site.
	aiAvailable := false
	if manager := plugins.Get(); manager != nil {
		aiAvailable = manager.IsAIConfigured()
	}

	siteResponses := make([]SiteResponse, len(sites))
	for i, site := range sites {
		siteResponses[i] = siteAccessToResponse(&site)
		siteResponses[i].AIAvailable = aiAvailable
	}

	response.JSON(w, http.StatusOK, siteResponses)
}

func (h *Handler) GetSite(w http.ResponseWriter, r *http.Request) {
	siteID := chi.URLParam(r, "id")

	var site models.Site
	if err := h.db.First(&site, "id = ?", siteID).Error; err != nil {
		response.NotFound(w, "Site")
		return
	}

	response.JSON(w, http.StatusOK, siteToDetailsResponse(&site, buildPublicAPIBaseURL(&site)))
}

func (h *Handler) CreateSite(w http.ResponseWriter, r *http.Request) {
	var req CreateSiteRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if req.ID == "" || req.Name == "" {
		response.ValidationError(w, "ID and name are required", nil)
		return
	}
	if models.IsReservedSiteID(req.ID) {
		response.ValidationError(w, "This site ID is used by the CMS itself. Choose another ID.", nil)
		return
	}

	provider := req.StorageProvider
	if provider == "" {
		provider = "r2"
	}

	switch provider {
	case "r2":
		if req.R2Bucket == "" || req.R2AccessKey == "" || req.R2SecretKey == "" || req.R2Endpoint == "" || req.R2PublicURL == "" {
			response.ValidationError(w, "R2 configuration is required", map[string]interface{}{
				"required": []string{"r2_bucket", "r2_access_key", "r2_secret_key", "r2_endpoint", "r2_public_url"},
			})
			return
		}
	case "s3":
		if req.S3Bucket == "" || req.S3AccessKey == "" || req.S3SecretKey == "" {
			response.ValidationError(w, "S3 configuration is required", map[string]interface{}{
				"required": []string{"s3_bucket", "s3_access_key", "s3_secret_key"},
			})
			return
		}
	case string(models.StorageProviderLocal):
		// Checked after the rest of the request is valid: the check creates
		// the site directory, which a rejected request must not leave behind.
	default:
		response.ValidationError(w, invalidStorageProviderMessage, nil)
		return
	}

	var existing models.Site
	if h.db.First(&existing, "id = ?", req.ID).Error == nil {
		response.Conflict(w, "Site with this ID already exists")
		return
	}

	var apiModeOverride *string
	if req.APIModeOverride != nil && strings.TrimSpace(*req.APIModeOverride) != "" {
		mode, err := services.NormalizeAPIMode(*req.APIModeOverride)
		if err != nil {
			response.ValidationError(w, err.Error(), nil)
			return
		}
		apiModeOverride = &mode
	}
	previewURL, err := services.NormalizePreviewURL(req.PreviewURL)
	if err != nil {
		response.ValidationError(w, err.Error(), nil)
		return
	}
	defaultLocale := strings.TrimSpace(req.DefaultLocale)
	if defaultLocale != "" && !models.LocaleCodePattern.MatchString(defaultLocale) {
		response.ValidationError(w, "default_locale must be a BCP 47 code such as en, fr or pt-BR", nil)
		return
	}

	site := models.Site{
		ID:              req.ID,
		Name:            req.Name,
		Domain:          req.Domain,
		Description:     req.Description,
		LogoURL:         req.LogoURL,
		APIModeOverride: apiModeOverride,
		APIAccessMode:   string(models.APIAccessPublic),
		StorageProvider: provider,
		R2Bucket:        req.R2Bucket,
		R2AccessKey:     req.R2AccessKey,
		R2SecretKey:     req.R2SecretKey,
		R2Endpoint:      req.R2Endpoint,
		R2PublicURL:     req.R2PublicURL,
		S3Bucket:        req.S3Bucket,
		S3AccessKey:     req.S3AccessKey,
		S3SecretKey:     req.S3SecretKey,
		S3Region:        req.S3Region,
		S3Endpoint:      req.S3Endpoint,
		S3IsPrivate:     req.S3IsPrivate,
		CloudFrontURL:   req.CloudFrontURL,
		CloudFrontKeyID: req.CloudFrontKeyID,
		PreviewURL:      previewURL,
		IsActive:        true,
	}
	if err := normalizeSiteStorageURLs(&site); err != nil {
		response.ValidationError(w, err.Error(), nil)
		return
	}
	if provider == string(models.StorageProviderLocal) {
		if message := checkLocalStorage(r, site.ID); message != "" {
			response.ValidationError(w, message, nil)
			return
		}
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&site).Error; err != nil {
			return fmt.Errorf("create site: %w", err)
		}
		if err := services.EnsureDefaultLocale(tx, site.ID, defaultLocale, req.DefaultLocaleName); err != nil {
			return fmt.Errorf("create site default locale: %w", err)
		}
		if err := services.NewContentService(tx).BootstrapSiteDefaults(site.ID); err != nil {
			return fmt.Errorf("bootstrap site content defaults: %w", err)
		}
		return nil
	}); err != nil {
		// The existence check above can race a concurrent create.
		if database.IsUniqueViolation(err) {
			response.Conflict(w, "Site with this ID already exists")
			return
		}
		response.ServiceError(w, r, err, "Failed to create site")
		return
	}

	response.JSON(w, http.StatusCreated, siteToDetailsResponse(&site, buildPublicAPIBaseURL(&site)))
}

func (h *Handler) UpdateSite(w http.ResponseWriter, r *http.Request) {
	siteID := chi.URLParam(r, "id")

	var site models.Site
	if err := h.db.First(&site, "id = ?", siteID).Error; err != nil {
		response.NotFound(w, "Site")
		return
	}

	var req UpdateSiteRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if req.Name != nil {
		site.Name = *req.Name
	}
	if req.Domain != nil {
		site.Domain = *req.Domain
	}
	if req.Description != nil {
		site.Description = *req.Description
	}
	if req.LogoURL != nil {
		site.LogoURL = *req.LogoURL
	}
	if req.APIModeOverride != nil {
		if strings.TrimSpace(*req.APIModeOverride) == "" {
			site.APIModeOverride = nil
		} else {
			mode, err := services.NormalizeAPIMode(*req.APIModeOverride)
			if err != nil {
				response.ValidationError(w, err.Error(), nil)
				return
			}
			site.APIModeOverride = &mode
		}
	}
	if req.APIAccessMode != nil {
		switch strings.TrimSpace(*req.APIAccessMode) {
		case string(models.APIAccessPublic), string(models.APIAccessKeyRequired):
			site.APIAccessMode = strings.TrimSpace(*req.APIAccessMode)
		default:
			response.ValidationError(w, "API access mode must be public or api_key_required", nil)
			return
		}
	}
	if req.StorageProvider != nil {
		switch *req.StorageProvider {
		case string(models.StorageProviderR2), string(models.StorageProviderS3):
		case string(models.StorageProviderLocal):
			// Only a switch to local storage is checked. The edit form resends
			// the current provider, and unrelated edits to a local site must
			// keep working while its directory is unavailable.
			if site.StorageProvider == *req.StorageProvider {
				break
			}
			if message := checkLocalStorage(r, site.ID); message != "" {
				response.ValidationError(w, message, nil)
				return
			}
		default:
			response.ValidationError(w, invalidStorageProviderMessage, nil)
			return
		}
		site.StorageProvider = *req.StorageProvider
	}
	if req.R2Bucket != nil {
		site.R2Bucket = *req.R2Bucket
	}
	if req.R2AccessKey != nil {
		site.R2AccessKey = *req.R2AccessKey
	}
	if req.R2SecretKey != nil {
		site.R2SecretKey = *req.R2SecretKey
	}
	if req.R2Endpoint != nil {
		site.R2Endpoint = *req.R2Endpoint
	}
	if req.R2PublicURL != nil {
		site.R2PublicURL = *req.R2PublicURL
	}
	if req.S3Bucket != nil {
		site.S3Bucket = *req.S3Bucket
	}
	if req.S3AccessKey != nil {
		site.S3AccessKey = *req.S3AccessKey
	}
	if req.S3SecretKey != nil {
		site.S3SecretKey = *req.S3SecretKey
	}
	if req.S3Region != nil {
		site.S3Region = *req.S3Region
	}
	if req.S3Endpoint != nil {
		site.S3Endpoint = *req.S3Endpoint
	}
	if req.S3IsPrivate != nil {
		site.S3IsPrivate = *req.S3IsPrivate
	}
	if req.CloudFrontURL != nil {
		site.CloudFrontURL = *req.CloudFrontURL
	}
	if req.CloudFrontKeyID != nil {
		site.CloudFrontKeyID = *req.CloudFrontKeyID
	}
	if req.IsActive != nil {
		site.IsActive = *req.IsActive
	}
	if req.AgentAccessEnabled != nil {
		site.AgentAccessEnabled = *req.AgentAccessEnabled
	}
	if req.AgentPublishEnabled != nil {
		site.AgentPublishEnabled = *req.AgentPublishEnabled
	}
	if req.PreviewURL != nil {
		previewURL, err := services.NormalizePreviewURL(*req.PreviewURL)
		if err != nil {
			response.ValidationError(w, err.Error(), nil)
			return
		}
		site.PreviewURL = previewURL
	}
	if err := normalizeSiteStorageURLs(&site); err != nil {
		response.ValidationError(w, err.Error(), nil)
		return
	}

	if err := h.db.Save(&site).Error; err != nil {
		response.InternalError(w, "Failed to update site")
		return
	}

	// Activation changes must drop cached public responses and any protocol
	// metadata consumers derived from the previous site state.
	middleware.InvalidatePublicSiteCache(site.ID)
	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusOK, siteToDetailsResponse(&site, buildPublicAPIBaseURL(&site)))
}

func (h *Handler) DeleteSite(w http.ResponseWriter, r *http.Request) {
	siteID := chi.URLParam(r, "id")
	user := middleware.GetUser(r.Context())
	audit := services.SiteDeletionAudit{
		IPAddress: clientip.FromRequest(r),
		UserAgent: r.UserAgent(),
	}
	if user != nil {
		audit.UserID = user.ID
	}

	err := services.DeleteSiteGuarded(siteID, audit)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(w, "Site")
			return
		}
		if blockers, ok := services.SiteNotEmptyBlockers(err); ok {
			response.ErrorWithDetails(
				w,
				http.StatusConflict,
				"site_not_empty",
				"This site contains data and cannot be deleted. Deactivate it instead or remove the blocking data.",
				map[string]interface{}{
					"blockers":         blockers.PositiveList(),
					"suggested_action": "deactivate_site",
				},
			)
			return
		}
		response.InternalError(w, "Failed to delete site")
		return
	}

	middleware.MarkMutationAuditRecorded(r.Context())
	middleware.InvalidatePublicSiteCache(siteID)
	middleware.InvalidateSiteResponseCache(siteID)
	services.InvalidateSiteLocaleCache(siteID)
	response.NoContent(w)
}

func (h *Handler) getSiteFromPath(r *http.Request) (*models.Site, error) {
	siteSlug := chi.URLParam(r, "site")
	var site models.Site
	if err := h.db.WithContext(r.Context()).First(&site, "id = ?", siteSlug).Error; err != nil {
		return nil, err
	}
	return &site, nil
}

func buildPublicAPIBaseURL(site *models.Site) string {
	return configuredAppOrigin() + "/api/v1/" + site.ID
}

func configuredAppOrigin() string {
	// Never trust Host / X-Forwarded-* for absolute public URLs. Use the
	// validated APP_URL from config only.
	cfg := services.GetConfig()
	if cfg != nil && cfg.AppURL != "" {
		return strings.TrimRight(cfg.AppURL, "/")
	}
	return ""
}

func GetStorageClient(site *models.Site) storage.Client {
	return storageClientFactory(site)
}
