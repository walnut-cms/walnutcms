package admin

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pagination"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// validateHoneypotSetting rejects a honeypot_field that collides with a real
// schema field key: submissions delete the honeypot key before validation, so
// a collision would silently swallow that field's value.
func validateHoneypotSetting(settings map[string]interface{}, schema *services.FormSchema) error {
	honeypot, _ := settings["honeypot_field"].(string)
	if honeypot == "" || schema == nil {
		return nil
	}
	for _, field := range schema.Fields {
		if field.Key == honeypot {
			return errors.New("honeypot_field must not match a form field key")
		}
	}
	return nil
}

type CreateFormRequest struct {
	Name        string                 `json:"name"`
	Slug        string                 `json:"slug"`
	Description string                 `json:"description"`
	IsActive    *bool                  `json:"is_active"`
	Schema      map[string]interface{} `json:"schema"`
	Settings    map[string]interface{} `json:"settings"`
	Email       *services.FormEmail    `json:"email"`
}

type UpdateFormRequest struct {
	Name        *string                 `json:"name"`
	Slug        *string                 `json:"slug"`
	Description *string                 `json:"description"`
	IsActive    *bool                   `json:"is_active"`
	Schema      *map[string]interface{} `json:"schema"`
	Settings    *map[string]interface{} `json:"settings"`
	// Email replaces the form's email settings. Omitting it keeps them.
	Email *services.FormEmail `json:"email"`
}

type FormWithStats struct {
	models.Form
	ResponseCount int64 `json:"response_count"`
	UnreadCount   int64 `json:"unread_count"`
	// Email is present only for people who may manage forms, because it names
	// who gets the responses.
	Email *services.FormEmail `json:"email,omitempty"`
}

type formWithEmail struct {
	models.Form
	Email *services.FormEmail `json:"email"`
}

type formResponseCounts struct {
	FormID uuid.UUID
	Total  int64
	Unread int64
}

// loadFormResponseCounts returns the total and unread response counts for the
// given forms of one site in a single grouped query. Forms with no responses
// are absent from the map.
func (h *Handler) loadFormResponseCounts(siteID string, formIDs []uuid.UUID) (map[uuid.UUID]formResponseCounts, error) {
	counts := make(map[uuid.UUID]formResponseCounts, len(formIDs))
	if len(formIDs) == 0 {
		return counts, nil
	}
	var rows []formResponseCounts
	if err := h.db.Model(&models.FormResponse{}).
		Select("form_id, COUNT(*) AS total, COUNT(*) FILTER (WHERE read_at IS NULL) AS unread").
		Where("site_id = ? AND form_id IN ?", siteID, formIDs).
		Group("form_id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		counts[row.FormID] = row
	}
	return counts, nil
}

func formWithStats(form models.Form, counts map[uuid.UUID]formResponseCounts) FormWithStats {
	count := counts[form.ID]
	return FormWithStats{
		Form:          form,
		ResponseCount: count.Total,
		UnreadCount:   count.Unread,
	}
}

func (h *Handler) GetForms(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var forms []models.Form
	if err := h.db.Where("site_id = ?", site.ID).Order("created_at DESC").Find(&forms).Error; err != nil {
		response.InternalError(w, "Failed to fetch forms")
		return
	}

	formIDs := make([]uuid.UUID, len(forms))
	for i, form := range forms {
		formIDs[i] = form.ID
	}
	counts, err := h.loadFormResponseCounts(site.ID, formIDs)
	if err != nil {
		response.InternalError(w, "Failed to count form responses")
		return
	}

	result := make([]FormWithStats, len(forms))
	for i, form := range forms {
		result[i] = formWithStats(form, counts)
	}

	response.JSON(w, http.StatusOK, result)
}

