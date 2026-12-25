package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func TestRecordAPIUsageCountsPublicRequests(t *testing.T) {
	services.TakeAPIUsageForTests()
	r := chi.NewRouter()
	r.Route("/api/v1/{site}", func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				site := &models.Site{ID: chi.URLParam(req, "site")}
				next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), PublicSiteContextKey, site)))
			})
		})
		r.Use(RecordAPIUsage(models.APIUsageProtocolREST))
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if key := req.Header.Get("X-API-Key"); key != "" {
					tagAPIUsageKey(req.Context(), key)
				}
				next.ServeHTTP(w, req)
			})
		})
		r.Get("/content/{typeKey}", func(w http.ResponseWriter, req *http.Request) {
			if chi.URLParam(req, "typeKey") == "missing" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if req.Header.Get("X-Test-Hit") != "" {
				w.Header().Set("X-Cache", "HIT")
			}
			_, _ = w.Write([]byte("{}"))
		})
	})

	for _, request := range []struct {
		path, apiKey string
		hit          bool
	}{
		{"/api/v1/site-a/content/article", "", false},
		{"/api/v1/site-a/content/article", "", true},
		{"/api/v1/site-a/content/article", "key-1", false},
		{"/api/v1/site-a/content/missing", "", false},
	} {
		req := httptest.NewRequest(http.MethodGet, request.path, nil)
		if request.apiKey != "" {
			req.Header.Set("X-API-Key", request.apiKey)
		}
		if request.hit {
			req.Header.Set("X-Test-Hit", "1")
		}
		r.ServeHTTP(httptest.NewRecorder(), req)
	}

	counts := map[[3]string]services.APIUsageCounts{}
	for key, value := range services.TakeAPIUsageForTests() {
		if key.SiteID != "site-a" || key.Protocol != models.APIUsageProtocolREST || key.Hour.Minute() != 0 {
			t.Fatalf("unexpected key %#v", key)
		}
		status := "2xx"
		if key.StatusClass == 4 {
			status = "4xx"
		}
		counts[[3]string{key.TypeKey, key.APIKeyID, status}] = value
	}
	if got := counts[[3]string{"article", "", "2xx"}]; got.Requests != 2 || got.CacheHits != 1 {
		t.Fatalf("anonymous article reads = %#v, want 2 requests with 1 cache hit", got)
	}
	if got := counts[[3]string{"article", "key-1", "2xx"}]; got.Requests != 1 {
		t.Fatalf("keyed article reads = %#v, want 1", got)
	}
	// Failed requests never record the requested type key.
	if got := counts[[3]string{"", "", "4xx"}]; got.Requests != 1 {
		t.Fatalf("not found reads = %#v, want 1 without type key", got)
	}
	if len(counts) != 3 {
		t.Fatalf("expected 3 counter rows, got %#v", counts)
	}
}

func TestRecordAPIUsageSkipsRequestsWithoutPublicSite(t *testing.T) {
	services.TakeAPIUsageForTests()
	handler := RecordAPIUsage(models.APIUsageProtocolGraphQL)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/graphql", nil))
	if pending := services.TakeAPIUsageForTests(); len(pending) != 0 {
		t.Fatalf("expected no counters without a resolved site, got %#v", pending)
	}
}
