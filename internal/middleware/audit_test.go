package middleware

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestAuditEntityTypeUsesTheResourceAfterSiteScope(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		params     map[string]string
		entityType string
	}{
		{
			name:       "content entry",
			path:       "/api/admin/site-1/content/article/entry-1",
			params:     map[string]string{"site": "site-1", "entryId": "entry-1"},
			entityType: "content",
		},
		{
			name:       "taxonomy term",
			path:       "/api/admin/site-1/taxonomies/categories/terms/term-1",
			params:     map[string]string{"site": "site-1", "termId": "term-1"},
			entityType: "taxonomy_term",
		},
		{
			name:       "form response",
			path:       "/api/admin/site-1/forms/form-1/responses/response-1",
			params:     map[string]string{"site": "site-1", "responseId": "response-1"},
			entityType: "form_response",
		},
		{
			name:       "managed site",
			path:       "/api/admin/sites-management/site-1",
			params:     map[string]string{"id": "site-1"},
			entityType: "site",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest("PUT", tt.path, nil)
			routeContext := chi.NewRouteContext()
			for key, value := range tt.params {
				routeContext.URLParams.Add(key, value)
			}
			request = request.WithContext(
				context.WithValue(request.Context(), chi.RouteCtxKey, routeContext),
			)

			if got := auditEntityType(request); got != tt.entityType {
				t.Fatalf("auditEntityType() = %q, want %q", got, tt.entityType)
			}
		})
	}
}

func TestAuditEntityIDIncludesNestedResourceIDs(t *testing.T) {
	request := httptest.NewRequest("POST", "/api/admin/site-1/webhooks/hook-1/deliveries/delivery-1/replay", nil)
	routeContext := chi.NewRouteContext()
	routeContext.URLParams.Add("webhookId", "hook-1")
	routeContext.URLParams.Add("deliveryId", "delivery-1")
	request = request.WithContext(
		context.WithValue(request.Context(), chi.RouteCtxKey, routeContext),
	)

	if got := auditEntityID(request); got != "delivery-1" {
		t.Fatalf("auditEntityID() = %q, want %q", got, "delivery-1")
	}
}
