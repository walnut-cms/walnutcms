package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/security/clientip"
	"github.com/walnut-cms/walnutcms/internal/services"
)

const mutationAuditContextKey contextKey = "mutation_audit"

type mutationAuditState struct {
	recorded bool
	values   map[string]interface{}
}

type auditStatusWriter struct {
	http.ResponseWriter
	statusCode int
}

func (w *auditStatusWriter) WriteHeader(statusCode int) {
	w.statusCode = statusCode
	w.ResponseWriter.WriteHeader(statusCode)
}

func (w *auditStatusWriter) Write(data []byte) (int, error) {
	if w.statusCode == 0 {
		w.statusCode = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func AdminMutationAudit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isMutationMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}

		state := &mutationAuditState{}
		ctx := context.WithValue(r.Context(), mutationAuditContextKey, state)
		recorder := &auditStatusWriter{ResponseWriter: w, statusCode: http.StatusOK}
		next.ServeHTTP(recorder, r.WithContext(ctx))
		if state.recorded {
			return
		}

		user := GetUser(ctx)
		if user == nil {
			return
		}
		route := chi.RouteContext(ctx).RoutePattern()
		siteID := auditSiteID(r)
		values := map[string]interface{}{
			"method":     r.Method,
			"path":       r.URL.Path,
			"route":      route,
			"status":     recorder.statusCode,
			"succeeded":  recorder.statusCode < http.StatusBadRequest,
			"request_id": chimiddleware.GetReqID(ctx),
			"session_id": user.SessionID,
		}
		for key, value := range state.values {
			if _, reserved := values[key]; !reserved {
				values[key] = value
			}
		}
		if err := services.NewAuditService().Log(
			user.ID,
			auditAction(r.Method, r.URL.Path),
			auditEntityType(r),
			auditEntityID(r),
			siteID,
			nil,
			values,
			clientip.FromRequest(r),
			r.UserAgent(),
		); err != nil {
			slog.ErrorContext(ctx, "Admin mutation audit failed", "event", "admin_mutation_audit_failed", "request_id", chimiddleware.GetReqID(ctx), "error_type", fmt.Sprintf("%T", err))
		}
	})
}

func MarkMutationAuditRecorded(ctx context.Context) {
	if state, ok := ctx.Value(mutationAuditContextKey).(*mutationAuditState); ok {
		state.recorded = true
	}
}

// AddMutationAuditValues attaches details only the handler knows, such as the
// name of the record it just created, to the request's central audit entry.
// A bulk change lists the records it touched under entity_ids.
func AddMutationAuditValues(ctx context.Context, values map[string]interface{}) {
	state, ok := ctx.Value(mutationAuditContextKey).(*mutationAuditState)
	if !ok {
		return
	}
	if state.values == nil {
		state.values = make(map[string]interface{}, len(values))
	}
	for key, value := range values {
		state.values[key] = value
	}
}

func isMutationMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func auditAction(method, path string) string {
	switch {
	case strings.Contains(path, "/restore"):
		return models.AuditActionRestore
	case strings.Contains(path, "/archive"):
		return models.AuditActionArchive
	case strings.Contains(path, "/approve"):
		return models.AuditActionApprove
	case strings.Contains(path, "/revoke"):
		return "revoke"
	case strings.Contains(path, "/transitions/"):
		return "transition"
	case method == http.MethodPost && strings.HasSuffix(strings.TrimRight(path, "/"), "/preview"):
		return "preview"
	case method == http.MethodPost && strings.HasSuffix(strings.TrimRight(path, "/"), "/make-default"):
		return models.AuditActionUpdate
	case method == http.MethodPost:
		return models.AuditActionCreate
	case method == http.MethodDelete:
		return models.AuditActionDelete
	default:
		return models.AuditActionUpdate
	}
}

func auditEntityType(r *http.Request) string {
	path := strings.TrimPrefix(r.URL.Path, "/api/admin/")
	segments := strings.Split(strings.Trim(path, "/"), "/")
	if len(segments) == 0 || segments[0] == "" {
		return "admin"
	}

	if siteID := chi.URLParam(r, "site"); siteID != "" && segments[0] == siteID {
		segments = segments[1:]
	}
	if len(segments) == 0 {
		return "site"
	}

	resource := segments[0]
	switch {
	case resource == "sites-management" && slices.Contains(segments, "locales"):
		return "site_locale"
	case resource == "sites-management":
		return "site"
	case resource == "content-types":
		return "content_type"
	case resource == "taxonomies" && slices.Contains(segments, "terms"):
		return "taxonomy_term"
	case resource == "assets" && slices.Contains(segments, "folders"):
		return "asset_folder"
	case resource == "forms" && slices.Contains(segments, "responses"):
		return "form_response"
	case resource == "webhooks" && slices.Contains(segments, "deliveries"):
		return "webhook_delivery"
	case resource == "users" && slices.Contains(segments, "sites"):
		return "user_site_role"
	}

	resource = strings.ReplaceAll(resource, "-", "_")
	switch {
	case strings.HasSuffix(resource, "ies"):
		return strings.TrimSuffix(resource, "ies") + "y"
	case strings.HasSuffix(resource, "s"):
		return strings.TrimSuffix(resource, "s")
	default:
		return resource
	}
}

func auditEntityID(r *http.Request) string {
	for _, key := range []string{
		"entryId",
		"responseId",
		"termId",
		"deliveryId",
		"webhookId",
		"formId",
		"keyId",
		"jobId",
		"pluginId",
		"code",
		"id",
		"typeKey",
		"taxonomyKey",
	} {
		if value := chi.URLParam(r, key); value != "" {
			return value
		}
	}
	return ""
}

func auditSiteID(r *http.Request) string {
	if value := chi.URLParam(r, "site"); value != "" {
		return value
	}
	if strings.Contains(r.URL.Path, "/sites-management/") {
		siteID := chi.URLParam(r, "id")
		// Successful site deletion records its audit row transactionally with a
		// NULL site reference. Failed deletes must also avoid referencing a site
		// that may not exist. Deleting something of the site's, such as a
		// locale, keeps the reference.
		if r.Method == http.MethodDelete && strings.HasSuffix(strings.TrimRight(r.URL.Path, "/"), "/sites-management/"+siteID) {
			return ""
		}
		return siteID
	}
	return ""
}
