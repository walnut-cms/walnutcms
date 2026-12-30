package middleware

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	cache "github.com/patrickmn/go-cache"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/models"
)

const PublicSiteContextKey contextKey = "public_site"

const (
	publicSiteRefreshInterval = time.Minute
	publicSiteMaxStaleness    = 10 * time.Minute
)

type publicSiteCacheEntry struct {
	Site        models.Site
	RefreshedAt time.Time
}

var publicSiteCache = cache.New(publicSiteMaxStaleness, time.Minute)

// RequireActivePublicSiteWithCache configures the active-site gate to use the
// process-local metadata cache only when the deployment has explicitly enabled
// process-local response caching. Multi-replica API deployments disable both,
// ensuring access-sensitive site state is revalidated before authorization.
func RequireActivePublicSiteWithCache(cacheEnabled bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return requireActivePublicSite(cacheEnabled, next)
	}
}

func requireActivePublicSite(cacheEnabled bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		siteID := chi.URLParam(r, "site")
		if siteID == "" {
			response.NotFound(w, "Site")
			return
		}

		cachedSite, fresh, cached := getCachedPublicSiteIfEnabled(siteID, cacheEnabled)
		if fresh {
			serveWithPublicSite(next, w, r, cachedSite)
			return
		}

		// Refreshing a known site is one query that everyone shares, so a busy
		// server still answers with cached pages when it is due.
		var patience <-chan time.Time
		if cached {
			patience = time.After(maxTurnWait)
		} else if !takeTurn(w, r) {
			return
		}
		site, err := loadActivePublicSite(siteID, cacheEnabled, patience)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				InvalidatePublicSiteCache(siteID)
				response.NotFound(w, "Site")
				return
			}
			if cached {
				serveWithPublicSite(next, w, r, cachedSite)
				return
			}
			response.InternalError(w, "Failed to load site")
			return
		}

		serveWithPublicSite(next, w, r, site)
	})
}

var (
	publicSiteRefreshes   singleflight.Group
	errPublicSiteLoadSlow = errors.New("loading the site takes too long")
)

// loadActivePublicSite reads the site's public metadata and caches it when the
// cache is enabled. Concurrent cache refreshes for one site share a single
// query. Without the cache every request reads its own row, so each request is
// checked against state committed before it arrived. A shared query is waited
// for until patience fires, or as long as it takes when patience is nil.
func loadActivePublicSite(siteID string, cacheEnabled bool, patience <-chan time.Time) (*models.Site, error) {
	if !cacheEnabled {
		return queryActivePublicSite(siteID, false)
	}
	refresh := publicSiteRefreshes.DoChan(siteID, func() (any, error) {
		return queryActivePublicSite(siteID, true)
	})
	select {
	case result := <-refresh:
		if result.Err != nil {
			return nil, result.Err
		}
		// Each caller receives its own copy of the shared snapshot.
		site := *result.Val.(*models.Site)
		return &site, nil
	case <-patience:
		return nil, errPublicSiteLoadSlow
	}
}

func queryActivePublicSite(siteID string, cacheEnabled bool) (*models.Site, error) {
	var site models.Site
	if err := database.GetDB().
		Select("id", "api_mode_override", "api_access_mode", "is_active").
		Where("id = ? AND is_active = ?", siteID, true).
		First(&site).Error; err != nil {
		return nil, err
	}
	return cachePublicSiteIfEnabled(site, cacheEnabled), nil
}

func serveWithPublicSite(next http.Handler, w http.ResponseWriter, r *http.Request, site *models.Site) {
	ctx := context.WithValue(r.Context(), PublicSiteContextKey, site)
	next.ServeHTTP(w, r.WithContext(ctx))
}

func getCachedPublicSite(siteID string) (*models.Site, bool, bool) {
	value, found := publicSiteCache.Get(siteID)
	if !found {
		return nil, false, false
	}
	entry, ok := value.(publicSiteCacheEntry)
	if !ok {
		publicSiteCache.Delete(siteID)
		return nil, false, false
	}
	site := entry.Site
	fresh := time.Since(entry.RefreshedAt) < publicSiteRefreshInterval
	return &site, fresh, true
}

func getCachedPublicSiteIfEnabled(siteID string, enabled bool) (*models.Site, bool, bool) {
	if !enabled {
		return nil, false, false
	}
	return getCachedPublicSite(siteID)
}

func cachePublicSiteIfEnabled(site models.Site, enabled bool) *models.Site {
	// Public middleware only needs protocol and access metadata. Avoid retaining
	// storage credentials or unrelated associations in the process cache.
	var modeOverride *string
	if site.APIModeOverride != nil {
		mode := *site.APIModeOverride
		modeOverride = &mode
	}
	snapshot := models.Site{
		ID:              site.ID,
		APIModeOverride: modeOverride,
		APIAccessMode:   site.APIAccessMode,
		IsActive:        site.IsActive,
	}
	if enabled {
		publicSiteCache.Set(site.ID, publicSiteCacheEntry{
			Site:        snapshot,
			RefreshedAt: time.Now(),
		}, publicSiteMaxStaleness)
	}
	return &snapshot
}

// InvalidatePublicSiteCache removes cached protocol and access metadata after
// a site update or deletion.
func InvalidatePublicSiteCache(siteID string) {
	publicSiteCache.Delete(siteID)
}

// FlushPublicSiteCache removes every cached site snapshot. Full response-cache
// flushes use this when global settings or test fixtures are reset.
func FlushPublicSiteCache() {
	publicSiteCache.Flush()
}

func GetPublicSite(ctx context.Context) *models.Site {
	site, ok := ctx.Value(PublicSiteContextKey).(*models.Site)
	if !ok {
		return nil
	}
	return site
}
