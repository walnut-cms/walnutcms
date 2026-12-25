package admin

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"gorm.io/gorm"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/pagination"
	"github.com/walnut-cms/walnutcms/internal/services"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
)

type transitionContentRequest struct {
	BaseVersionID string     `json:"base_version_id"`
	ScheduledAt   *time.Time `json:"scheduled_at"`
}

func (h *Handler) contentService(request ...*http.Request) *services.ContentService {
	service := services.NewContentService(h.db)
	if len(request) == 0 || request[0] == nil {
		return service
	}
	r := request[0]
	return service.WithContext(r.Context()).WithWebhookEvents(webhookEventContext(r)).
		WithLifecycleChange(func(title, slug string) {
			auditContentEntryName(r.Context(), title, slug)
		})
}

func webhookEventContext(r *http.Request) webhooksvc.EventContext {
	return webhooksvc.EventContext{
		ActorID:       currentUserID(r),
		ActorType:     "user",
		Source:        "admin_api",
		CorrelationID: chimiddleware.GetReqID(r.Context()),
	}
}

func currentRole(r *http.Request) string {
	if siteAccess := middleware.GetSiteAccess(r.Context()); siteAccess != nil && siteAccess.Role != "" {
		return siteAccess.Role
	}
	if user := middleware.GetUser(r.Context()); user != nil {
		return user.Role
	}
	return ""
}

func currentUserID(r *http.Request) string {
	if user := middleware.GetUser(r.Context()); user != nil {
		return user.ID
	}
	return ""
}

func writeContentError(w http.ResponseWriter, r *http.Request, err error, resource string) {
	var conflict *services.ContentVersionConflictError
	var lifecycle *services.ContentLifecycleError
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.NotFound(w, resource)
	case errors.Is(err, services.ErrPublishPermissionRequired):
		response.Error(
			w,
			http.StatusForbidden,
			"publish_permission_required",
			"The content:publish permission is required for this transition",
		)
	case errors.Is(err, services.ErrContentTypeHasEntries):
		response.Error(w, http.StatusConflict, "content_type_has_entries", "Content type has entries and cannot be deleted")
	case errors.Is(err, services.ErrBaseVersionRequired):
		response.ValidationError(w, "base_version_id is required", map[string]interface{}{
			"field": "base_version_id",
		})
	case errors.As(err, &conflict):
		response.ErrorWithDetails(
			w,
			http.StatusConflict,
			"content_version_conflict",
			"This content was changed after you opened it.",
			map[string]interface{}{
				"current_draft_version_id": conflict.CurrentDraftVersionID,
				"current_version_number":   conflict.CurrentVersionNumber,
			},
		)
	case errors.As(err, &lifecycle):
		response.ErrorWithDetails(
			w,
			http.StatusConflict,
			lifecycle.Code,
			lifecycle.Message,
			map[string]interface{}{
				"transition_key": lifecycle.TransitionKey,
			},
		)
	default:
		response.ServiceError(w, r, err, resource+" request failed")
	}
}

func (h *Handler) GetContentTypes(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	contentTypes, err := h.contentService(r).ListContentTypes(site.ID)
	if err != nil {
		response.InternalError(w, "Failed to fetch content types")
		return
	}

	response.JSON(w, http.StatusOK, contentTypes)
}

func (h *Handler) CreateContentType(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var input services.ContentTypeInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}

	contentType, err := h.contentService(r).CreateContentType(site.ID, input)
	if err != nil {
		writeContentError(w, r, err, "Content type")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusCreated, contentType)
}

func (h *Handler) GetContentType(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	contentType, err := h.contentService(r).GetContentType(site.ID, chi.URLParam(r, "typeKey"))
	if err != nil {
		writeContentError(w, r, err, "Content type")
		return
	}

	response.JSON(w, http.StatusOK, contentType)
}

func (h *Handler) UpdateContentType(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var input services.ContentTypeInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	input.Key = chi.URLParam(r, "typeKey")

	contentType, err := h.contentService(r).CreateOrUpdateContentType(site.ID, input, false)
	if err != nil {
		writeContentError(w, r, err, "Content type")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusOK, contentType)
}

