package public

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pagination"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func (h *Handler) getSiteFromPath(r *http.Request) (*models.Site, error) {
	if site := middleware.GetPublicSite(r.Context()); site != nil {
		return site, nil
	}
	siteID := chi.URLParam(r, "site")
	var site models.Site
	if err := h.db.WithContext(r.Context()).First(&site, "id = ?", siteID).Error; err != nil {
		return nil, err
	}
	return &site, nil
}

func (h *Handler) GetContent(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	query := r.URL.Query()
	limit, offset := pagination.Parse(query, 10, pagination.MaxLimit)

	include := parseNames(query.Get("include"))

	fieldFilters := make(map[string]string)
	taxonomyFilters := make(map[string][]string)
	for key, values := range query {
		switch {
		case strings.HasPrefix(key, "filter[") && strings.HasSuffix(key, "]") && len(values) > 0:
			fieldKey := strings.TrimSuffix(strings.TrimPrefix(key, "filter["), "]")
			fieldFilters[fieldKey] = values[0]
		case strings.HasPrefix(key, "taxonomy[") && strings.HasSuffix(key, "]") && len(values) > 0:
			taxonomyKey := strings.TrimSuffix(strings.TrimPrefix(key, "taxonomy["), "]")
			taxonomyFilters[taxonomyKey] = strings.Split(values[0], ",")
		}
	}

	noFallback, ok := parseFallback(w, query.Get("fallback"))
	if !ok {
		return
	}

	page, err := services.NewContentService(h.db.WithContext(r.Context())).ListPublicContent(site.ID, chi.URLParam(r, "typeKey"), services.PublicContentFilters{
		Limit:           limit,
		Offset:          offset,
		Sort:            strings.TrimSpace(query.Get("sort")),
		Order:           strings.TrimSpace(query.Get("order")),
		Include:         include,
		Fields:          parseFields(query.Get("fields")),
		FieldFilters:    fieldFilters,
		TaxonomyFilters: taxonomyFilters,
		Locale:          strings.TrimSpace(query.Get("locale")),
		NoFallback:      noFallback,
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(w, "Content")
			return
		}
		response.ServiceError(w, r, err, "Failed to load content")
		return
	}

	response.Paginated(w, page.Items, page.Total, page.Limit, page.Offset)
}

func (h *Handler) GetContentBySlug(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	lookup, ok := itemLookup(w, r)
	if !ok {
		return
	}
	lookup.Slug = chi.URLParam(r, "slug")
	item, err := services.NewContentService(h.db.WithContext(r.Context())).GetPublicContentBySlug(site.ID, chi.URLParam(r, "typeKey"), lookup)
	writeItem(w, r, item, err)
}

func (h *Handler) GetSingle(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	lookup, ok := itemLookup(w, r)
	if !ok {
		return
	}
	item, err := services.NewContentService(h.db.WithContext(r.Context())).GetPublicSingle(site.ID, chi.URLParam(r, "typeKey"), lookup)
	writeItem(w, r, item, err)
}

func itemLookup(w http.ResponseWriter, r *http.Request) (services.PublicSlugLookup, bool) {
	query := r.URL.Query()
	noFallback, ok := parseFallback(w, query.Get("fallback"))
	return services.PublicSlugLookup{
		Include:    parseNames(query.Get("include")),
		Fields:     parseFields(query.Get("fields")),
		Locale:     strings.TrimSpace(query.Get("locale")),
		NoFallback: noFallback,
		Preview:    middleware.GetPreviewGrant(r.Context()),
	}, ok
}

func writeItem(w http.ResponseWriter, r *http.Request, item *services.PublicContentItem, err error) {
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(w, "Content")
			return
		}
		response.ServiceError(w, r, err, "Failed to load content")
		return
	}

	response.JSON(w, http.StatusOK, item)
}

// parseFields reads the fields query parameter. Without one it returns nil,
// which selects every field.
func parseFields(raw string) []string {
	if names := parseNames(raw); len(names) > 0 {
		return names
	}
	return nil
}

func parseNames(raw string) []string {
	include := []string{}
	for _, name := range strings.Split(raw, ",") {
		if name = strings.TrimSpace(name); name != "" {
			include = append(include, name)
		}
	}
	return include
}

// parseFallback reads the fallback query parameter: true (the default) walks
// the locale's fallback chain, false serves only the requested locale.
func parseFallback(w http.ResponseWriter, raw string) (noFallback bool, ok bool) {
	switch strings.TrimSpace(raw) {
	case "", "true":
		return false, true
	case "false":
		return true, true
	default:
		response.ValidationError(w, "fallback must be true or false", nil)
		return false, false
	}
}

// GetPreviewSession describes the entry a preview token unlocks, for the
// frontend's preview route. It requires both the API key and the token.
func (h *Handler) GetPreviewSession(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	grant := middleware.GetPreviewGrant(r.Context())
	if grant == nil {
		response.Error(w, http.StatusUnauthorized, services.ErrCodePreviewTokenInvalid, "A preview token is required")
		return
	}
	session, err := services.NewContentService(h.db.WithContext(r.Context())).PreviewSession(site.ID, *grant)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.Error(w, http.StatusUnauthorized, services.ErrCodePreviewTokenInvalid, "Preview token is invalid or expired")
			return
		}
		response.ServiceError(w, r, err, "Failed to load preview")
		return
	}
	response.JSON(w, http.StatusOK, session)
}

type PublicLocale struct {
	Code         string  `json:"code"`
	Name         string  `json:"name"`
	FallbackCode *string `json:"fallback_code"`
	IsDefault    bool    `json:"is_default"`
}

// GetLocales lists the site's locales, so frontends can build language
// switchers and routes.
func (h *Handler) GetLocales(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	set, err := services.LoadSiteLocaleSet(h.db.WithContext(r.Context()), site.ID)
	if err != nil {
		response.ServiceError(w, r, err, "Failed to load locales")
		return
	}
	locales := make([]PublicLocale, 0, len(set.Locales))
	for _, locale := range set.Locales {
		locales = append(locales, PublicLocale{Code: locale.Code, Name: locale.Name, FallbackCode: locale.FallbackCode, IsDefault: locale.IsDefault})
	}
	response.JSON(w, http.StatusOK, locales)
}
