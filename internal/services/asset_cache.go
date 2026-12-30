package services

import (
	"log/slog"
	"strings"
	"sync"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
)

// Each API process caches public responses in memory, and changes are made by
// other processes too: the worker publishes scheduled entries and renditions.
// Whoever makes a change announces it on this channel. A notification names
// its sender, which has already cleared its own cache, and the site, or no
// site for a change that affects all of them.
const publicCacheChannel = "walnut_public_cache"

var publicCacheSender = uuid.NewString()

// PublicCache is this process's cache of public responses and of the site
// metadata that decides how they are served.
type PublicCache interface {
	// InvalidateForSite evicts a site's responses.
	InvalidateForSite(siteID string)
	// DropSite evicts a site's responses and metadata.
	DropSite(siteID string)
	Flush()
}

var publicCache struct {
	sync.RWMutex
	current PublicCache
}

func init() {
	database.SubscribeFunc(publicCacheChannel, receivePublicCacheChange, func() {
		withPublicCache(PublicCache.Flush)
	})
}

// RegisterPublicCache connects changes made by this package to the cache
// without making it depend on HTTP middleware. The most recently constructed
// cache owns invalidation.
func RegisterPublicCache(cache PublicCache) {
	publicCache.Lock()
	publicCache.current = cache
	publicCache.Unlock()
}

func withPublicCache(use func(PublicCache)) {
	publicCache.RLock()
	cache := publicCache.current
	publicCache.RUnlock()
	if cache != nil {
		use(cache)
	}
}

func receivePublicCacheChange(payload string) {
	sender, siteID, _ := strings.Cut(payload, " ")
	if sender == publicCacheSender {
		return
	}
	withPublicCache(func(cache PublicCache) {
		if siteID == "" {
			cache.Flush()
			return
		}
		cache.DropSite(siteID)
	})
}

// InvalidatePublicResponses evicts a site's responses here and in every other
// API process. Call it after the change has committed.
func InvalidatePublicResponses(siteID string) {
	invalidateLocalPublicResponses(siteID)
	announceCommittedPublicChange(siteID)
}

// FlushPublicResponses is InvalidatePublicResponses for every site.
func FlushPublicResponses() {
	withPublicCache(PublicCache.Flush)
	announceCommittedPublicChange("")
}

func invalidateLocalPublicResponses(siteID string) {
	withPublicCache(func(cache PublicCache) { cache.InvalidateForSite(siteID) })
}

func announceCommittedPublicChange(siteID string) {
	db := database.GetDB()
	if db == nil {
		return
	}
	if err := announcePublicChange(db, siteID); err != nil {
		slog.Warn("Other API processes may serve outdated responses until they expire", "site_id", siteID, "error", err)
	}
}

// announcePublicChange tells the other API processes that a site's public
// content changed. Inside a transaction they hear of it exactly when it
// commits, so a worker that stops right after cannot leave them outdated.
func announcePublicChange(tx *gorm.DB, siteID string) error {
	return database.NotifyPayload(tx, publicCacheChannel, publicCacheSender+" "+siteID)
}
