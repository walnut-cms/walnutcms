package services

import (
	"context"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
)

const (
	apiUsageFlushInterval = time.Minute
	// apiUsageMaxPending bounds memory while the database cannot accept a
	// flush. Distinct keys per hour are few, so this is only reached during a
	// long outage; further new keys are dropped rather than growing the heap.
	apiUsageMaxPending   = 10000
	apiUsageInsertChunk  = 1000
	apiUsageFinalTimeout = 5 * time.Second
)

type APIUsageKey struct {
	SiteID      string
	Hour        time.Time
	Protocol    string
	TypeKey     string
	APIKeyID    string
	StatusClass int16
}

type APIUsageCounts struct {
	Requests   int64
	CacheHits  int64
	DurationMS int64
}

type apiUsageRecorder struct {
	mu      sync.Mutex
	pending map[APIUsageKey]APIUsageCounts
	dropped int64
}

var apiUsage = &apiUsageRecorder{pending: map[APIUsageKey]APIUsageCounts{}}

// RecordAPIUsage counts one public API request in process memory. It never
// touches the database; RunAPIUsageFlusher adds the totals periodically.
func RecordAPIUsage(siteID, protocol, typeKey, apiKeyID string, status int, cacheHit bool, duration time.Duration, at time.Time) {
	key := APIUsageKey{
		SiteID:      siteID,
		Hour:        at.UTC().Truncate(time.Hour),
		Protocol:    protocol,
		TypeKey:     typeKey,
		APIKeyID:    apiKeyID,
		StatusClass: int16(min(max(status/100, 1), 5)),
	}
	delta := APIUsageCounts{Requests: 1, DurationMS: duration.Milliseconds()}
	if cacheHit {
		delta.CacheHits = 1
	}
	apiUsage.add(key, delta)
}

func (r *apiUsageRecorder) add(key APIUsageKey, delta APIUsageCounts) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.addLocked(key, delta)
}

func (r *apiUsageRecorder) addLocked(key APIUsageKey, delta APIUsageCounts) {
	current, exists := r.pending[key]
	if !exists && len(r.pending) >= apiUsageMaxPending {
		r.dropped += delta.Requests
		return
	}
	current.Requests += delta.Requests
	current.CacheHits += delta.CacheHits
	current.DurationMS += delta.DurationMS
	r.pending[key] = current
}

func (r *apiUsageRecorder) take() (map[APIUsageKey]APIUsageCounts, int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	batch, dropped := r.pending, r.dropped
	r.pending, r.dropped = make(map[APIUsageKey]APIUsageCounts, len(batch)), 0
	return batch, dropped
}

// restore merges a batch that failed to flush back into memory so the next
// flush retries it.
func (r *apiUsageRecorder) restore(batch map[APIUsageKey]APIUsageCounts) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, counts := range batch {
		r.addLocked(key, counts)
	}
}

// RunAPIUsageFlusher adds this API process's counters to the hourly rollup
// once a minute. Counters stay in memory while maintenance mode or a database
// failure blocks writes. Call FlushAPIUsage after HTTP drain for the remainder.
func RunAPIUsageFlusher(ctx context.Context) {
	ticker := time.NewTicker(apiUsageFlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			flushAPIUsageOutsideMaintenance(ctx)
		}
	}
}

// FlushAPIUsage writes the remaining counters during shutdown.
func FlushAPIUsage() {
	ctx, cancel := context.WithTimeout(context.Background(), apiUsageFinalTimeout)
	defer cancel()
	flushAPIUsageOutsideMaintenance(ctx)
}

// flushAPIUsageOutsideMaintenance never waits for maintenance to end: an update
// stops this process during it, and waiting would only prolong the downtime.
func flushAPIUsageOutsideMaintenance(ctx context.Context) {
	leave, admitted := TryEnterAPIRequest()
	if !admitted {
		return
	}
	defer leave()
	if err := FlushAPIUsageWithDB(ctx, database.GetDB()); err != nil {
		slog.Error("Api usage flush error", "error", err)
	}
}

