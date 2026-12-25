package services

import "sync"

var publicResponseCacheInvalidator struct {
	sync.RWMutex
	fn func(string)
}

// RegisterPublicResponseCacheInvalidator connects service mutations in background workers
// to the public response cache without making the services package depend on
// HTTP middleware. The most recently constructed cache owns invalidation.
func RegisterPublicResponseCacheInvalidator(invalidate func(string)) {
	publicResponseCacheInvalidator.Lock()
	publicResponseCacheInvalidator.fn = invalidate
	publicResponseCacheInvalidator.Unlock()
}

func invalidatePublicResponseCaches(siteID string) {
	publicResponseCacheInvalidator.RLock()
	invalidate := publicResponseCacheInvalidator.fn
	publicResponseCacheInvalidator.RUnlock()
	if invalidate != nil {
		invalidate(siteID)
	}
}
