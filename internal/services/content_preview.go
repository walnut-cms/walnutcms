package services

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
)

// PreviewTokenTTL is how long a preview link works after an editor opens it.
const PreviewTokenTTL = 10 * time.Minute

const (
	ErrCodePreviewNotConfigured   = "preview_not_configured"
	ErrCodePreviewRequiresAPIKey  = "preview_requires_api_key"
	ErrCodePreviewTokenInvalid    = "preview_token_invalid"
	ErrCodeEntryArchived          = "entry_archived"
	PreviewUnavailableNoURL       = "no_preview_url"
	PreviewUnavailableNoPath      = "no_preview_path"
	PreviewUnavailableNoAPIKey    = "no_api_key"
	PreviewUnavailableTypePrivate = "type_not_public"
)

// ErrPreviewTokenInvalid covers every reason a token cannot be used: unknown,
// expired, for another site, for an archived entry, or minted by a user who
// has since lost access.
var ErrPreviewTokenInvalid = apperror.WithCode(apperror.KindInvalid, ErrCodePreviewTokenInvalid, "preview token is invalid or expired")

// PreviewAvailability tells the dashboard whether the Preview button works
// for an entry and, if not, what to configure.
type PreviewAvailability struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

type PreviewLink struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type PreviewGrant struct {
	TokenID   uuid.UUID
	SiteID    string
	EntryID   uuid.UUID
	ExpiresAt time.Time
}

