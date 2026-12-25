package middleware

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/models"
)

// ErrNoSiteAccess means the user is not a member of the site.
var ErrNoSiteAccess = errors.New("no access to this site")

// ResolveSiteRole returns the role a user acts with on a site: super admins
// act as super admin everywhere, everyone else needs a site membership. The
// dashboard and the MCP server both resolve site access here.
func ResolveSiteRole(db *gorm.DB, userID, globalRole, siteID string) (string, error) {
	if globalRole == string(models.RoleSuperAdmin) {
		return string(models.RoleSuperAdmin), nil
	}
	var userSite models.UserSite
	if err := db.Where("user_id = ? AND site_id = ?", userID, siteID).First(&userSite).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrNoSiteAccess
		}
		return "", err
	}
	return userSite.Role, nil
}

func RequireSiteAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		siteID := chi.URLParam(r, "site")
		if siteID == "" {
			response.BadRequest(w, "Site ID is required")
			return
		}

		user := GetUser(r.Context())
		if user == nil {
			response.Unauthorized(w, "Authentication required")
			return
		}

		role, err := ResolveSiteRole(database.GetDB(), user.ID, user.Role, siteID)
		if err != nil {
			if errors.Is(err, ErrNoSiteAccess) {
				response.Forbidden(w, "You do not have access to this site")
				return
			}
			response.InternalError(w, "Failed to validate site access")
			return
		}

		ctx := context.WithValue(r.Context(), SiteAccessContextKey, &SiteAccess{
			SiteID: siteID,
			Role:   role,
		})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
