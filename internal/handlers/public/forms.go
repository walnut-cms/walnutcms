package public

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/security/clientip"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func (h *Handler) SubmitForm(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var payload map[string]interface{}
	if !httprequest.DecodeJSON(w, r, &payload) {
		return
	}

	meta := map[string]interface{}{
		"ip":           clientip.FromRequest(r),
		"user_agent":   r.UserAgent(),
		"referer":      r.Referer(),
		"origin":       r.Header.Get("Origin"),
		"submitted_at": time.Now().UTC().Format(time.RFC3339),
	}

	result, err := services.SubmitPublicForm(site.ID, chi.URLParam(r, "formId"), r.URL.Query().Get("locale"), payload, meta)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(w, "Form")
			return
		}
		if errors.Is(err, services.ErrFormClosed) {
			response.Forbidden(w, "Form is not accepting submissions")
			return
		}
		var fieldErr *services.FormValidationError
		if errors.As(err, &fieldErr) {
			details := map[string]interface{}{"reason": fieldErr.Reason}
			if fieldErr.Field != "" {
				details["field"] = fieldErr.Field
			}
			response.ErrorWithDetails(w, http.StatusUnprocessableEntity, "validation_error", err.Error(), details)
			return
		}
		if errors.Is(err, services.ErrFormValidation) {
			response.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
			return
		}
		response.ServiceError(w, r, err, "Failed to submit form")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(result)
}

// GetForm returns a form's fields with labels in the requested locale, so a
// frontend can render it without hardcoding them.
func (h *Handler) GetForm(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	query := r.URL.Query()
	noFallback, ok := parseFallback(w, query.Get("fallback"))
	if !ok {
		return
	}
	definition, err := services.GetPublicFormDefinition(h.db.WithContext(r.Context()), site.ID, chi.URLParam(r, "formId"), strings.TrimSpace(query.Get("locale")), noFallback)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(w, "Form")
			return
		}
		response.ServiceError(w, r, err, "Failed to load form")
		return
	}
	response.JSON(w, http.StatusOK, definition)
}