// PublicPreviewInfo marks an item served from an unpublished version.
type PublicPreviewInfo struct {
	VersionID     string    `json:"version_id"`
	VersionNumber int       `json:"version_number"`
	StageKey      string    `json:"stage_key"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// PreviewSessionInfo tells a frontend's preview route where to send the
// browser. Path is rendered by the CMS, never taken from the request.
type PreviewSessionInfo struct {
	EntryID   string    `json:"entry_id"`
	TypeKey   string    `json:"type_key"`
	Locale    string    `json:"locale"`
	Slug      string    `json:"slug"`
	Path      string    `json:"path"`
	ExpiresAt time.Time `json:"expires_at"`
}

// PreviewAvailabilityFor checks the site and type configuration and that the
// site has an API key the frontend can present alongside the token.
func (s *ContentService) PreviewAvailabilityFor(siteID string, contentType models.ContentType) (PreviewAvailability, error) {
	if !contentType.IsPublic {
		return PreviewAvailability{Reason: PreviewUnavailableTypePrivate}, nil
	}
	if strings.TrimSpace(contentType.PreviewPath) == "" {
		return PreviewAvailability{Reason: PreviewUnavailableNoPath}, nil
	}
	var site models.Site
	if err := s.db.Select("id", "preview_url").First(&site, "id = ?", siteID).Error; err != nil {
		return PreviewAvailability{}, err
	}
	if strings.TrimSpace(site.PreviewURL) == "" {
		return PreviewAvailability{Reason: PreviewUnavailableNoURL}, nil
	}
	hasKey, err := siteHasActiveAPIKey(s.db, siteID)
	if err != nil {
		return PreviewAvailability{}, err
	}
	if !hasKey {
		return PreviewAvailability{Reason: PreviewUnavailableNoAPIKey}, nil
	}
	return PreviewAvailability{Available: true}, nil
}

func siteHasActiveAPIKey(db *gorm.DB, siteID string) (bool, error) {
	var exists bool
	err := db.Raw(`SELECT EXISTS (
		SELECT 1 FROM site_api_keys
		WHERE site_id = ? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)
	)`, siteID, time.Now()).Scan(&exists).Error
	return exists, err
}

// NormalizePreviewURL validates a site's preview URL: the frontend route
// that receives a preview token. An empty value turns preview off. It must
// use https, except on a loopback host where a developer runs the frontend
// locally: the token then never leaves the editor's machine.
func NormalizePreviewURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	if len(value) > 2048 {
		return "", apperror.Invalid("preview_url is too long")
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.Hostname() == "" {
		return "", apperror.Invalid("preview_url must be an absolute URL such as https://www.example.com/api/preview")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	switch parsed.Scheme {
	case "https":
	case "http":
		if !isLoopbackHost(parsed.Hostname()) {
			return "", apperror.Invalid("preview_url must use https; http is allowed only for localhost")
		}
	default:
		return "", apperror.Invalid("preview_url must use https")
	}
	if parsed.User != nil {
		return "", apperror.Invalid("preview_url must not include credentials")
	}
	if parsed.Fragment != "" {
		return "", apperror.Invalid("preview_url must not include a fragment")
	}
	if parsed.Query().Has("token") {
		return "", apperror.Invalid("preview_url must not set the token parameter; the CMS adds it")
	}
	return parsed.String(), nil
}

func isLoopbackHost(host string) bool {
	host = strings.ToLower(host)
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// CreatePreviewLink mints a token for one entry and returns the frontend URL
// that starts a preview session with it. Only the token's hash is stored.
func (s *ContentService) CreatePreviewLink(siteID string, typeKey string, entryID string, userID string) (*PreviewLink, *models.ContentEntry, error) {
	contentType, err := s.GetContentType(siteID, typeKey)
	if err != nil {
		return nil, nil, err
	}
	entryUUID, err := parseResourceID(entryID, "entry")
	if err != nil {
		return nil, nil, err
	}
	var entry models.ContentEntry
	if err := s.db.Where("id = ? AND site_id = ? AND content_type_id = ?", entryUUID, siteID, contentType.ID).First(&entry).Error; err != nil {
		return nil, nil, err
	}
	if entry.IsArchived {
		return nil, nil, apperror.WithCode(apperror.KindConflict, ErrCodeEntryArchived, "archived entries cannot be previewed")
	}
	availability, err := s.PreviewAvailabilityFor(siteID, *contentType)
	if err != nil {
		return nil, nil, err
	}
	if !availability.Available {
		if availability.Reason == PreviewUnavailableNoAPIKey {
			return nil, nil, apperror.WithCode(apperror.KindConflict, ErrCodePreviewRequiresAPIKey, "create an API key for this site before previewing: the frontend needs it to read drafts")
		}
		return nil, nil, apperror.WithCode(apperror.KindConflict, ErrCodePreviewNotConfigured, "set the site's preview URL and the content type's preview path before previewing")
	}
	var site models.Site
	if err := s.db.Select("id", "preview_url").First(&site, "id = ?", siteID).Error; err != nil {
		return nil, nil, err
	}
	target, err := url.Parse(site.PreviewURL)
	if err != nil {
		return nil, nil, apperror.WithCode(apperror.KindConflict, ErrCodePreviewNotConfigured, "the site's preview URL is not a valid URL")
	}

	token, hash, err := generatePreviewToken()
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	record := models.ContentPreviewToken{
		SiteID: siteID, ContentEntryID: entry.ID, TokenHash: hash, CreatedBy: userID,
		ExpiresAt: now.Add(PreviewTokenTTL), CreatedAt: now,
	}
	if err := s.db.Create(&record).Error; err != nil {
		return nil, nil, err
	}
	query := target.Query()
	query.Set("token", token)
	target.RawQuery = query.Encode()
	return &PreviewLink{URL: target.String(), ExpiresAt: record.ExpiresAt}, &entry, nil
}

func generatePreviewToken() (token string, hash string, err error) {
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return "", "", err
	}
	token = models.PreviewTokenPrefix + hex.EncodeToString(random)
	return token, hashPreviewToken(token), nil
}

func hashPreviewToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ValidatePreviewToken checks a token against the site, the entry, and the
// minting user's current access, which canView decides: a token stops working
// as soon as its user may no longer read drafts on the site. The caller must
// already have checked the site API key; a token alone never grants anything.
func ValidatePreviewToken(db *gorm.DB, siteID string, token string, canView func(*models.User) (bool, error)) (*PreviewGrant, error) {
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, models.PreviewTokenPrefix) || len(token) > 128 {
		return nil, ErrPreviewTokenInvalid
	}
	now := time.Now()
	type row struct {
		ID             uuid.UUID
		ContentEntryID uuid.UUID
		ExpiresAt      time.Time
		CreatedBy      string
	}
	var found row
	err := db.Table("content_preview_tokens AS pt").
		Select("pt.id, pt.content_entry_id, pt.expires_at, pt.created_by").
		Joins("JOIN content_entries e ON e.id = pt.content_entry_id AND e.is_archived = FALSE").
		Joins("JOIN content_types ct ON ct.id = e.content_type_id AND ct.is_public").
		Where("pt.token_hash = ? AND pt.site_id = ? AND pt.expires_at > ?", hashPreviewToken(token), siteID, now).
		Take(&found).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPreviewTokenInvalid
		}
		return nil, err
	}
	var user models.User
	if err := db.First(&user, "id = ?", found.CreatedBy).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPreviewTokenInvalid
		}
		return nil, err
	}
	allowed, err := canView(&user)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrPreviewTokenInvalid
	}
	if err := db.Model(&models.ContentPreviewToken{}).Where("id = ?", found.ID).Update("last_used_at", now).Error; err != nil {
		return nil, err
	}
	return &PreviewGrant{TokenID: found.ID, SiteID: siteID, EntryID: found.ContentEntryID, ExpiresAt: found.ExpiresAt}, nil
}

// PreviewSession describes the previewed entry so the frontend's preview
// route can redirect to its page.
func (s *ContentService) PreviewSession(siteID string, grant PreviewGrant) (*PreviewSessionInfo, error) {
	var entry models.ContentEntry
	if err := s.db.Preload("ContentType", func(db *gorm.DB) *gorm.DB { return db.Select("id", "key", "preview_path") }).
		Select("id", "content_type_id", "locale_code", "slug").
		Where("id = ? AND site_id = ?", grant.EntryID, siteID).First(&entry).Error; err != nil {
		return nil, err
	}
	return &PreviewSessionInfo{
		EntryID: entry.ID.String(), TypeKey: entry.ContentType.Key, Locale: entry.LocaleCode, Slug: entry.Slug,
		Path:      RenderPreviewPath(entry.ContentType.PreviewPath, entry.ContentType.Key, entry.ID.String(), entry.LocaleCode, entry.Slug),
		ExpiresAt: grant.ExpiresAt,
	}, nil
}

// RenderPreviewPath fills a preview path template. Each value is escaped as
// one path segment.
func RenderPreviewPath(template string, typeKey string, entryID string, locale string, slug string) string {
	return strings.NewReplacer(
		"{slug}", url.PathEscape(slug),
		"{id}", url.PathEscape(entryID),
		"{locale}", url.PathEscape(locale),
		"{type}", url.PathEscape(typeKey),
	).Replace(template)
}

// previewContent serves the previewed entry's head version when the requested
// slug and locale lead to it. It returns nil, nil for any other
// read, so the caller serves published content and navigation inside a
// preview session keeps working.
func (s *ContentService) previewContent(siteID string, contentType models.ContentType, lookup PublicSlugLookup, chain []string) (*PublicContentItem, error) {
	grant := lookup.Preview
	var entry models.ContentEntry
	if err := s.db.Where("id = ? AND site_id = ? AND is_archived = FALSE", grant.EntryID, siteID).First(&entry).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if entry.ContentTypeID != contentType.ID {
		return nil, nil
	}
	serves, err := s.slugLeadsToPreview(entry, contentType, lookup, chain)
	if err != nil || !serves {
		return nil, err
	}
	headID := entryHeadVersionID(entry)
	if headID == nil {
		return nil, nil
	}
	var version models.ContentVersion
	if err := s.db.Select("id", "document", "created_at", "version_number", "stage_key", "author_id", "show_author", "published_at").First(&version, "id = ?", *headID).Error; err != nil {
		return nil, err
	}
	// The previewed entry's own locale leads the chain, so references and
	// terms in it read in the language being previewed.
	previewChain, err := publicReadChain(s.db, siteID, entry.LocaleCode, lookup.NoFallback)
	if err != nil {
		return nil, err
	}
	entry.PublishedAt = publicDate(entry, version)
	item, err := s.buildPublicItem(siteID, contentType, entry, version, lookup, previewChain)
	if err != nil {
		return nil, err
	}
	item.Slug = entry.Slug
	if explicitLocale(lookup) && contentType.IsLocalized && entry.LocaleCode != chain[0] {
		item.RequestedLocale = chain[0]
	}
	item.Preview = &PublicPreviewInfo{
		VersionID: version.ID.String(), VersionNumber: version.VersionNumber,
		StageKey: version.StageKey, ExpiresAt: grant.ExpiresAt,
	}
	return item, nil
}

// explicitLocale reports whether a lookup asks for a particular locale. A
// frontend that shows one language asks for none.
func explicitLocale(lookup PublicSlugLookup) bool {
	return lookup.Locale != "" || lookup.NoFallback
}

// slugLeadsToPreview reports whether a slug lookup should open the previewed
// entry. Without an explicit locale its slug is enough. With one, the entry
// counts as if it were published: its locale must be in the chain, and no
// published translation earlier in the chain may answer instead.
func (s *ContentService) slugLeadsToPreview(entry models.ContentEntry, contentType models.ContentType, lookup PublicSlugLookup, chain []string) (bool, error) {
	named := lookup.single || lookup.Slug == entry.Slug || (entry.PublishedSlug != nil && lookup.Slug == *entry.PublishedSlug)
	if !contentType.IsLocalized || !explicitLocale(lookup) {
		return named, nil
	}
	rank := slices.Index(chain, entry.LocaleCode)
	if rank < 0 {
		return false, nil
	}
	var siblings []models.ContentEntry
	if err := s.db.Select("content_entries.locale_code", "content_entries.published_slug").
		Scopes(publicEntryEligibility(entry.SiteID, time.Now())).
		Where("content_entries.translation_group_id = ? AND content_entries.id <> ? AND content_entries.locale_code IN ?", entry.TranslationGroupID, entry.ID, chain).
		Find(&siblings).Error; err != nil {
		return false, err
	}
	for _, sibling := range siblings {
		if slices.Index(chain, sibling.LocaleCode) < rank {
			return false, nil
		}
		named = named || (sibling.PublishedSlug != nil && *sibling.PublishedSlug == lookup.Slug)
	}
	return named, nil
}
