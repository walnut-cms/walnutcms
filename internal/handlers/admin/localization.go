package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

type updateSiteLocaleRequest struct {
	Name     *string         `json:"name"`
	Fallback json.RawMessage `json:"fallback_code"`
	Position *int            `json:"position"`
}

func writeLocaleError(w http.ResponseWriter, r *http.Request, err error) {
	var inUse *services.LocaleInUseError
	if errors.As(err, &inUse) {
		response.ErrorWithDetails(w, http.StatusConflict, services.ErrCodeLocaleInUse,
			"This locale is still used by content entries or as another locale's fallback.",
			map[string]interface{}{"usage": inUse.Usage})
		return
	}
	writeContentError(w, r, err, "Locale")
}

// ListSiteLocales serves the locales of the site in the {site} path to any
// site member: the editor, content list and translation rows all need them.
func (h *Handler) ListSiteLocales(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	h.writeSiteLocales(w, r, site.ID)
}

// ListManagedSiteLocales serves the same list on the site management routes.
func (h *Handler) ListManagedSiteLocales(w http.ResponseWriter, r *http.Request) {
	siteID, ok := h.managedSiteID(w, r)
	if !ok {
		return
	}
	h.writeSiteLocales(w, r, siteID)
}

func (h *Handler) writeSiteLocales(w http.ResponseWriter, r *http.Request, siteID string) {
	locales, err := services.NewLocaleService(h.db.WithContext(r.Context())).List(siteID)
	if err != nil {
		writeLocaleError(w, r, err)
		return
	}
	if locales == nil {
		locales = []models.SiteLocale{}
	}
	response.JSON(w, http.StatusOK, locales)
}

func (h *Handler) managedSiteID(w http.ResponseWriter, r *http.Request) (string, bool) {
	siteID := chi.URLParam(r, "id")
	var site models.Site
	if err := h.db.WithContext(r.Context()).Select("id").First(&site, "id = ?", siteID).Error; err != nil {
		response.NotFound(w, "Site")
		return "", false
	}
	return site.ID, true
}

func (h *Handler) CreateSiteLocale(w http.ResponseWriter, r *http.Request) {
	siteID, ok := h.managedSiteID(w, r)
	if !ok {
		return
	}
	var input services.SiteLocaleInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	locale, err := services.NewLocaleService(h.db.WithContext(r.Context())).Create(siteID, input)
	if err != nil {
		writeLocaleError(w, r, err)
		return
	}
	middleware.AddMutationAuditValues(r.Context(), map[string]interface{}{"locale": locale.Code})
	response.JSON(w, http.StatusCreated, locale)
}

func (h *Handler) UpdateSiteLocale(w http.ResponseWriter, r *http.Request) {
	siteID, ok := h.managedSiteID(w, r)
	if !ok {
		return
	}
	var request updateSiteLocaleRequest
	if !httprequest.DecodeJSON(w, r, &request) {
		return
	}
	patch := services.SiteLocalePatch{Name: request.Name, Position: request.Position}
	// fallback_code: absent keeps it, null clears it, a string sets it.
	if len(request.Fallback) > 0 {
		patch.FallbackSet = true
		if string(request.Fallback) != "null" {
			var code string
			if err := json.Unmarshal(request.Fallback, &code); err != nil {
				response.ValidationError(w, "fallback_code must be a locale code or null", nil)
				return
			}
			patch.FallbackCode = &code
		}
	}
	code := chi.URLParam(r, "code")
	locale, err := services.NewLocaleService(h.db.WithContext(r.Context())).Update(siteID, code, patch)
	if err != nil {
		writeLocaleError(w, r, err)
		return
	}
	middleware.AddMutationAuditValues(r.Context(), map[string]interface{}{"locale": code})
	response.JSON(w, http.StatusOK, locale)
}

