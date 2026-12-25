package services

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pagination"
)

const (
	ErrCodeAuthorNotFound     = "author_not_found"
	ErrCodeInvalidPublishedAt = "invalid_published_at"
)

const (
	publicIncludeAuthor        = "author"
	defaultAuthorDirectorySize = 50
)

// versionDetails is what a version holds beside its document and terms: who
// the content is by, whether readers may see that, and a public date set by
// hand. Copying a version copies them.
type versionDetails struct {
	AuthorID    *string
	ShowAuthor  bool
	PublishedAt *time.Time
}

var versionDetailColumns = []string{"author_id", "show_author", "published_at"}

func detailsOf(version models.ContentVersion) versionDetails {
	return versionDetails{AuthorID: version.AuthorID, ShowAuthor: version.ShowAuthor, PublishedAt: version.PublishedAt}
}

func loadVersionDetails(tx *gorm.DB, versionID uuid.UUID) (versionDetails, error) {
	var version models.ContentVersion
	err := tx.Select("id", versionDetailColumns[0], versionDetailColumns[1], versionDetailColumns[2]).
		First(&version, "id = ?", versionID).Error
	return detailsOf(version), err
}

// applyInputDetails changes current by the values a save sets. A field the
// caller left out keeps its current value.
func applyInputDetails(tx *gorm.DB, siteID string, current versionDetails, input ContentEntryInput) (versionDetails, error) {
	if input.ShowAuthor != nil {
		current.ShowAuthor = *input.ShowAuthor
	}
	if input.AuthorID.Set {
		authorID := ""
		if input.AuthorID.Value != nil {
			authorID = strings.TrimSpace(*input.AuthorID.Value)
		}
		switch {
		case authorID == "":
			current.AuthorID = nil
		case current.AuthorID != nil && *current.AuthorID == authorID:
			// The author may have lost access to the site since. Saving other
			// changes must not force a new one.
		default:
			parsed, err := parseResourceID(authorID, "author")
			if err != nil {
				return current, err
			}
			var found int64
			if err := tx.Model(&models.User{}).Scopes(assignableAuthors(siteID)).
				Where("users.id = ?", parsed).Count(&found).Error; err != nil {
				return current, err
			}
			if found == 0 {
				return current, apperror.WithCode(apperror.KindInvalid, ErrCodeAuthorNotFound, "the author must be an active user with access to this site")
			}
			authorID = parsed.String()
			current.AuthorID = &authorID
		}
	}
	if input.PublishedAt.Set {
		current.PublishedAt = nil
		if value := input.PublishedAt.Value; value != nil {
			if value.IsZero() || value.After(time.Now()) {
				return current, apperror.WithCode(apperror.KindInvalid, ErrCodeInvalidPublishedAt, "the published date cannot be in the future; schedule the entry instead")
			}
			current.PublishedAt = value
		}
	}
	return current, nil
}

// assignableAuthors limits a user query to people an entry may be by: active
// accounts that can open the site.
func assignableAuthors(siteID string) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		return db.Where("users.is_active AND users.is_approved").
			Where("users.role = ? OR EXISTS (SELECT 1 FROM user_sites us WHERE us.user_id = users.id AND us.site_id = ?)",
				string(models.RoleSuperAdmin), siteID)
	}
}

// AuthorOption is a person who can be picked as an entry's author. It leaves
// out the email address, since anyone who can read content may list authors.
type AuthorOption struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
}

func (s *ContentService) ListAuthors(siteID, search string, limit, offset int) ([]AuthorOption, int64, error) {
	limit, offset = pagination.Normalize(limit, offset, defaultAuthorDirectorySize, pagination.MaxLimit)
	query := s.db.Model(&models.User{}).Scopes(assignableAuthors(siteID))
	if search = strings.TrimSpace(search); search != "" {
		query = query.Where("users.name ILIKE ?", "%"+search+"%")
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	authors := []AuthorOption{}
	err := query.Select("users.id", "users.name", "users.avatar_url").
		Order("LOWER(users.name), users.id").Limit(limit).Offset(offset).Scan(&authors).Error
	return authors, total, err
}

// SitesPublishingAuthor returns the sites with a published version by the
// user, so a change to the account can refresh what those sites show.
func SitesPublishingAuthor(db *gorm.DB, userID string) ([]string, error) {
	siteIDs := []string{}
	err := db.Model(&models.ContentEntry{}).Distinct("content_entries.site_id").
		Joins("JOIN content_versions cv ON cv.id = content_entries.published_version_id").
		Where("cv.author_id = ?", userID).
		Pluck("content_entries.site_id", &siteIDs).Error
	return siteIDs, err
}

// PublicAuthor is the byline the public API returns. It never carries the
// email address or anything else about the account.
type PublicAuthor struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
	Bio       string `json:"bio"`
}

// publicAuthors loads the bylines of published versions, by version id. A
// version whose author is hidden or was deleted has none, and neither has any
// version of a type that does not use bylines.
func (s *ContentService) publicAuthors(contentType models.ContentType, versions ...models.ContentVersion) (map[uuid.UUID]*PublicAuthor, error) {
	result := map[uuid.UUID]*PublicAuthor{}
	if !contentType.BylinesEnabled {
		return result, nil
	}
	ids := map[string]struct{}{}
	for _, version := range versions {
		if version.ShowAuthor && version.AuthorID != nil {
			ids[*version.AuthorID] = struct{}{}
		}
	}
	if len(ids) == 0 {
		return result, nil
	}
	keys := make([]string, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	var authors []PublicAuthor
	if err := s.db.Model(&models.User{}).Select("id", "name", "avatar_url", "bio").
		Where("id IN ?", keys).Scan(&authors).Error; err != nil {
		return nil, err
	}
	byID := make(map[string]*PublicAuthor, len(authors))
	for i := range authors {
		byID[authors[i].ID] = &authors[i]
	}
	for _, version := range versions {
		if version.ShowAuthor && version.AuthorID != nil {
			if author, ok := byID[*version.AuthorID]; ok {
				result[version.ID] = author
			}
		}
	}
	return result, nil
}