func (h *Handler) DeleteContentType(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	if err := h.contentService(r).DeleteContentType(site.ID, chi.URLParam(r, "typeKey")); err != nil {
		writeContentError(w, r, err, "Content type")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.NoContent(w)
}

func (h *Handler) GetWorkflows(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	workflows, err := h.contentService(r).GetWorkflows(site.ID)
	if err != nil {
		response.InternalError(w, "Failed to fetch workflows")
		return
	}

	response.JSON(w, http.StatusOK, workflows)
}

func (h *Handler) UpdateWorkflows(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var inputs []services.WorkflowDefinitionInput
	if !httprequest.DecodeJSON(w, r, &inputs) {
		return
	}

	workflows, err := h.contentService(r).UpsertWorkflows(site.ID, inputs)
	if err != nil {
		writeContentError(w, r, err, "Workflow")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusOK, workflows)
}

func (h *Handler) GetTaxonomies(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	taxonomies, err := h.contentService(r).ListTaxonomies(site.ID)
	if err != nil {
		response.InternalError(w, "Failed to fetch taxonomies")
		return
	}

	response.JSON(w, http.StatusOK, taxonomies)
}

func (h *Handler) CreateTaxonomy(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var input services.TaxonomyInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}

	taxonomy, err := h.contentService(r).CreateOrUpdateTaxonomy(site.ID, input)
	if err != nil {
		writeContentError(w, r, err, "Taxonomy")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusCreated, taxonomy)
}

func (h *Handler) UpdateTaxonomy(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var input services.TaxonomyInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	input.Key = chi.URLParam(r, "taxonomyKey")

	taxonomy, err := h.contentService(r).CreateOrUpdateTaxonomy(site.ID, input)
	if err != nil {
		writeContentError(w, r, err, "Taxonomy")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusOK, taxonomy)
}

func (h *Handler) DeleteTaxonomy(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	if err := h.contentService(r).DeleteTaxonomy(site.ID, chi.URLParam(r, "taxonomyKey")); err != nil {
		writeContentError(w, r, err, "Taxonomy")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.NoContent(w)
}

func (h *Handler) GetTaxonomyTerms(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	query := r.URL.Query()
	limit, offset := pagination.Parse(query, pagination.DefaultLimit, pagination.MaxLimit)
	filters := services.TaxonomyTermFilters{
		Search: query.Get("search"),
		Limit:  limit,
		Offset: offset,
	}
	if ids := query.Get("ids"); ids != "" {
		filters.IDs = strings.Split(ids, ",")
	}

	terms, total, err := h.contentService(r).ListTermsPage(site.ID, chi.URLParam(r, "taxonomyKey"), filters)
	if err != nil {
		writeContentError(w, r, err, "Taxonomy")
		return
	}

	response.Paginated(w, terms, total, limit, offset)
}

func (h *Handler) CreateTaxonomyTerm(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var input services.TaxonomyTermInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}

	term, err := h.contentService(r).CreateTerm(site.ID, chi.URLParam(r, "taxonomyKey"), input)
	if err != nil {
		writeContentError(w, r, err, "Taxonomy term")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusCreated, term)
}

func (h *Handler) UpdateTaxonomyTerm(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var input services.TaxonomyTermInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}

	term, err := h.contentService(r).UpdateTerm(site.ID, chi.URLParam(r, "taxonomyKey"), chi.URLParam(r, "termId"), input)
	if err != nil {
		writeContentError(w, r, err, "Taxonomy term")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusOK, term)
}

