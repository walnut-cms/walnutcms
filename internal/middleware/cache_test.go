package middleware

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
)

func TestDisabledLocalResponseCacheNeverStoresResponses(t *testing.T) {
	cache := NewCacheMiddlewareWithLocalCache(false)
	if cache.LocalCacheEnabled() {
		t.Fatal("disabled local cache reported itself enabled")
	}
	cache.set("response", &CacheEntry{Body: []byte("stale")}, time.Hour)
	if _, found := cache.get("response"); found {
		t.Fatal("disabled local response cache retained an entry")
	}
}

func TestEnabledLocalResponseCacheStoresResponses(t *testing.T) {
	cache := NewCacheMiddlewareWithLocalCache(true)
	if !cache.LocalCacheEnabled() {
		t.Fatal("enabled local cache reported itself disabled")
	}
	want := &CacheEntry{Body: []byte("current")}
	cache.set("response", want, time.Hour)
	got, found := cache.get("response")
	if !found {
		t.Fatal("enabled local response cache did not retain an entry")
	}
	if string(got.Body) != string(want.Body) {
		t.Fatalf("cached body = %q, want %q", got.Body, want.Body)
	}
}

func TestFlushClearsPublicSiteMetadata(t *testing.T) {
	cache := NewCacheMiddleware()
	cachePublicSite(models.Site{ID: "site-to-flush", IsActive: true})

	cache.Flush()

	if site, _, found := getCachedPublicSite("site-to-flush"); found || site != nil {
		t.Fatalf("expected public site metadata to be flushed, got %#v", site)
	}
}

func TestPublicCacheHeadersRequireOriginRevalidation(t *testing.T) {
	w := httptest.NewRecorder()
	policy := &models.APICachePolicy{
		BrowserMaxAgeSeconds:        60,
		SharedMaxAgeSeconds:         3600,
		StaleWhileRevalidateSeconds: 600,
	}

	writeCacheHeaders(w, policy, `"etag"`, "MISS", false)

	if got := w.Header().Get("Cache-Control"); got != "public, no-cache, must-revalidate" {
		t.Fatalf("Cache-Control = %q, want public revalidation", got)
	}
}

func TestSiteResponseInvalidationPreservesMetadataAndOtherSites(t *testing.T) {
	previous := globalCache
	t.Cleanup(func() { globalCache = previous; InvalidatePublicSiteCache("invalidation-site") })
	globalCache = nil
	InvalidateSiteResponseCache("invalidation-site")
	cache := NewCacheMiddleware()
	cachePublicSite(models.Site{ID: "invalidation-site", IsActive: true})
	keys := []string{"GET /api/v1/invalidation-site/content/article", "graphql:invalidation-site:query", "GET /api/v1/other-site/content/article", "graphql:other-site:query"}
	for _, key := range keys {
		cache.set(key, &CacheEntry{Body: []byte("cached")}, time.Minute)
	}
	InvalidateSiteResponseCache("invalidation-site")
	for index, key := range keys {
		_, found := cache.get(key)
		if found != (index >= 2) {
			t.Fatalf("cache key %q present=%t", key, found)
		}
	}
	if _, _, found := getCachedPublicSite("invalidation-site"); !found {
		t.Fatal("response invalidation removed site metadata")
	}
}

func TestResponseCacheBoundsAndSiteIsolation(t *testing.T) {
	cache := NewCacheMiddleware()
	for i := 0; i < maxResponseCacheEntries+10; i++ {
		cache.set(fmt.Sprintf("GET /api/v1/site-a/content/%d", i), &CacheEntry{Body: []byte("item")}, time.Minute)
	}
	if cache.lru.Len() != maxResponseCacheEntries || cache.bytes > maxResponseCacheBytes {
		t.Fatal("unbounded cache")
	}
	if _, found := cache.get("GET /api/v1/site-a/content/0"); found {
		t.Fatal("oldest entry was not evicted")
	}
	cache.set("GET /api/v1/site-ab/content/1", &CacheEntry{Body: []byte("other")}, time.Minute)
	cache.InvalidateForSite("site-a")
	if _, ok := cache.get("GET /api/v1/site-ab/content/1"); !ok {
		t.Fatal("site prefix collision")
	}
	if cache.lru.Len() != 1 {
		t.Fatalf("retained %d entries", cache.lru.Len())
	}
	cache.set("oversized", &CacheEntry{Body: make([]byte, maxResponseEntryBytes+1)}, time.Minute)
	if _, ok := cache.get("oversized"); ok {
		t.Fatal("oversized entry retained")
	}
}

func TestResponseCacheRejectsInFlightResultAfterInvalidation(t *testing.T) {
	cache := NewCacheMiddleware()
	generation := cache.currentGeneration()
	done, leader, retry := cache.beginFlight("key", generation)
	if !leader || retry || done == nil {
		t.Fatal("missing leader")
	}
	joined, leader, _ := cache.beginFlight("key", generation)
	if leader || joined != done {
		t.Fatal("identical misses not coalesced")
	}
	cache.InvalidateForSite("site")
	cache.setIfCurrent("key", "site", &CacheEntry{Body: []byte("stale")}, time.Hour, generation)
	if _, ok := cache.get("key"); ok {
		t.Fatal("stale response repopulated cache")
	}
	next, leader, _ := cache.beginFlight("key", cache.currentGeneration())
	if !leader || next == done {
		t.Fatal("new request joined stale generation")
	}
	cache.endFlight("key", generation)
	select {
	case <-done:
	default:
		t.Fatal("waiter not released")
	}
	cache.endFlight("key", cache.currentGeneration())
}

func TestResponseWriterStreamsOversizedBodies(t *testing.T) {
	output := httptest.NewRecorder()
	writer := &cachedResponseWriter{ResponseWriter: output, statusCode: http.StatusOK}
	prefix := []byte("prefix")
	large := bytes.Repeat([]byte("x"), maxResponseEntryBytes)
	if _, err := writer.Write(prefix); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(large); err != nil {
		t.Fatal(err)
	}
	if !writer.streamed || writer.body.Len() != 0 {
		t.Fatal("large response remains buffered")
	}
	if output.Body.Len() != len(prefix)+len(large) || !bytes.HasPrefix(output.Body.Bytes(), prefix) {
		t.Fatal("streamed response corrupted")
	}
	if output.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("large response cacheable")
	}
}

func BenchmarkResponseCacheInvalidation(b *testing.B) {
	cache := NewCacheMiddleware()
	for i := 0; i < 4000; i++ {
		cache.set(fmt.Sprintf("GET /api/v1/other/content/%d", i), &CacheEntry{Body: []byte("x")}, time.Hour)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cache.set("GET /api/v1/target/content/1", &CacheEntry{Body: []byte("x")}, time.Hour)
		cache.InvalidateForSite("target")
	}
}

// set stores a response at the current generation, deriving the owning site
// from the key the way production cache keys are built.
func (cm *CacheMiddleware) set(key string, entry *CacheEntry, ttl time.Duration) {
	cm.setIfCurrent(key, responseKeySite(key), entry, ttl, cm.currentGeneration())
}

func responseKeySite(key string) string {
	if strings.HasPrefix(key, "graphql:") {
		return strings.SplitN(strings.TrimPrefix(key, "graphql:"), ":", 2)[0]
	}
	if strings.HasPrefix(key, "GET /api/v1/") {
		return strings.SplitN(strings.TrimPrefix(key, "GET /api/v1/"), "/", 2)[0]
	}
	return ""
}

func cachePublicSite(site models.Site) *models.Site {
	return cachePublicSiteIfEnabled(site, true)
}