func (h *Handler) MakeDefaultSiteLocale(w http.ResponseWriter, r *http.Request) {
	siteID, ok := h.managedSiteID(w, r)
	if !ok {
		return
	}
	code := chi.URLParam(r, "code")
	service := services.NewLocaleService(h.db.WithContext(r.Context()))
	if err := service.MakeDefault(siteID, code); err != nil {
		writeLocaleError(w, r, err)
		return
	}
	middleware.AddMutationAuditValues(r.Context(), map[string]interface{}{"locale": code})
	h.writeSiteLocales(w, r, siteID)
}

func (h *Handler) GetSiteLocaleUsage(w http.ResponseWriter, r *http.Request) {
	siteID, ok := h.managedSiteID(w, r)
	if !ok {
		return
	}
	usage, err := services.NewLocaleService(h.db.WithContext(r.Context())).Usage(siteID, chi.URLParam(r, "code"))
	if err != nil {
		writeLocaleError(w, r, err)
		return
	}
	response.JSON(w, http.StatusOK, usage)
}

func (h *Handler) DeleteSiteLocale(w http.ResponseWriter, r *http.Request) {
	siteID, ok := h.managedSiteID(w, r)
	if !ok {
		return
	}
	code := chi.URLParam(r, "code")
	if err := services.NewLocaleService(h.db.WithContext(r.Context())).Delete(siteID, code); err != nil {
		writeLocaleError(w, r, err)
		return
	}
	middleware.AddMutationAuditValues(r.Context(), map[string]interface{}{"locale": code})
	response.NoContent(w)
}

func (h *Handler) UpdateContentTypeSettings(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	var input services.ContentTypeSettingsInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	contentType, err := h.contentService(r).UpdateContentTypeSettings(site.ID, chi.URLParam(r, "typeKey"), input)
	if err != nil {
		writeContentError(w, r, err, "Content type")
		return
	}
	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusOK, contentType)
}

type createTranslationRequest struct {
	Locale string `json:"locale"`
}

// CreateContentTranslation starts a translation of an entry in another
// locale, copying the entry's newest version.
func (h *Handler) CreateContentTranslation(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	var request createTranslationRequest
	if !httprequest.DecodeJSON(w, r, &request) {
		return
	}
	entry, err := h.contentService(r).CreateTranslation(site.ID, chi.URLParam(r, "typeKey"), chi.URLParam(r, "entryId"), currentUserID(r), strings.TrimSpace(request.Locale))
	if err != nil {
		writeContentError(w, r, err, "Content")
		return
	}
	auditContentEntryTitle(r, entry)
	middleware.AddMutationAuditValues(r.Context(), map[string]interface{}{"locale": entry.Entry.LocaleCode})
	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusCreated, entry)
}

// CreateContentPreview mints a ten-minute preview link for an entry. The
// token is returned once, inside the URL, and never logged.
func (h *Handler) CreateContentPreview(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	link, entry, err := h.contentService(r).CreatePreviewLink(site.ID, chi.URLParam(r, "typeKey"), chi.URLParam(r, "entryId"), currentUserID(r))
	if err != nil {
		writeContentError(w, r, err, "Content")
		return
	}
	middleware.AddMutationAuditValues(r.Context(), map[string]interface{}{
		"title": entry.DisplayTitle, "locale": entry.LocaleCode, "expires_at": link.ExpiresAt,
	})
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, http.StatusCreated, link)
}

func (h *Handler) translationService(r *http.Request) *services.TranslationService {
	return services.NewTranslationService(h.db.WithContext(r.Context()))
}

func writeTranslationResult(w http.ResponseWriter, r *http.Request, resource string, result any, err error) {
	if err != nil {
		writeContentError(w, r, err, resource)
		return
	}
	response.JSON(w, http.StatusOK, result)
}

func (h *Handler) ListTermTranslations(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	rows, err := h.translationService(r).ListTermTranslations(site.ID, chi.URLParam(r, "taxonomyKey"), chi.URLParam(r, "termId"))
	if rows == nil {
		rows = []models.TaxonomyTermTranslation{}
	}
	writeTranslationResult(w, r, "Taxonomy term", rows, err)
}

