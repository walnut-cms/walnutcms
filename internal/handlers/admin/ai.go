package admin

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func (h *Handler) GenerateAI(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}

	var input services.AIGenerateRequest
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	if input.TypeKey == "" {
		response.BadRequest(w, "type_key is required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 300*time.Second)
	defer cancel()

	result, err := services.NewAIGenerationService(h.db).Generate(ctx, site.ID, input)
	if err != nil {
		writeAIError(w, r, err, "AI generation failed")
		return
	}

	response.JSON(w, http.StatusOK, result)
}

func writeAIError(w http.ResponseWriter, r *http.Request, err error, internalMessage string) {
	var validationErr services.AIValidationError
	switch {
	case errors.Is(err, services.ErrAIUnavailable):
		response.Error(w, http.StatusServiceUnavailable, "ai_unavailable", "OpenAI generation is not enabled or configured")
	case errors.Is(err, context.DeadlineExceeded):
		logAIFailure(r, "ai_timeout", err)
		response.Error(w, http.StatusGatewayTimeout, "ai_timeout", "The AI provider took too long to answer")
	case errors.Is(err, services.ErrAIUpstream):
		logAIFailure(r, "ai_upstream_error", err)
		response.Error(w, http.StatusBadGateway, "ai_upstream_error", "The AI provider request failed")
	case errors.As(err, &validationErr):
		response.ValidationError(w, err.Error(), nil)
	default:
		if _, ok := apperror.As(err); ok || errors.Is(err, gorm.ErrRecordNotFound) {
			writeContentError(w, r, err, "Content type")
			return
		}
		response.ServiceError(w, r, err, internalMessage)
	}
}

// logAIFailure records why a provider call failed. The response leaves it out.
func logAIFailure(r *http.Request, event string, err error) {
	slog.WarnContext(r.Context(), "AI provider request failed", "event", event, "request_id", chimiddleware.GetReqID(r.Context()), "error", err.Error())
}

// TranslateAI translates an entry document for the editor to review. It
// saves nothing.
func (h *Handler) TranslateAI(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	var input services.AITranslateRequest
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	if input.TypeKey == "" {
		response.BadRequest(w, "type_key is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 300*time.Second)
	defer cancel()
	result, err := services.NewAITranslationService(h.db.WithContext(r.Context())).TranslateEntry(ctx, site.ID, input)
	if err != nil {
		writeAIError(w, r, err, "AI translation failed")
		return
	}
	response.JSON(w, http.StatusOK, result)
}

func (h *Handler) TranslateAIStrings(w http.ResponseWriter, r *http.Request) {
	site, err := h.getSiteFromPath(r)
	if err != nil {
		response.NotFound(w, "Site")
		return
	}
	var input services.AITranslateStringsRequest
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	result, err := services.NewAITranslationService(h.db.WithContext(r.Context())).TranslateStrings(ctx, site.ID, input)
	if err != nil {
		writeAIError(w, r, err, "AI translation failed")
		return
	}
	response.JSON(w, http.StatusOK, result)
}