func (h *Handler) DeleteTaxonomyTerm(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	if err := h.contentService(r).DeleteTerm(site.ID, chi.URLParam(r, "taxonomyKey"), chi.URLParam(r, "termId")); err != nil {
		writeContentError(w, r, err, "Taxonomy term")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.NoContent(w)
}

// contentPageFilters reads the search, author, sort, and paging parameters
// that both the live and the archived content lists accept.
func contentPageFilters(r *http.Request) services.ContentEntryListFilters {
	query := r.URL.Query()
	limit, offset := pagination.Parse(query, 20, pagination.MaxLimit)
	return services.ContentEntryListFilters{
		Search: strings.TrimSpace(query.Get("search")),
		Author: strings.TrimSpace(query.Get("author")),
		Sort:   strings.TrimSpace(query.Get("sort")),
		Limit:  limit,
		Offset: offset,
	}
}

func (h *Handler) GetContentEntries(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	// The archive spans every locale and has no workflow stage, so only the
	// live list filters by them.
	filters := contentPageFilters(r)
	filters.Locale = strings.TrimSpace(r.URL.Query().Get("locale"))
	filters.Stage = strings.TrimSpace(r.URL.Query().Get("stage"))
	entries, total, err := h.contentService(r).ListContentEntries(site.ID, chi.URLParam(r, "typeKey"), filters)
	if err != nil {
		writeContentError(w, r, err, "Content")
		return
	}

	response.Paginated(w, entries, total, filters.Limit, filters.Offset)
}

// auditContentEntryName names the entry in the request's audit record, so the
// activity feed says which entry an event was about instead of only "content".
// The slug names an entry without a title.
func auditContentEntryName(ctx context.Context, title, slug string) {
	values := make(map[string]interface{}, 2)
	if title != "" {
		values["title"] = title
	}
	if slug != "" {
		values["slug"] = slug
	}
	if len(values) > 0 {
		middleware.AddMutationAuditValues(ctx, values)
	}
}

func auditContentEntryTitle(r *http.Request, entry *services.ContentEntryDetail) {
	if entry != nil {
		auditContentEntryName(r.Context(), entry.Entry.DisplayTitle, entry.Entry.Slug)
	}
}

func (h *Handler) CreateContentEntry(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var input services.ContentEntryInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}

	// A translation inherits the source entry's shared values, so starting one
	// takes the permission to read the source.
	if strings.TrimSpace(input.TranslationOf) != "" && !middleware.HasPermission(currentRole(r), middleware.PermViewContent) {
		response.Forbidden(w, "Translating an entry requires permission to view content")
		return
	}

	entry, err := h.contentService(r).CreateContentEntry(site.ID, chi.URLParam(r, "typeKey"), currentUserID(r), input)
	if err != nil {
		writeContentError(w, r, err, "Content")
		return
	}

	auditContentEntryTitle(r, entry)
	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusCreated, entry)
}

func (h *Handler) GetContentEntry(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	service := h.contentService(r)
	entry, err := service.GetContentEntry(site.ID, chi.URLParam(r, "typeKey"), chi.URLParam(r, "entryId"))
	if err != nil {
		writeContentError(w, r, err, "Content")
		return
	}
	availability, err := service.PreviewAvailabilityFor(site.ID, entry.ContentType)
	if err != nil {
		writeContentError(w, r, err, "Content")
		return
	}
	entry.Preview = &availability

	response.JSON(w, http.StatusOK, entry)
}

func (h *Handler) UpdateContentEntry(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var input services.ContentEntryInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}

	entry, err := h.contentService(r).UpdateContentEntry(site.ID, chi.URLParam(r, "typeKey"), chi.URLParam(r, "entryId"), currentUserID(r), input)
	if err != nil {
		writeContentError(w, r, err, "Content")
		return
	}

	auditContentEntryTitle(r, entry)
	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusOK, entry)
}

