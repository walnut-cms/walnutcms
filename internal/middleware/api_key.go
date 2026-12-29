package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

const APIKeyContextKey contextKey = "api_key"

type APIKeyInfo struct {
	ID     string
	SiteID string
	Name   string
}

var (
	ErrAPIKeyRequired         = errors.New("api key required for this site")
	ErrInvalidOrExpiredAPIKey = errors.New("invalid or expired api key")
)

func PublicAPIAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site := GetPublicSite(r.Context())
		if site == nil {
			siteID := chi.URLParam(r, "site")
			if siteID == "" {
				next.ServeHTTP(w, r)
				return
			}
			response.NotFound(w, "Site")
			return
		}

		if ExtractAPIKey(r) != "" && !takeTurn(w, r) {
			return
		}
		keyInfo, protected, err := AuthenticatePublicAPIRequestForSite(site, r)
		if protected {
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Add("Vary", protectedVary)
		}
		if err != nil {
			switch {
			case errors.Is(err, ErrAPIKeyRequired):
				response.Unauthorized(w, "API key required for this site")
			case errors.Is(err, ErrInvalidOrExpiredAPIKey):
				response.Unauthorized(w, "Invalid or expired API key")
			default:
				response.InternalError(w, "Failed to check API key status")
			}
			return
		}

		if !protected {
			keyInfo = optionalPublicAPIKey(site.ID, r)
		}
		if keyInfo == nil {
			next.ServeHTTP(w, r)
			return
		}
		tagAPIUsageKey(r.Context(), keyInfo.ID)
		ctx := context.WithValue(r.Context(), APIKeyContextKey, &APIKeyInfo{
			ID:     keyInfo.ID,
			SiteID: keyInfo.SiteID,
			Name:   keyInfo.Name,
		})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func AuthenticatePublicAPIRequest(siteID string, r *http.Request) (*APIKeyInfo, bool, error) {
	if site := GetPublicSite(r.Context()); site != nil && site.ID == siteID {
		return AuthenticatePublicAPIRequestForSite(site, r)
	}

	requiresAPIKey, err := services.SiteRequiresAPIKey(siteID)
	if err != nil {
		return nil, false, err
	}
	if !requiresAPIKey {
		return nil, false, nil
	}

	return validatePresentedAPIKey(siteID, r)
}

func AuthenticatePublicAPIRequestForSite(site *models.Site, r *http.Request) (*APIKeyInfo, bool, error) {
	if site == nil {
		return nil, false, errors.New("site is required")
	}
	if !services.SiteRequiresAPIKeyFromSite(site) {
		return nil, false, nil
	}
	return validatePresentedAPIKey(site.ID, r)
}

func validatePresentedAPIKey(siteID string, r *http.Request) (*APIKeyInfo, bool, error) {
	apiKey := ExtractAPIKey(r)
	if apiKey == "" {
		return nil, true, ErrAPIKeyRequired
	}

	keyInfo, err := services.ValidateAPIKey(siteID, apiKey)
	if err != nil {
		return nil, true, ErrInvalidOrExpiredAPIKey
	}

	return &APIKeyInfo{
		ID:     keyInfo.ID,
		SiteID: keyInfo.SiteID,
		Name:   keyInfo.Name,
	}, true, nil
}

// optionalPublicAPIKey identifies a key presented to a site that does not
// require one, so its traffic is attributed to the key and is exempt from the
// anonymous GraphQL query limit. A missing, invalid, or expired key leaves the
// request anonymous rather than rejecting it.
func optionalPublicAPIKey(siteID string, r *http.Request) *APIKeyInfo {
	apiKey := ExtractAPIKey(r)
	if apiKey == "" {
		return nil
	}
	keyInfo, err := services.ValidateAPIKey(siteID, apiKey)
	if err != nil {
		return nil
	}
	return &APIKeyInfo{
		ID:     keyInfo.ID,
		SiteID: keyInfo.SiteID,
		Name:   keyInfo.Name,
	}
}

func ExtractAPIKey(r *http.Request) string {
	authHeader := r.Header.Get("Authorization")
	if authHeader != "" {
		if strings.HasPrefix(authHeader, "Bearer ") {
			return strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	return r.Header.Get("X-API-Key")
}