func (h *Handler) GetForm(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	formID := chi.URLParam(r, "formId")

	var form models.Form
	if err := h.db.First(&form, "id = ? AND site_id = ?", formID, site.ID).Error; err != nil {
		response.NotFound(w, "Form")
		return
	}

	counts, err := h.loadFormResponseCounts(site.ID, []uuid.UUID{form.ID})
	if err != nil {
		response.InternalError(w, "Failed to count form responses")
		return
	}

	result := formWithStats(form, counts)
	if access := middleware.GetSiteAccess(r.Context()); access != nil && middleware.HasPermission(access.Role, middleware.PermManageForms) {
		if result.Email, err = services.LoadFormEmail(h.db.WithContext(r.Context()), form.ID); err != nil {
			response.InternalError(w, "Failed to load the form's email settings")
			return
		}
	}

	response.JSON(w, http.StatusOK, result)
}

func (h *Handler) CreateForm(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var req CreateFormRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if req.Name == "" {
		response.ValidationError(w, "name is required", nil)
		return
	}

	slug := req.Slug
	if slug == "" {
		slug = generateFormSlug(req.Name)
	}

	schema, err := services.ParseFormSchema(req.Schema)
	if err == nil {
		err = services.ValidateFormSchema(schema)
	}
	if err != nil {
		response.ValidationError(w, err.Error(), nil)
		return
	}
	normalizedSchema, err := schema.ToJSONMap()
	if err != nil {
		response.InternalError(w, "Failed to process form schema")
		return
	}

	if req.Settings == nil {
		req.Settings = make(map[string]interface{})
	}
	if err := validateHoneypotSetting(req.Settings, schema); err != nil {
		response.ValidationError(w, err.Error(), nil)
		return
	}

	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	form := models.Form{
		SiteID:      site.ID,
		Name:        req.Name,
		Slug:        slug,
		Description: req.Description,
		IsActive:    isActive,
		Schema:      normalizedSchema,
		Settings:    models.JSONMap(req.Settings),
	}

	if req.Email != nil {
		if err := req.Email.Normalize(h.db, schema); err != nil {
			response.ServiceError(w, r, err, "Failed to check the form's email settings")
			return
		}
	}
	email, err := h.saveForm(&form, req.Email, func(tx *gorm.DB) error { return tx.Create(&form).Error })
	if err != nil {
		response.InternalError(w, "Failed to create form")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusCreated, formWithEmail{Form: form, Email: email})
}

func (h *Handler) UpdateForm(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	formID := chi.URLParam(r, "formId")

	var form models.Form
	if err := h.db.First(&form, "id = ? AND site_id = ?", formID, site.ID).Error; err != nil {
		response.NotFound(w, "Form")
		return
	}

	var req UpdateFormRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if req.Name != nil {
		form.Name = *req.Name
	}
	if req.Slug != nil {
		form.Slug = *req.Slug
	}
	if req.Description != nil {
		form.Description = *req.Description
	}
	if req.IsActive != nil {
		form.IsActive = *req.IsActive
	}
	if req.Schema != nil {
		schema, err := services.ParseFormSchema(*req.Schema)
		if err == nil {
			err = services.ValidateFormSchema(schema)
		}
		if err != nil {
			response.ValidationError(w, err.Error(), nil)
			return
		}
		normalizedSchema, err := schema.ToJSONMap()
		if err != nil {
			response.InternalError(w, "Failed to process form schema")
			return
		}
		form.Schema = normalizedSchema
	}
	if req.Settings != nil {
		form.Settings = models.JSONMap(*req.Settings)
	}

	// Re-validate the honeypot setting against the (possibly updated) schema so
	// a honeypot field can never shadow a real form field.
	finalSchema, err := services.ParseFormSchema(form.Schema)
	if err == nil {
		err = validateHoneypotSetting(form.Settings, finalSchema)
	}
	if err != nil {
		response.ValidationError(w, err.Error(), nil)
		return
	}

	if req.Email != nil {
		err = req.Email.Normalize(h.db, finalSchema)
	} else if req.Schema != nil {
		// Removing a field the stored settings use would break the emails
		// without a word.
		var stored *services.FormEmail
		if stored, err = services.LoadFormEmail(h.db, form.ID); err == nil {
			err = stored.CheckFields(finalSchema)
		}
	}
	if err != nil {
		response.ServiceError(w, r, err, "Failed to check the form's email settings")
		return
	}

	form.UpdatedAt = time.Now()

	email, err := h.saveForm(&form, req.Email, func(tx *gorm.DB) error { return tx.Save(&form).Error })
	if err != nil {
		response.InternalError(w, "Failed to update form")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.JSON(w, http.StatusOK, formWithEmail{Form: form, Email: email})
}

// saveForm writes the form and, when given, its email settings together. It
// returns the settings the form has afterwards.
func (h *Handler) saveForm(form *models.Form, email *services.FormEmail, write func(*gorm.DB) error) (*services.FormEmail, error) {
	var stored *services.FormEmail
	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := write(tx); err != nil {
			return err
		}
		if email != nil {
			if err := services.SaveFormEmail(tx, form.ID, email); err != nil {
				return err
			}
		}
		var err error
		stored, err = services.LoadFormEmail(tx, form.ID)
		return err
	})
	return stored, err
}