// FlushAPIUsageWithDB adds all pending counters to api_usage_hourly. Rows for
// sites deleted since the request are discarded. On failure the batch is
// restored for the next attempt.
func FlushAPIUsageWithDB(ctx context.Context, db *gorm.DB) error {
	batch, dropped := apiUsage.take()
	if dropped > 0 {
		slog.Warn("API usage counters dropped", "event", "api_usage_dropped", "requests", dropped, "reason", "pending_limit")
	}
	if len(batch) == 0 {
		return nil
	}
	keys := make([]APIUsageKey, 0, len(batch))
	for key := range batch {
		keys = append(keys, key)
	}
	// A stable row order keeps concurrent flushes from several API processes
	// from deadlocking on each other's row locks.
	sort.Slice(keys, func(i, j int) bool { return apiUsageKeyLess(keys[i], keys[j]) })

	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for start := 0; start < len(keys); start += apiUsageInsertChunk {
			chunk := keys[start:min(start+apiUsageInsertChunk, len(keys))]
			if err := upsertAPIUsage(tx, chunk, batch); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		apiUsage.restore(batch)
	}
	return err
}

func upsertAPIUsage(tx *gorm.DB, keys []APIUsageKey, batch map[APIUsageKey]APIUsageCounts) error {
	var sql strings.Builder
	sql.WriteString(`INSERT INTO api_usage_hourly
		(site_id, hour, protocol, type_key, api_key_id, status_class, requests, cache_hits, duration_ms)
		SELECT v.site_id, v.hour, v.protocol, v.type_key, v.api_key_id, v.status_class, v.requests, v.cache_hits, v.duration_ms
		FROM (VALUES `)
	args := make([]interface{}, 0, len(keys)*9)
	for i, key := range keys {
		if i > 0 {
			sql.WriteString(",")
		}
		sql.WriteString("(?::text, ?::timestamptz, ?::text, ?::text, ?::text, ?::smallint, ?::bigint, ?::bigint, ?::bigint)")
		counts := batch[key]
		args = append(args, key.SiteID, key.Hour, key.Protocol, key.TypeKey, key.APIKeyID, key.StatusClass,
			counts.Requests, counts.CacheHits, counts.DurationMS)
	}
	sql.WriteString(`) AS v(site_id, hour, protocol, type_key, api_key_id, status_class, requests, cache_hits, duration_ms)
		WHERE EXISTS (SELECT 1 FROM sites s WHERE s.id = v.site_id)
		ON CONFLICT (site_id, hour, protocol, type_key, api_key_id, status_class) DO UPDATE SET
			requests = api_usage_hourly.requests + EXCLUDED.requests,
			cache_hits = api_usage_hourly.cache_hits + EXCLUDED.cache_hits,
			duration_ms = api_usage_hourly.duration_ms + EXCLUDED.duration_ms`)
	return tx.Exec(sql.String(), args...).Error
}

func apiUsageKeyLess(a, b APIUsageKey) bool {
	if a.SiteID != b.SiteID {
		return a.SiteID < b.SiteID
	}
	if !a.Hour.Equal(b.Hour) {
		return a.Hour.Before(b.Hour)
	}
	if a.Protocol != b.Protocol {
		return a.Protocol < b.Protocol
	}
	if a.TypeKey != b.TypeKey {
		return a.TypeKey < b.TypeKey
	}
	if a.APIKeyID != b.APIKeyID {
		return a.APIKeyID < b.APIKeyID
	}
	return a.StatusClass < b.StatusClass
}

func cleanupAPIUsageAt(ctx context.Context, db *gorm.DB, retention time.Duration, now time.Time) error {
	cutoff := now.UTC().Add(-retention)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		result := db.WithContext(ctx).Exec(`
			DELETE FROM api_usage_hourly
			WHERE ctid IN (
				SELECT ctid FROM api_usage_hourly
				WHERE hour < ?
				LIMIT ?
			)`, cutoff, retentionCleanupBatchSize)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected < int64(retentionCleanupBatchSize) {
			return nil
		}
	}
}

// DeleteExpiredAPIUsageForTests runs the deterministic cleanup pass used by
// PostgreSQL integration tests. Production callers use the elected worker.
func DeleteExpiredAPIUsageForTests(ctx context.Context, db *gorm.DB, now time.Time) error {
	return cleanupAPIUsageAt(ctx, db, GetSettings().GetAPIUsageRetention(), now)
}

func TakeAPIUsageForTests() map[APIUsageKey]APIUsageCounts {
	batch, _ := apiUsage.take()
	return batch
}
