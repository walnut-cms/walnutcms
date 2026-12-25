package admin

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

const (
	maxProfileNameLength   = 200
	maxProfileBioLength    = 2000
	maxProfileAvatarLength = 2048
)

type updateProfileRequest struct {
	Name      *string `json:"name"`
	AvatarURL *string `json:"avatar_url"`
	Bio       *string `json:"bio"`
}

// validate trims the values and returns the columns to change, or a message
// for each field that is not valid.
func (p updateProfileRequest) validate() (map[string]any, map[string]interface{}) {
	updates, problems := map[string]any{}, map[string]interface{}{}
	if p.Name != nil {
		name := strings.TrimSpace(*p.Name)
		if name == "" || utf8.RuneCountInString(name) > maxProfileNameLength {
			problems["name"] = "Enter a name of at most 200 characters"
		}
		updates["name"] = name
	}
	if p.AvatarURL != nil {
		avatarURL := strings.TrimSpace(*p.AvatarURL)
		if avatarURL != "" && !isPublicImageLink(avatarURL) {
			problems["avatar_url"] = "Enter a link that starts with https:// or http://"
		}
		updates["avatar_url"] = avatarURL
	}
	if p.Bio != nil {
		bio := strings.TrimSpace(*p.Bio)
		if utf8.RuneCountInString(bio) > maxProfileBioLength {
			problems["bio"] = "Enter a bio of at most 2000 characters"
		}
		updates["bio"] = bio
	}
	return updates, problems
}

// isPublicImageLink accepts the links a website can put in an image tag. The
// value is shown to readers, so other schemes such as javascript: are refused.
func isPublicImageLink(raw string) bool {
	if len(raw) > maxProfileAvatarLength {
		return false
	}
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != "" && parsed.User == nil
}

// UpdateMyProfile changes the name, picture, and bio of the signed-in user:
// what a byline shows readers.
func (h *Handler) UpdateMyProfile(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		response.Unauthorized(w, "Not authenticated")
		return
	}
	var request updateProfileRequest
	if !httprequest.DecodeJSON(w, r, &request) {
		return
	}
	updates, problems := request.validate()
	if len(problems) > 0 {
		response.ValidationError(w, "The profile is not valid", problems)
		return
	}
	db := h.db.WithContext(r.Context())
	if len(updates) > 0 {
		if err := db.Model(&models.User{}).Where("id = ?", user.ID).Updates(updates).Error; err != nil {
			response.ServiceError(w, r, err, "Failed to update profile")
			return
		}
		h.refreshBylines(db, user.ID)
	}
	var dbUser models.User
	if err := db.First(&dbUser, "id = ?", user.ID).Error; err != nil {
		response.NotFound(w, "User")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, http.StatusOK, toUserResponse(dbUser))
}

// refreshBylines drops the cached public responses of every site that shows
// the user as an author.
func (h *Handler) refreshBylines(db *gorm.DB, userID string) {
	siteIDs, err := services.SitesPublishingAuthor(db, userID)
	if err != nil {
		// The profile is saved. Cached bylines expire with their policy.
		slog.Warn("Cached bylines were not refreshed", "event", "byline_refresh_failed", "user_id", userID, "error", err)
		return
	}
	invalidateSites(siteIDs)
}

func invalidateSites(siteIDs []string) {
	for _, siteID := range siteIDs {
		middleware.InvalidateSiteResponseCache(siteID)
	}
}