func (h *Handler) DeleteForm(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	formID := chi.URLParam(r, "formId")

	var form models.Form
	if err := h.db.First(&form, "id = ? AND site_id = ?", formID, site.ID).Error; err != nil {
		response.NotFound(w, "Form")
		return
	}

	if err := h.db.Delete(&form).Error; err != nil {
		response.InternalError(w, "Failed to delete form")
		return
	}

	middleware.InvalidateSiteResponseCache(site.ID)
	response.NoContent(w)
}

func (h *Handler) GetFormResponses(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	formID := chi.URLParam(r, "formId")

	var form models.Form
	if err := h.db.First(&form, "id = ? AND site_id = ?", formID, site.ID).Error; err != nil {
		response.NotFound(w, "Form")
		return
	}

	search := r.URL.Query().Get("search")
	status := r.URL.Query().Get("status")

	limit, offset := pagination.Parse(r.URL.Query(), 20, 100)

	query := h.db.Model(&models.FormResponse{}).Where("form_id = ? AND site_id = ?", formID, site.ID)

	switch status {
	case "":
	case "unread":
		query = query.Where("read_at IS NULL")
	case "read":
		query = query.Where("read_at IS NOT NULL")
	default:
		response.BadRequest(w, "status must be read or unread")
		return
	}

	if search != "" {
		query = query.Where("payload::text ILIKE ?", "%"+search+"%")
	}
	if locale := strings.TrimSpace(r.URL.Query().Get("locale")); locale != "" {
		query = query.Where("locale_code = ?", locale)
	}

	var total int64
	query.Count(&total)

	var responses []models.FormResponse
	if err := query.Order("submitted_at DESC").Limit(limit).Offset(offset).Find(&responses).Error; err != nil {
		response.InternalError(w, "Failed to fetch responses")
		return
	}

	response.Paginated(w, responses, total, limit, offset)
}

// GetFormResponse returns one response, so a link in an email can open it
// wherever it sits in the list by then.
func (h *Handler) GetFormResponse(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	var formResponse models.FormResponse
	err = h.db.WithContext(r.Context()).
		First(&formResponse, "id = ? AND form_id = ? AND site_id = ?", chi.URLParam(r, "responseId"), chi.URLParam(r, "formId"), site.ID).Error
	if err != nil {
		response.NotFound(w, "Response")
		return
	}
	response.JSON(w, http.StatusOK, formResponse)
}

func (h *Handler) DeleteFormResponse(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	formID := chi.URLParam(r, "formId")
	responseID := chi.URLParam(r, "responseId")

	result := h.db.Where("id = ? AND form_id = ? AND site_id = ?", responseID, formID, site.ID).Delete(&models.FormResponse{})
	if result.Error != nil {
		response.InternalError(w, "Failed to delete response")
		return
	}

	if result.RowsAffected == 0 {
		response.NotFound(w, "Response")
		return
	}

	response.NoContent(w)
}

type BulkDeleteResponsesRequest struct {
	IDs []string `json:"ids"`
}

func (h *Handler) BulkDeleteFormResponses(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	formID := chi.URLParam(r, "formId")

	var req BulkDeleteResponsesRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	uuids, ok := parseResponseIDs(w, req.IDs)
	if !ok {
		return
	}

	var deleted []models.FormResponse
	result := h.db.Clauses(database.ReturningID).
		Where("id IN ? AND form_id = ? AND site_id = ?", uuids, formID, site.ID).Delete(&deleted)
	if result.Error != nil {
		response.InternalError(w, "Failed to delete responses")
		return
	}

	middleware.AddMutationAuditValues(r.Context(), map[string]interface{}{"entity_ids": formResponseIDs(deleted)})
	middleware.InvalidateSiteResponseCache(site.ID)

	response.JSON(w, http.StatusOK, map[string]int64{"deleted": result.RowsAffected})
}

