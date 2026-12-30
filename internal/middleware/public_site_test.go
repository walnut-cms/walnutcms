package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func TestRequirePublicAPIProtocolUsesContextSite(t *testing.T) {
	mode := models.APIModeREST
	site := &models.Site{
		ID:              "site-ctx",
		APIModeOverride: &mode,
		IsActive:        true,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/site-ctx/content/article", nil)
	req = req.WithContext(context.WithValue(req.Context(), PublicSiteContextKey, site))

	rr := httptest.NewRecorder()
	called := false
	RequirePublicAPIProtocol(models.APIModeREST)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(rr, req)

	if !called {
		t.Fatal("expected handler to run for allowed protocol from context site")
	}
	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rr.Code)
	}
}

func TestRequirePublicAPIProtocolRejectsWithoutContextSite(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/missing/content/article", nil)
	rr := httptest.NewRecorder()
	RequirePublicAPIProtocol(models.APIModeREST)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("handler should not run")
	})).ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Error.Code != "not_found" {
		t.Fatalf("expected not_found, got %q", body.Error.Code)
	}
}

func TestAuthenticatePublicAPIRequestForSite(t *testing.T) {
	site := &models.Site{
		ID:            "site-public",
		APIAccessMode: string(models.APIAccessPublic),
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	info, protected, err := AuthenticatePublicAPIRequestForSite(site, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if protected || info != nil {
		t.Fatalf("expected public site to skip API key auth")
	}

	site.APIAccessMode = string(models.APIAccessKeyRequired)
	info, protected, err = AuthenticatePublicAPIRequestForSite(site, req)
	if err == nil || !protected {
		t.Fatalf("expected API key required, got info=%v protected=%v err=%v", info, protected, err)
	}
}

func TestSiteRequiresAPIKeyFromSite(t *testing.T) {
	if services.SiteRequiresAPIKeyFromSite(nil) {
		t.Fatal("nil site should not require API key")
	}
	if services.SiteRequiresAPIKeyFromSite(&models.Site{APIAccessMode: string(models.APIAccessPublic)}) {
		t.Fatal("public site should not require API key")
	}
	if !services.SiteRequiresAPIKeyFromSite(&models.Site{APIAccessMode: string(models.APIAccessKeyRequired)}) {
		t.Fatal("api_key_required site should require API key")
	}
}

func TestGetPublicSite(t *testing.T) {
	if GetPublicSite(context.Background()) != nil {
		t.Fatal("expected nil without context value")
	}
	site := &models.Site{ID: "x"}
	ctx := context.WithValue(context.Background(), PublicSiteContextKey, site)
	got := GetPublicSite(ctx)
	if got == nil || got.ID != "x" {
		t.Fatalf("expected site from context, got %#v", got)
	}
}

func TestRequireActivePublicSiteUsesCachedMetadata(t *testing.T) {
	siteID := "cached-public-site"
	mode := models.APIModeBoth
	cachePublicSite(models.Site{
		ID:              siteID,
		APIModeOverride: &mode,
		APIAccessMode:   string(models.APIAccessPublic),
		IsActive:        true,
	})
	t.Cleanup(func() { InvalidatePublicSiteCache(siteID) })

	r := chi.NewRouter()
	r.Route("/api/v1/{site}", func(r chi.Router) {
		r.Use(RequireActivePublicSiteWithCache(true))
		r.Get("/ping", func(w http.ResponseWriter, req *http.Request) {
			site := GetPublicSite(req.Context())
			if site == nil || site.ID != siteID {
				t.Fatalf("expected cached site metadata, got %#v", site)
			}
			w.WriteHeader(http.StatusNoContent)
		})
	})

	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/"+siteID+"/ping", nil))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204 without a database lookup, got %d", rr.Code)
	}
}

// Every turn is taken and the cached site is due for a refresh. Requests share
// the refresh without a turn, and one that hangs does not hold them up.
func TestBusyServerStillKnowsItsSites(t *testing.T) {
	const siteID = "outdated-public-site"
	admission := newTestAdmission(1, 20*time.Millisecond)
	admission.turns <- struct{}{}
	router := chi.NewRouter()
	router.Route("/api/v1/{site}", func(r chi.Router) {
		r.Use(admission.Handler, RequireActivePublicSiteWithCache(true))
		r.Get("/mode", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(GetPublicSite(r.Context()).APIAccessMode))
		})
	})
	cached := models.Site{ID: siteID, APIAccessMode: "cached", IsActive: true}
	refreshed := cached
	refreshed.APIAccessMode = "refreshed"
	t.Cleanup(func() { InvalidatePublicSiteCache(siteID) })

	for want, hangs := range map[string]bool{"refreshed": false, "cached": true} {
		publicSiteCache.Set(siteID, publicSiteCacheEntry{
			Site: cached, RefreshedAt: time.Now().Add(-2 * publicSiteRefreshInterval),
		}, publicSiteMaxStaleness)
		release := make(chan struct{})
		refresh := publicSiteRefreshes.DoChan(siteID, func() (any, error) {
			<-release
			return &refreshed, nil
		})
		if !hangs {
			time.AfterFunc(50*time.Millisecond, func() { close(release) })
		}
		var group sync.WaitGroup
		for range 5 {
			group.Go(func() {
				rr := serve(router, httptest.NewRequest(http.MethodGet, "/api/v1/"+siteID+"/mode", nil))
				if rr.Code != http.StatusOK || rr.Body.String() != want {
					t.Errorf("hangs=%v: %d %s", hangs, rr.Code, rr.Body.String())
				}
			})
		}
		group.Wait()
		if hangs {
			close(release)
		}
		<-refresh
	}
}

func TestInvalidatePublicSiteCache(t *testing.T) {
	siteID := "invalidated-public-site"
	cachePublicSite(models.Site{ID: siteID, IsActive: true})

	InvalidatePublicSiteCache(siteID)
	if site, _, found := getCachedPublicSite(siteID); found || site != nil {
		t.Fatalf("expected invalidated metadata to be absent, got %#v", site)
	}
}

func TestDisabledPublicSiteCacheDoesNotUseOrStoreMetadata(t *testing.T) {
	siteID := "uncached-public-site"
	cachePublicSite(models.Site{ID: siteID, IsActive: true})
	t.Cleanup(func() { InvalidatePublicSiteCache(siteID) })

	if site, fresh, found := getCachedPublicSiteIfEnabled(siteID, false); found || fresh || site != nil {
		t.Fatalf("expected disabled metadata cache to miss, got site=%#v fresh=%t found=%t", site, fresh, found)
	}

	cachePublicSiteIfEnabled(models.Site{ID: "not-stored", IsActive: true}, false)
	if site, _, found := getCachedPublicSite("not-stored"); found || site != nil {
		t.Fatalf("expected disabled metadata cache not to store, got %#v", site)
	}
}

func TestChiRouteParamStillAvailableWithPublicSite(t *testing.T) {
	r := chi.NewRouter()
	r.Route("/api/v1/{site}", func(r chi.Router) {
		r.Get("/ping", func(w http.ResponseWriter, req *http.Request) {
			if chi.URLParam(req, "site") != "demo" {
				t.Fatalf("expected site param demo, got %q", chi.URLParam(req, "site"))
			}
			w.WriteHeader(http.StatusNoContent)
		})
	})
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/demo/ping", nil))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rr.Code)
	}
}
