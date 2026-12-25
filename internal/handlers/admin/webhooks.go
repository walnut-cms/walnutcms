package admin

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/walnut-cms/walnutcms/internal/database"
	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/pagination"
	"github.com/walnut-cms/walnutcms/internal/services/webhooks"
)

func (h *Handler) webhookService() *webhooks.Service {
	return webhooks.NewService(h.db)
}

func (h *Handler) GetWebhookMetadata(w http.ResponseWriter, _ *http.Request) {
	response.JSON(w, http.StatusOK, h.webhookService().Metadata())
}

func (h *Handler) GetWebhookStats(w http.ResponseWriter, r *http.Request) {
	stats, err := h.webhookService().SiteStats(chi.URLParam(r, "site"))
	if err != nil {
		response.InternalError(w, "Failed to load webhook statistics")
		return
	}
	response.JSON(w, http.StatusOK, stats)
}

func (h *Handler) ListWebhooks(w http.ResponseWriter, r *http.Request) {
	limit, offset := pagination.Parse(r.URL.Query(), 20, 100)
	items, total, err := h.webhookService().List(
		chi.URLParam(r, "site"), r.URL.Query().Get("search"), r.URL.Query().Get("status"),
		r.URL.Query().Get("health"), limit, offset,
	)
	if err != nil {
		response.ServiceError(w, r, err, "Failed to load webhooks")
		return
	}
	response.Paginated(w, items, total, limit, offset)
}

func (h *Handler) CreateWebhook(w http.ResponseWriter, r *http.Request) {
	var input webhooks.EndpointInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	result, err := h.webhookService().Create(chi.URLParam(r, "site"), currentUserID(r), input)
	if err != nil {
		writeWebhookError(w, r, err)
		return
	}
	auditLog(r, "create", "webhook", result.Endpoint.ID, chi.URLParam(r, "site"), nil, map[string]interface{}{
		"name": result.Endpoint.Name, "status": result.Endpoint.Status, "event_types": result.Endpoint.EventTypes,
	})
	response.JSON(w, http.StatusCreated, result)
}

func (h *Handler) GetWebhook(w http.ResponseWriter, r *http.Request) {
	item, err := h.webhookService().Get(chi.URLParam(r, "site"), chi.URLParam(r, "webhookId"))
	if err != nil {
		writeWebhookError(w, r, err)
		return
	}
	response.JSON(w, http.StatusOK, item)
}

func (h *Handler) UpdateWebhook(w http.ResponseWriter, r *http.Request) {
	var input webhooks.EndpointInput
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	item, err := h.webhookService().Update(
		chi.URLParam(r, "site"), chi.URLParam(r, "webhookId"), currentUserID(r), input,
	)
	if err != nil {
		writeWebhookError(w, r, err)
		return
	}
	auditLog(r, "update", "webhook", item.ID, chi.URLParam(r, "site"), nil, map[string]interface{}{
		"name": item.Name, "status": item.Status, "event_types": item.EventTypes,
	})
	response.JSON(w, http.StatusOK, item)
}

func (h *Handler) DeleteWebhook(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "webhookId")
	if err := h.webhookService().Delete(chi.URLParam(r, "site"), id); err != nil {
		writeWebhookError(w, r, err)
		return
	}
	auditLog(r, "delete", "webhook", id, chi.URLParam(r, "site"), nil, nil)
	response.NoContent(w)
}

func (h *Handler) PauseWebhook(w http.ResponseWriter, r *http.Request) {
	h.setWebhookStatus(w, r, "paused")
}

func (h *Handler) ResumeWebhook(w http.ResponseWriter, r *http.Request) {
	h.setWebhookStatus(w, r, "active")
}

func (h *Handler) setWebhookStatus(w http.ResponseWriter, r *http.Request, status string) {
	item, err := h.webhookService().SetStatus(
		chi.URLParam(r, "site"), chi.URLParam(r, "webhookId"), status, currentUserID(r),
	)
	if err != nil {
		writeWebhookError(w, r, err)
		return
	}
	action := "pause"
	if status == "active" {
		action = "resume"
	}
	auditLog(r, action, "webhook", item.ID, chi.URLParam(r, "site"), nil, map[string]interface{}{"status": status})
	response.JSON(w, http.StatusOK, item)
}

