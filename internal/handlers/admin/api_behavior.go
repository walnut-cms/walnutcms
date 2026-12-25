package admin

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

type updateAPIBehaviorRequest struct {
	DefaultMode string `json:"default_mode"`
}

type updateSiteAPIBehaviorRequest struct {
	APIModeOverride *string `json:"api_mode_override"`
}

func (h *Handler) GetAPIBehavior(w http.ResponseWriter, r *http.Request) {
	response.JSON(w, http.StatusOK, services.APIBehavior{
		DefaultMode: services.GetDefaultAPIMode(),
	})
}

func (h *Handler) UpdateAPIBehavior(w http.ResponseWriter, r *http.Request) {
	var req updateAPIBehaviorRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if err := services.SetDefaultAPIMode(req.DefaultMode, currentUserID(r)); err != nil {
		response.ServiceError(w, r, err, "Failed to update API behavior")
		return
	}

	if cache := middleware.GetCache(); cache != nil {
		cache.Flush()
	}

	response.JSON(w, http.StatusOK, services.APIBehavior{
		DefaultMode: services.GetDefaultAPIMode(),
	})
}

func (h *Handler) GetSiteAPIBehavior(w http.ResponseWriter, r *http.Request) {
	siteID := chi.URLParam(r, "id")
	var site models.Site
	if err := h.db.First(&site, "id = ?", siteID).Error; err != nil {
		response.NotFound(w, "Site")
		return
	}

	response.JSON(w, http.StatusOK, siteAPIBehaviorResponse(r, &site))
}

func (h *Handler) UpdateSiteAPIBehavior(w http.ResponseWriter, r *http.Request) {
	siteID := chi.URLParam(r, "id")
	var req updateSiteAPIBehaviorRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	site, err := services.SetSiteAPIModeOverride(siteID, req.APIModeOverride)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(w, "Site")
			return
		}
		response.ServiceError(w, r, err, "Failed to update site API behavior")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	middleware.InvalidatePublicSiteCache(site.ID)

	response.JSON(w, http.StatusOK, siteAPIBehaviorResponse(r, site))
}

func (h *Handler) ListAPICachePolicies(w http.ResponseWriter, r *http.Request) {
	var siteID *string
	if raw := strings.TrimSpace(r.URL.Query().Get("site_id")); raw != "" {
		siteID = &raw
	}

	policies, err := services.ListAPICachePolicies(siteID)
	if err != nil {
		response.InternalError(w, "Failed to fetch API cache policies")
		return
	}
	response.JSON(w, http.StatusOK, policies)
}

func (h *Handler) CreateAPICachePolicy(w http.ResponseWriter, r *http.Request) {
	var input services.APICachePolicyInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}

	policy, err := services.CreateAPICachePolicy(input, currentUserID(r))
	if err != nil {
		response.ServiceError(w, r, err, "Failed to create API cache policy")
		return
	}

	flushCacheForPolicy(policy)
	response.JSON(w, http.StatusCreated, policy)
}

func (h *Handler) UpdateAPICachePolicy(w http.ResponseWriter, r *http.Request) {
	var input services.APICachePolicyInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}

	policyID := chi.URLParam(r, "id")
	previousPolicy, err := services.GetAPICachePolicy(policyID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(w, "API cache policy")
			return
		}
		response.InternalError(w, "Failed to fetch API cache policy")
		return
	}

	policy, err := services.UpdateAPICachePolicy(policyID, input, currentUserID(r))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(w, "API cache policy")
			return
		}
		response.ServiceError(w, r, err, "Failed to update API cache policy")
		return
	}

	flushCacheForPolicies(previousPolicy, policy)
	response.JSON(w, http.StatusOK, policy)
}

func (h *Handler) DeleteAPICachePolicy(w http.ResponseWriter, r *http.Request) {
	if err := services.DeleteAPICachePolicy(chi.URLParam(r, "id")); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(w, "API cache policy")
			return
		}
		response.InternalError(w, "Failed to delete API cache policy")
		return
	}
	if cache := middleware.GetCache(); cache != nil {
		cache.Flush()
	}
	response.NoContent(w)
}

func siteAPIBehaviorResponse(r *http.Request, site *models.Site) services.SiteAPIBehavior {
	restBase := buildPublicAPIBaseURL(site)
	mode, err := services.ResolveSiteAPIMode(site.ID)
	if err != nil {
		mode = services.GetDefaultAPIMode()
	}
	return services.SiteAPIBehavior{
		SiteID:            site.ID,
		APIModeOverride:   site.APIModeOverride,
		EffectiveAPIMode:  mode,
		PublicRESTBaseURL: restBase,
		PublicGraphQLURL:  restBase + "/graphql",
		PublicAPIBaseURL:  restBase,
	}
}

func flushCacheForPolicy(policy *models.APICachePolicy) {
	cache := middleware.GetCache()
	if cache == nil {
		return
	}
	if policy.SiteID != nil {
		middleware.InvalidateSiteResponseCache(*policy.SiteID)
		return
	}
	cache.Flush()
}

func flushCacheForPolicies(policies ...*models.APICachePolicy) {
	cache := middleware.GetCache()
	if cache == nil {
		return
	}

	siteIDs := make(map[string]struct{})
	for _, policy := range policies {
		if policy == nil || policy.SiteID == nil {
			cache.Flush()
			return
		}
		siteIDs[*policy.SiteID] = struct{}{}
	}

	for siteID := range siteIDs {
		middleware.InvalidateSiteResponseCache(siteID)
	}
}