func formResponseIDs(responses []models.FormResponse) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(responses))
	for _, item := range responses {
		ids = append(ids, item.ID)
	}
	return ids
}

// parseResponseIDs parses the response IDs of a bulk request, skipping
// malformed ones. It writes a 400 and returns false when none are usable.
func parseResponseIDs(w http.ResponseWriter, ids []string) ([]uuid.UUID, bool) {
	if len(ids) == 0 {
		response.BadRequest(w, "No response IDs provided")
		return nil, false
	}

	uuids := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		uid, err := uuid.Parse(id)
		if err != nil {
			continue
		}
		uuids = append(uuids, uid)
	}

	if len(uuids) == 0 {
		response.BadRequest(w, "No valid response IDs provided")
		return nil, false
	}
	return uuids, true
}

// SetFormResponsesReadRequest marks responses read or unread. Set either IDs,
// or All to apply the change to every response of the form. Read is a pointer
// so a request that leaves it out is rejected instead of meaning "unread".
type SetFormResponsesReadRequest struct {
	IDs  []string `json:"ids"`
	All  bool     `json:"all"`
	Read *bool    `json:"read"`
}

// SetFormResponsesRead marks form responses read or unread. Read state is
// shared by the team, and marking an already read response read keeps the time
// it was first read.
func (h *Handler) SetFormResponsesRead(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	formID := chi.URLParam(r, "formId")

	var form models.Form
	if err := h.db.First(&form, "id = ? AND site_id = ?", formID, site.ID).Error; err != nil {
		response.NotFound(w, "Form")
		return
	}

	var req SetFormResponsesReadRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	if req.Read == nil {
		response.BadRequest(w, "read is required")
		return
	}

	var updated []models.FormResponse
	query := h.db.Model(&updated).Where("form_id = ? AND site_id = ?", form.ID, site.ID)
	switch {
	case req.All && len(req.IDs) > 0:
		response.BadRequest(w, "Set either ids or all, not both")
		return
	case req.All:
	default:
		uuids, ok := parseResponseIDs(w, req.IDs)
		if !ok {
			return
		}
		query = query.Clauses(database.ReturningID).Where("id IN ?", uuids)
	}

	var result *gorm.DB
	if *req.Read {
		result = query.Where("read_at IS NULL").Update("read_at", time.Now().UTC())
	} else {
		result = query.Where("read_at IS NOT NULL").Update("read_at", nil)
	}
	if result.Error != nil {
		response.InternalError(w, "Failed to update responses")
		return
	}

	// Marking every response can touch thousands, so it is not listed by ID.
	auditValues := map[string]interface{}{"read": *req.Read, "all": req.All}
	if !req.All {
		auditValues["entity_ids"] = formResponseIDs(updated)
	}
	middleware.AddMutationAuditValues(r.Context(), auditValues)
	response.JSON(w, http.StatusOK, map[string]int64{"updated": result.RowsAffected})
}

func generateFormSlug(name string) string {
	slug := make([]rune, 0, len(name))
	for i, r := range name {
		if r >= 'a' && r <= 'z' {
			slug = append(slug, r)
		} else if r >= 'A' && r <= 'Z' {
			slug = append(slug, r+('a'-'A'))
		} else if r >= '0' && r <= '9' {
			slug = append(slug, r)
		} else if r == ' ' || r == '-' || r == '_' {
			if i > 0 && len(slug) > 0 && slug[len(slug)-1] != '-' {
				slug = append(slug, '-')
			}
		}
	}

	if len(slug) > 50 {
		slug = slug[:50]
	}

	if len(slug) > 0 && slug[len(slug)-1] == '-' {
		slug = slug[:len(slug)-1]
	}

	if len(slug) == 0 {
		return "form"
	}

	return string(slug)
}
