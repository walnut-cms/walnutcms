package services

import (
	"context"
	"regexp"
	"sync"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

type compiledCachePolicy struct {
	policy models.APICachePolicy
	path   *regexp.Regexp
}
type CachePolicyResolver struct {
	mu         sync.Mutex
	enabled    bool
	db         *gorm.DB
	sites      map[string][]compiledCachePolicy
	generation uint64
	patterns   map[string]*regexp.Regexp
}

func NewCachePolicyResolver(enabled bool) *CachePolicyResolver {
	return &CachePolicyResolver{enabled: enabled, sites: make(map[string][]compiledCachePolicy), patterns: make(map[string]*regexp.Regexp)}
}
func (r *CachePolicyResolver) Invalidate(siteID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation++
	if siteID == "" {
		clear(r.sites)
	} else {
		delete(r.sites, siteID)
	}
}

// Cached reports whether Resolve can answer for the site without a query.
func (r *CachePolicyResolver) Cached(siteID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.sites[siteID]
	return ok && r.enabled && r.db == database.GetDB()
}

func (r *CachePolicyResolver) Resolve(ctx context.Context, lookup CachePolicyLookup) (*models.APICachePolicy, error) {
	policies, err := r.load(ctx, lookup.SiteID)
	if err != nil {
		return nil, err
	}
	bestRank := -1
	var best *models.APICachePolicy
	for i := range policies {
		candidate := &policies[i]
		if !candidate.path.MatchString(lookup.Path) {
			continue
		}
		rank := cachePolicyRankMatched(&candidate.policy, lookup)
		if rank > bestRank {
			bestRank = rank
			best = &candidate.policy
		}
	}
	if best == nil {
		return DefaultCachePolicy(), nil
	}
	result := *best
	return &result, nil
}
func (r *CachePolicyResolver) load(ctx context.Context, siteID string) ([]compiledCachePolicy, error) {
	db := database.GetDB()
	r.mu.Lock()
	if db != r.db {
		clear(r.sites)
		r.db = db
		r.generation++
	}
	generation := r.generation
	if r.enabled {
		if policies, ok := r.sites[siteID]; ok {
			r.mu.Unlock()
			return policies, nil
		}
	}
	r.mu.Unlock()
	var rows []models.APICachePolicy
	if err := db.WithContext(ctx).Where("site_id IS NULL OR site_id = ?", siteID).
		Order("priority DESC, created_at ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	policies := make([]compiledCachePolicy, 0, len(rows))
	for _, row := range rows {
		compiled, err := r.compilePath(row.PathPattern)
		if err != nil {
			return nil, err
		}

		policies = append(policies, compiledCachePolicy{policy: row, path: compiled})
	}
	// Bound metadata retention independently of the response cache.
	if r.enabled {
		r.mu.Lock()
		if generation == r.generation {
			if len(r.sites) >= 256 {
				clear(r.sites)
			}
			r.sites[siteID] = policies
		}
		r.mu.Unlock()
	}

	return policies, nil
}

// Patterns are immutable and safe to reuse even when cross-replica policy caching is disabled.
func (r *CachePolicyResolver) compilePath(pattern string) (*regexp.Regexp, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if compiled, ok := r.patterns[pattern]; ok {
		return compiled, nil
	}
	compiled, err := compileCachePath(pattern)
	if err != nil {
		return nil, err
	}
	if len(r.patterns) >= 512 {
		clear(r.patterns)
	}
	r.patterns[pattern] = compiled
	return compiled, nil
}
