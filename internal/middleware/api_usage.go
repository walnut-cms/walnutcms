package middleware

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/walnut-cms/walnutcms/internal/services"
)

const apiUsageContextKey contextKey = "api_usage"

// apiUsageTags lets inner middleware report request attributes that are only
// known after authentication back to RecordAPIUsage.
type apiUsageTags struct {
	apiKeyID string
}

// RecordAPIUsage counts public API requests for site analytics. It must run
// after the active-site gate so unknown site IDs never reach the counters.
// Recording is one in-memory map update; nothing is written per request.
func RecordAPIUsage(protocol string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			site := GetPublicSite(r.Context())
			if site == nil {
				next.ServeHTTP(w, r)
				return
			}
			start := time.Now()
			tags := &apiUsageTags{}
			wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}
			next.ServeHTTP(wrapped, r.WithContext(context.WithValue(r.Context(), apiUsageContextKey, tags)))

			// Only successful reads carry the type key: the handler has then
			// resolved it to a real public content type, so arbitrary paths
			// cannot create new counter rows.
			typeKey := ""
			if wrapped.statusCode < http.StatusBadRequest {
				typeKey = chi.URLParam(r, "typeKey")
			}
			services.RecordAPIUsage(site.ID, protocol, typeKey, tags.apiKeyID, wrapped.statusCode,
				wrapped.Header().Get("X-Cache") == "HIT", time.Since(start), start)
		})
	}
}

func tagAPIUsageKey(ctx context.Context, apiKeyID string) {
	if tags, ok := ctx.Value(apiUsageContextKey).(*apiUsageTags); ok {
		tags.apiKeyID = apiKeyID
	}
}