func (h *Handler) DeleteContentEntry(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	mayDeleteUsed := middleware.HasPermission(currentRole(r), middleware.PermDeleteUsedContent)
	if err := h.contentService(r).DeleteContentEntry(site.ID, chi.URLParam(r, "typeKey"), chi.URLParam(r, "entryId"), mayDeleteUsed); err != nil {
		if !writeInUse(w, err, errCodeContentInUse, "Your role cannot delete an entry that other entries point at") {
			writeContentError(w, r, err, "Content")
		}
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.NoContent(w)
}

func (h *Handler) TransitionContentEntry(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var request transitionContentRequest
	if !httprequest.DecodeOptionalJSON(w, r, &request) {
		return
	}

	entry, err := h.contentService(r).TransitionContentEntry(
		site.ID,
		chi.URLParam(r, "typeKey"),
		chi.URLParam(r, "entryId"),
		chi.URLParam(r, "transitionKey"),
		currentUserID(r),
		currentRole(r),
		middleware.HasPermission(currentRole(r), middleware.PermPublishContent),
		request.BaseVersionID,
		request.ScheduledAt,
	)
	if err != nil {
		writeContentError(w, r, err, "Content")
		return
	}

	auditContentEntryTitle(r, entry)
	// The stage the entry reached lets the activity feed tell a publish from
	// other workflow steps.
	middleware.AddMutationAuditValues(r.Context(), map[string]interface{}{"stage": entry.Entry.CurrentStageKey})
	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusOK, entry)
}

func (h *Handler) ListContentVersions(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	limit, offset := pagination.Parse(r.URL.Query(), 20, 100)
	versions, total, err := h.contentService(r).ListVersions(site.ID, chi.URLParam(r, "typeKey"), chi.URLParam(r, "entryId"), limit, offset)
	if err != nil {
		writeContentError(w, r, err, "Version")
		return
	}

	response.Paginated(w, versions, total, limit, offset)
}

func (h *Handler) CompareContentVersions(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	baseVersionID := strings.TrimSpace(r.URL.Query().Get("base_version_id"))
	targetVersionID := strings.TrimSpace(r.URL.Query().Get("target_version_id"))
	if baseVersionID == "" || targetVersionID == "" {
		response.BadRequest(w, "base_version_id and target_version_id are required")
		return
	}

	comparison, err := h.contentService(r).CompareVersions(site.ID, chi.URLParam(r, "typeKey"), chi.URLParam(r, "entryId"), baseVersionID, targetVersionID)
	if err != nil {
		writeContentError(w, r, err, "Version")
		return
	}

	response.JSON(w, http.StatusOK, comparison)
}

func (h *Handler) RestoreContentVersion(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	entry, err := h.contentService(r).RestoreVersion(site.ID, chi.URLParam(r, "typeKey"), chi.URLParam(r, "entryId"), chi.URLParam(r, "versionId"), currentUserID(r))
	if err != nil {
		writeContentError(w, r, err, "Version")
		return
	}

	auditContentEntryTitle(r, entry)
	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusOK, entry)
}

func (h *Handler) ArchiveContentEntry(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	if err := h.contentService(r).ArchiveContentEntry(site.ID, chi.URLParam(r, "typeKey"), chi.URLParam(r, "entryId")); err != nil {
		writeContentError(w, r, err, "Content")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.NoContent(w)
}

func (h *Handler) RestoreArchivedContentEntry(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	if err := h.contentService(r).RestoreArchivedContentEntry(site.ID, chi.URLParam(r, "typeKey"), chi.URLParam(r, "entryId"), currentUserID(r)); err != nil {
		writeContentError(w, r, err, "Content")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.NoContent(w)
}

func (h *Handler) GetArchivedContentEntries(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	filters := contentPageFilters(r)
	typeKey := r.URL.Query().Get("type")
	entries, total, err := h.contentService(r).ListArchivedEntries(site.ID, typeKey, filters)
	if err != nil {
		writeContentError(w, r, err, "Content")
		return
	}

	response.Paginated(w, entries, total, filters.Limit, filters.Offset)
}

func (h *Handler) GetContentDashboard(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	result, err := h.contentService(r).ContentDashboard(site.ID, currentUserID(r))
	if err != nil {
		response.InternalError(w, "Failed to load dashboard")
		return
	}
	response.JSON(w, http.StatusOK, result)
}

func (h *Handler) GetContentStats(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	result, err := h.contentService(r).ContentStats(site.ID, chi.URLParam(r, "typeKey"), strings.TrimSpace(r.URL.Query().Get("locale")))
	if err != nil {
		writeContentError(w, r, err, "Content")
		return
	}
	response.JSON(w, http.StatusOK, result)
}
