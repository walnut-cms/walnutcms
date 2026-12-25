package middleware

import (
	"context"
	"errors"
	"net/http"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// PreviewTokenHeader carries a preview token on public reads. It is not in
// the CORS allow list, so browsers cannot send it cross-origin: preview reads
// happen on the frontend's server, where the site API key also lives.
const PreviewTokenHeader = "X-Preview-Token"

const previewGrantContextKey contextKey = "preview_grant"

// PublicPreview validates a preview token when the request carries one. It
// runs after PublicAPIAuth: a token is only accepted together with a valid
// API key for the same site, whatever the site's access mode. Requests
// without the header pass through untouched.
func PublicPreview(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Every response varies, so a shared cache in front of the API never
		// answers a preview read with the published page.
		w.Header().Add("Vary", PreviewTokenHeader)
		token := r.Header.Get(PreviewTokenHeader)
		if token == "" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")

		site := GetPublicSite(r.Context())
		if site == nil {
			response.NotFound(w, "Site")
			return
		}
		key, ok := r.Context().Value(APIKeyContextKey).(*APIKeyInfo)
		if !ok || key == nil || key.SiteID != site.ID {
			response.Error(w, http.StatusUnauthorized, services.ErrCodePreviewRequiresAPIKey, "Preview requires a valid API key for this site")
			return
		}
		db := database.GetDB().WithContext(r.Context())
		grant, err := services.ValidatePreviewToken(db, site.ID, token, func(user *models.User) (bool, error) {
			return userCanReadDrafts(db, user, site.ID)
		})
		if err != nil {
			if errors.Is(err, services.ErrPreviewTokenInvalid) {
				response.Error(w, http.StatusUnauthorized, services.ErrCodePreviewTokenInvalid, "Preview token is invalid or expired")
				return
			}
			response.InternalError(w, "Failed to check preview token")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), previewGrantContextKey, grant)))
	})
}

// userCanReadDrafts reports whether user may sign in now and view content on
// the site, the access minting a preview link takes.
func userCanReadDrafts(db *gorm.DB, user *models.User, siteID string) (bool, error) {
	if services.GetSettings().AccountAccessPolicy().Check(user) != services.AccountAccessAllowed {
		return false, nil
	}
	role, err := ResolveSiteRole(db, user.ID, user.Role, siteID)
	if errors.Is(err, ErrNoSiteAccess) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return CheckPermission(role, PermViewContent)
}

func GetPreviewGrant(ctx context.Context) *services.PreviewGrant {
	grant, _ := ctx.Value(previewGrantContextKey).(*services.PreviewGrant)
	return grant
}
