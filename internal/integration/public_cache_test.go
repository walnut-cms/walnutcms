package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

const publicCacheChannel = "walnut_public_cache"

func makeSitePublic(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures) {
	t.Helper()
	updated := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1", map[string]any{
		"api_access_mode": "public",
	}, &fixtures.SuperAdmin)
	if updated.Code != http.StatusOK {
		t.Fatalf("make the site public: %d %s", updated.Code, updated.Body.String())
	}
}

func readCached(t *testing.T, env *testsupport.TestEnv, path, wantCache string) *httptest.ResponseRecorder {
	t.Helper()
	rr := env.Request(t, http.MethodGet, path, nil, nil)
	if rr.Code != http.StatusOK || rr.Header().Get("X-Cache") != wantCache {
		t.Fatalf("GET %s = %d, X-Cache %q, want 200 and %q: %s", path, rr.Code, rr.Header().Get("X-Cache"), wantCache, rr.Body.String())
	}
	return rr
}

// The worker publishes scheduled entries in a process of its own, so the API
// only learns of them from the announcement that commits with the publish.
func TestScheduledPublishReachesTheCacheOfAnotherProcess(t *testing.T) {
	env, fixtures := setupSeed(t)
	makeSitePublic(t, env, fixtures)

	draft := createEntry(t, env, &fixtures.Editor, "article", map[string]any{"slug": "on-time", "document": articleBody("On time")})
	entryDetail(t, env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+draft.Entry.ID.String()+"/transitions/schedule_from_draft", map[string]any{
		"base_version_id": draft.DraftVersion.ID, "scheduled_at": time.Now().Add(time.Hour),
	}, &fixtures.Editor), http.StatusOK)
	if err := env.DB.Model(&models.ContentEntry{}).Where("id = ?", draft.Entry.ID).Update("scheduled_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}

	const list = "/api/v1/site-1/content/article"
	readCached(t, env, list, "MISS")
	readCached(t, env, list, "HIT")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	listener, err := pgx.Connect(ctx, database.CurrentURL())
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close(context.Background())
	if _, err := listener.Exec(ctx, "LISTEN "+publicCacheChannel); err != nil {
		t.Fatal(err)
	}

	services.RegisterPublicCache(nil)
	err = services.NewContentService(env.DB).PublishScheduledEntries()
	services.RegisterPublicCache(middleware.GetCache())
	if err != nil {
		t.Fatal(err)
	}
	announced, err := listener.WaitForNotification(ctx)
	if err != nil {
		t.Fatalf("the publish was not announced: %v", err)
	}
	_, siteID, _ := strings.Cut(announced.Payload, " ")
	if siteID != "site-1" {
		t.Fatalf("announced site %q", siteID)
	}

	announceFromAnotherProcess(t, env, siteID)
	awaitCacheMiss(t, env, list, "on-time")
}

func TestChangeInAnotherProcessDropsSiteMetadata(t *testing.T) {
	env, fixtures := setupSeed(t)
	makeSitePublic(t, env, fixtures)
	const list = "/api/v1/site-1/content/article"
	readCached(t, env, list, "MISS")

	if err := env.DB.Model(&models.Site{}).Where("id = ?", "site-1").Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	readCached(t, env, list, "HIT")
	announceFromAnotherProcess(t, env, "site-1")
	deadline := time.Now().Add(5 * time.Second)
	for env.Request(t, http.MethodGet, list, nil, nil).Code != http.StatusNotFound {
		if time.Now().After(deadline) {
			t.Fatal("a site deactivated by another process is still served")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestChangeToEverySiteReachesOtherProcesses(t *testing.T) {
	env, fixtures := setupSeed(t)
	makeSitePublic(t, env, fixtures)
	const list = "/api/v1/site-1/content/article"
	readCached(t, env, list, "MISS")
	readCached(t, env, list, "HIT")
	announceFromAnotherProcess(t, env, "")
	awaitCacheMiss(t, env, list, "")
}

// With a single turn taken by another request, a cached page is still served,
// one that has to be built is refused, and requests that wait for the same page
// do not take the turn its builder needs.
func TestBusyServerStillServesCachedPages(t *testing.T) {
	_, fixtures := setupSeed(t)
	cache := middleware.GetCache()
	t.Cleanup(cache.Flush)
	building, finish := make(chan struct{}), make(chan struct{})
	mux := chi.NewRouter()
	mux.Route("/api/v1/{site}", func(r chi.Router) {
		r.Use(middleware.NewPublicAdmission(3).Handler)
		r.Use(middleware.RequireActivePublicSiteWithCache(true))
		r.Use(cache.Handler)
		r.Get("/{page}", func(w http.ResponseWriter, r *http.Request) {
			if chi.URLParam(r, "page") == "slow" {
				close(building)
				<-finish
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		})
	})
	get := func(page string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/"+fixtures.Site.ID+"/"+page, nil))
		return rr
	}

	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			if rr := get("cached"); rr.Code != http.StatusOK {
				t.Errorf("a request waiting for the same page = %d", rr.Code)
			}
		})
	}
	group.Wait()

	group.Go(func() { get("slow") })
	<-building
	if rr := get("cached"); rr.Code != http.StatusOK || rr.Header().Get("X-Cache") != "HIT" {
		t.Errorf("cached page on a busy server = %d, X-Cache %q", rr.Code, rr.Header().Get("X-Cache"))
	}
	if rr := get("other"); rr.Code != http.StatusServiceUnavailable || rr.Header().Get("Retry-After") == "" {
		t.Errorf("uncached page on a busy server = %d", rr.Code)
	}
	close(finish)
	group.Wait()
	if rr := get("other"); rr.Code != http.StatusOK {
		t.Errorf("after the rush = %d", rr.Code)
	}
}

func announceFromAnotherProcess(t *testing.T, env *testsupport.TestEnv, siteID string) {
	t.Helper()
	if err := database.NotifyPayload(env.DB, publicCacheChannel, "another-process "+siteID); err != nil {
		t.Fatal(err)
	}
}

func awaitCacheMiss(t *testing.T, env *testsupport.TestEnv, path, wantBody string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rr := env.Request(t, http.MethodGet, path, nil, nil)
		if rr.Header().Get("X-Cache") == "MISS" {
			if !strings.Contains(rr.Body.String(), wantBody) {
				t.Fatalf("refreshed response does not contain %q: %s", wantBody, rr.Body.String())
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the outdated response is still cached")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