func (h *Handler) RotateWebhookSecret(w http.ResponseWriter, r *http.Request) {
	result, err := h.webhookService().RotateSecret(
		chi.URLParam(r, "site"), chi.URLParam(r, "webhookId"), currentUserID(r),
	)
	if err != nil {
		writeWebhookError(w, r, err)
		return
	}
	auditLog(r, "rotate_secret", "webhook", chi.URLParam(r, "webhookId"), chi.URLParam(r, "site"), nil, map[string]interface{}{
		"previous_secret_valid_until": result.PreviousSecretValidUntil,
	})
	response.JSON(w, http.StatusOK, result)
}

func (h *Handler) TestWebhook(w http.ResponseWriter, r *http.Request) {
	var input struct {
		EventType string `json:"event_type"`
	}
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	delivery, err := h.webhookService().CreateTestDelivery(chi.URLParam(r, "site"), chi.URLParam(r, "webhookId"), input.EventType)
	if err != nil {
		writeWebhookError(w, r, err)
		return
	}
	auditLog(r, "test", "webhook", chi.URLParam(r, "webhookId"), chi.URLParam(r, "site"), nil, map[string]interface{}{
		"delivery_id": delivery.ID.String(), "event_type": input.EventType,
	})
	response.JSON(w, http.StatusAccepted, map[string]interface{}{"delivery_id": delivery.ID.String(), "status": delivery.Status})
}

func (h *Handler) ListWebhookDeliveries(w http.ResponseWriter, r *http.Request) {
	limit, offset := pagination.Parse(r.URL.Query(), 20, 100)
	var test *bool
	if raw := strings.TrimSpace(r.URL.Query().Get("test")); raw != "" {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			response.BadRequest(w, "test must be true or false")
			return
		}
		test = &value
	}
	items, total, err := h.webhookService().ListDeliveries(
		chi.URLParam(r, "site"), chi.URLParam(r, "webhookId"), r.URL.Query().Get("status"), test, limit, offset,
	)
	if err != nil {
		writeWebhookError(w, r, err)
		return
	}
	response.Paginated(w, items, total, limit, offset)
}

func (h *Handler) GetWebhookDelivery(w http.ResponseWriter, r *http.Request) {
	includePayload := middleware.HasPermission(currentRole(r), middleware.PermViewWebhookPayloads)
	item, err := h.webhookService().GetDelivery(
		chi.URLParam(r, "site"), chi.URLParam(r, "webhookId"), chi.URLParam(r, "deliveryId"), includePayload,
	)
	if err != nil {
		writeWebhookError(w, r, err)
		return
	}
	if includePayload {
		auditLog(r, "view_payload", "webhook_delivery", chi.URLParam(r, "deliveryId"), chi.URLParam(r, "site"), nil, map[string]interface{}{
			"webhook_id": chi.URLParam(r, "webhookId"),
		})
	}
	response.JSON(w, http.StatusOK, item)
}

func (h *Handler) ReplayWebhookDelivery(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Reason string `json:"reason"`
	}
	if !httprequest.DecodeJSON(w, r, &input) {
		return
	}
	input.Reason = strings.TrimSpace(input.Reason)
	if len(input.Reason) < 3 || len(input.Reason) > 500 {
		response.BadRequest(w, "reason must contain 3 to 500 characters")
		return
	}
	delivery, err := h.webhookService().Replay(
		chi.URLParam(r, "site"), chi.URLParam(r, "webhookId"), chi.URLParam(r, "deliveryId"),
	)
	if err != nil {
		writeWebhookError(w, r, err)
		return
	}
	auditLog(r, "replay", "webhook_delivery", delivery.ID.String(), chi.URLParam(r, "site"), nil, map[string]interface{}{
		"source_delivery_id": chi.URLParam(r, "deliveryId"), "reason": input.Reason,
	})
	response.JSON(w, http.StatusAccepted, map[string]interface{}{"delivery_id": delivery.ID.String(), "status": delivery.Status})
}

func writeWebhookError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, webhooks.ErrNotFound):
		response.NotFound(w, "Webhook")
	case database.IsUniqueViolation(err):
		response.Conflict(w, "A webhook with that name already exists")
	default:
		response.ServiceError(w, r, err, "Webhook request failed")
	}
}