func (h *Handler) PutTermTranslation(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	var input services.TermTranslationInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	row, err := h.translationService(r).PutTermTranslation(site.ID, chi.URLParam(r, "taxonomyKey"), chi.URLParam(r, "termId"), chi.URLParam(r, "locale"), input)
	if err == nil {
		middleware.InvalidateSiteResponseCache(site.ID)
	}
	writeTranslationResult(w, r, "Taxonomy term", row, err)
}

func (h *Handler) DeleteTermTranslation(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	if err := h.translationService(r).DeleteTermTranslation(site.ID, chi.URLParam(r, "taxonomyKey"), chi.URLParam(r, "termId"), chi.URLParam(r, "locale")); err != nil {
		writeContentError(w, r, err, "Taxonomy term")
		return
	}
	middleware.InvalidateSiteResponseCache(site.ID)
	response.NoContent(w)
}

func (h *Handler) ListAssetTranslations(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	rows, err := h.translationService(r).ListAssetTranslations(site.ID, chi.URLParam(r, "id"))
	if rows == nil {
		rows = []models.AssetTranslation{}
	}
	writeTranslationResult(w, r, "Asset", rows, err)
}

func (h *Handler) PutAssetTranslation(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	var input services.AssetTranslationInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	row, err := h.translationService(r).PutAssetTranslation(site.ID, chi.URLParam(r, "id"), chi.URLParam(r, "locale"), input)
	if err == nil {
		middleware.InvalidateSiteResponseCache(site.ID)
	}
	writeTranslationResult(w, r, "Asset", row, err)
}

func (h *Handler) DeleteAssetTranslation(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	if err := h.translationService(r).DeleteAssetTranslation(site.ID, chi.URLParam(r, "id"), chi.URLParam(r, "locale")); err != nil {
		writeContentError(w, r, err, "Asset")
		return
	}
	middleware.InvalidateSiteResponseCache(site.ID)
	response.NoContent(w)
}

func (h *Handler) ListFormTranslations(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	rows, err := h.translationService(r).ListFormTranslations(site.ID, chi.URLParam(r, "formId"))
	if rows == nil {
		rows = []models.FormTranslation{}
	}
	writeTranslationResult(w, r, "Form", rows, err)
}

func (h *Handler) PutFormTranslation(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	var input services.FormTranslationContent
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	row, err := h.translationService(r).PutFormTranslation(site.ID, chi.URLParam(r, "formId"), chi.URLParam(r, "locale"), input)
	if err == nil {
		middleware.InvalidateSiteResponseCache(site.ID)
	}
	writeTranslationResult(w, r, "Form", row, err)
}

func (h *Handler) DeleteFormTranslation(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	if err := h.translationService(r).DeleteFormTranslation(site.ID, chi.URLParam(r, "formId"), chi.URLParam(r, "locale")); err != nil {
		writeContentError(w, r, err, "Form")
		return
	}
	middleware.InvalidateSiteResponseCache(site.ID)
	response.NoContent(w)
}

type updatePreferencesRequest struct {
	UILocale *string `json:"ui_locale"`
}

func (h *Handler) UpdateMyPreferences(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		response.Unauthorized(w, "Not authenticated")
		return
	}
	var request updatePreferencesRequest
	if !httprequest.DecodeJSON(w, r, &request) {
		return
	}
	updates := map[string]any{}
	if request.UILocale != nil {
		locale := strings.TrimSpace(*request.UILocale)
		if !slices.Contains(services.DashboardLocales, locale) {
			response.ErrorWithDetails(w, http.StatusBadRequest, services.ErrCodeUnknownLocale,
				"This dashboard language is not available.", map[string]interface{}{"available": services.DashboardLocales})
			return
		}
		updates["ui_locale"] = locale
	}
	if len(updates) > 0 {
		if err := h.db.WithContext(r.Context()).Model(&models.User{}).Where("id = ?", user.ID).Updates(updates).Error; err != nil {
			response.ServiceError(w, r, err, "Failed to update preferences")
			return
		}
	}
	var dbUser models.User
	if err := h.db.WithContext(r.Context()).First(&dbUser, "id = ?", user.ID).Error; err != nil {
		response.NotFound(w, "User")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, http.StatusOK, toUserResponse(dbUser))
}
