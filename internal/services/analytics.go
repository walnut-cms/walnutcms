package services

import (
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
)

const (
	analyticsCacheTTL        = time.Minute
	analyticsCacheMaxEntries = 256
	analyticsTopLimit        = 10
)

// ErrInvalidAnalyticsRange is returned for ranges other than 7, 30, or 90 days.
var ErrInvalidAnalyticsRange = errors.New("range must be 7, 30, or 90 days")

type DailyCount struct {
	Date  string `json:"date"`
	Count int64  `json:"count"`
}

type APIUsageDay struct {
	Date     string `json:"date"`
	Requests int64  `json:"requests"`
	Errors   int64  `json:"errors"`
}

type APIUsageBreakdown struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Requests int64  `json:"requests"`
}

type ContentAnalytics struct {
	Published      int64        `json:"published"`
	PublishedDaily []DailyCount `json:"published_daily"`
}

type FormAnalytics struct {
	Submissions int64        `json:"submissions"`
	Spam        int64        `json:"spam"`
	Daily       []DailyCount `json:"daily"`
}

type AssetAnalytics struct {
	Total      int64        `json:"total"`
	TotalBytes int64        `json:"total_bytes"`
	Uploaded   int64        `json:"uploaded"`
	Daily      []DailyCount `json:"daily"`
}

type APIUsageAnalytics struct {
	Requests      int64               `json:"requests"`
	ClientErrors  int64               `json:"client_errors"`
	ServerErrors  int64               `json:"server_errors"`
	CacheHits     int64               `json:"cache_hits"`
	AvgDurationMS int64               `json:"avg_duration_ms"`
	Daily         []APIUsageDay       `json:"daily"`
	Protocols     []APIUsageBreakdown `json:"protocols"`
	ContentTypes  []APIUsageBreakdown `json:"content_types"`
	APIKeys       []APIUsageBreakdown `json:"api_keys"`
}

// SiteAnalytics is the lightweight analytics summary for one site. Every
// figure comes from indexed aggregates over a fixed window; API usage is read
// from the hourly rollup, never from per-request rows.
type SiteAnalytics struct {
	RangeDays   int                  `json:"range_days"`
	Timezone    string               `json:"timezone"`
	GeneratedAt time.Time            `json:"generated_at"`
	Content     ContentAnalytics     `json:"content"`
	Forms       FormAnalytics        `json:"forms"`
	Assets      AssetAnalytics       `json:"assets"`
	Webhooks    webhooksvc.SiteStats `json:"webhooks"`
	API         APIUsageAnalytics    `json:"api"`
}

type analyticsCacheEntry struct {
	value     *SiteAnalytics
	expiresAt time.Time
}

var (
	analyticsCacheMu sync.Mutex
	analyticsCache   = map[string]analyticsCacheEntry{}
)

// AnalyticsLocation resolves an IANA timezone name, falling back to UTC.
func AnalyticsLocation(name string) *time.Location {
	if name == "" {
		return time.UTC
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return location
}

// GetSiteAnalytics returns the summary for the last rangeDays local days,
// cached briefly per process so dashboard refreshes cost no extra queries.
func GetSiteAnalytics(db *gorm.DB, siteID string, rangeDays int, location *time.Location) (*SiteAnalytics, error) {
	if rangeDays != 7 && rangeDays != 30 && rangeDays != 90 {
		return nil, ErrInvalidAnalyticsRange
	}
	now := time.Now()
	cacheKey := siteID + "|" + location.String() + "|" + strconv.Itoa(rangeDays)
	analyticsCacheMu.Lock()
	if entry, ok := analyticsCache[cacheKey]; ok && now.Before(entry.expiresAt) {
		analyticsCacheMu.Unlock()
		return entry.value, nil
	}
	analyticsCacheMu.Unlock()

	result, err := computeSiteAnalytics(db, siteID, rangeDays, location, now)
	if err != nil {
		return nil, err
	}

	analyticsCacheMu.Lock()
	if len(analyticsCache) >= analyticsCacheMaxEntries {
		for key, entry := range analyticsCache {
			if !now.Before(entry.expiresAt) {
				delete(analyticsCache, key)
			}
		}
		if len(analyticsCache) >= analyticsCacheMaxEntries {
			analyticsCache = map[string]analyticsCacheEntry{}
		}
	}
	analyticsCache[cacheKey] = analyticsCacheEntry{value: result, expiresAt: now.Add(analyticsCacheTTL)}
	analyticsCacheMu.Unlock()
	return result, nil
}

func computeSiteAnalytics(db *gorm.DB, siteID string, rangeDays int, location *time.Location, now time.Time) (*SiteAnalytics, error) {
	local := now.In(location)
	start := time.Date(local.Year(), local.Month(), local.Day()-(rangeDays-1), 0, 0, 0, 0, location)
	window := newAnalyticsWindow(start, rangeDays)
	result := &SiteAnalytics{RangeDays: rangeDays, Timezone: location.String(), GeneratedAt: now.UTC()}

	// Partial index idx_content_entries_published covers this scan.
	published, err := dailyCounts(db.Table("content_entries").
		Where("site_id = ? AND published_version_id IS NOT NULL AND is_archived = FALSE AND published_at >= ?", siteID, start),
		"published_at", window)
	if err != nil {
		return nil, err
	}
	result.Content.PublishedDaily, result.Content.Published = fillDailyCounts(window.days, published)

	var forms []struct {
		Bucket int
		Count  int64
		Spam   int64
	}
	if err := db.Table("form_responses").
		Select(window.bucketSQL("submitted_at")+" AS bucket, COUNT(*) FILTER (WHERE NOT is_spam) AS count, COUNT(*) FILTER (WHERE is_spam) AS spam", window.bounds).
		Where("site_id = ? AND submitted_at >= ?", siteID, start).
		Group("bucket").Scan(&forms).Error; err != nil {
		return nil, err
	}
	formCounts := make(map[string]int64, len(forms))
	for _, row := range forms {
		if day, ok := window.day(row.Bucket); ok {
			formCounts[day] = row.Count
			result.Forms.Spam += row.Spam
		}
	}
	result.Forms.Daily, result.Forms.Submissions = fillDailyCounts(window.days, formCounts)

	uploads, err := dailyCounts(db.Table("assets").
		Where("site_id = ? AND deletion_pending = FALSE AND created_at >= ?", siteID, start),
		"created_at", window)
	if err != nil {
		return nil, err
	}
	result.Assets.Daily, result.Assets.Uploaded = fillDailyCounts(window.days, uploads)
	storage, err := SiteAssetStorageTotals(db, siteID)
	if err != nil {
		return nil, err
	}
	result.Assets.Total, result.Assets.TotalBytes = storage.Total, storage.TotalBytes

	if result.Webhooks, err = webhooksvc.NewService(db).SiteStats(siteID); err != nil {
		return nil, err
	}

	if result.API, err = apiUsageAnalytics(db, siteID, start, window); err != nil {
		return nil, err
	}
	return result, nil
}

// analyticsWindow holds the local days of a range and their boundaries.
// Day boundaries are resolved in Go and sent to Postgres as absolute
// instants, so SQL never depends on the database's own time zone catalogue,
// which need not match the names Go and browsers use.
type analyticsWindow struct {
	days []string
	// bounds is a timestamptz[] literal: the start of each day followed by
	// the end of the last one, as required by width_bucket.
	bounds string
}

func newAnalyticsWindow(start time.Time, rangeDays int) analyticsWindow {
	window := analyticsWindow{days: make([]string, rangeDays)}
	var bounds strings.Builder
	bounds.WriteByte('{')
	for i := 0; i <= rangeDays; i++ {
		day := start.AddDate(0, 0, i)
		if i < rangeDays {
			window.days[i] = day.Format(time.DateOnly)
		}
		if i > 0 {
			bounds.WriteByte(',')
		}
		bounds.WriteString(day.Format(time.RFC3339))
	}
	bounds.WriteByte('}')
	window.bounds = bounds.String()
	return window
}

// bucketSQL places column into the window's days. It takes window.bounds as
// its only argument and yields 1..len(days) inside the window, 0 before it,
// and len(days)+1 after it.
func (w analyticsWindow) bucketSQL(column string) string {
	return "width_bucket(" + column + ", ?::timestamptz[])"
}

// day maps a bucketSQL result to its local date, rejecting buckets outside
// the window.
func (w analyticsWindow) day(bucket int) (string, bool) {
	if bucket < 1 || bucket > len(w.days) {
		return "", false
	}
	return w.days[bucket-1], true
}

func dailyCounts(query *gorm.DB, column string, window analyticsWindow) (map[string]int64, error) {
	var rows []struct {
		Bucket int
		Count  int64
	}
	if err := query.Select(window.bucketSQL(column)+" AS bucket, COUNT(*) AS count", window.bounds).
		Group("bucket").Scan(&rows).Error; err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(rows))
	for _, row := range rows {
		if day, ok := window.day(row.Bucket); ok {
			counts[day] = row.Count
		}
	}
	return counts, nil
}

// apiUsageAnalytics reads the hourly rollup. Hours are assigned to the local
// day containing their start, so zones with sub-hour offsets are approximate.
func apiUsageAnalytics(db *gorm.DB, siteID string, start time.Time, window analyticsWindow) (APIUsageAnalytics, error) {
	var result APIUsageAnalytics
	rollup := db.Table("api_usage_hourly").Where("site_id = ? AND hour >= ?", siteID, start.UTC().Truncate(time.Hour))

	var daily []struct {
		Bucket   int
		Requests int64
		Errors   int64
	}
	if err := rollup.Session(&gorm.Session{}).
		Select(window.bucketSQL("hour")+" AS bucket, SUM(requests) AS requests, COALESCE(SUM(requests) FILTER (WHERE status_class >= 4), 0) AS errors", window.bounds).
		Group("bucket").Scan(&daily).Error; err != nil {
		return result, err
	}
	result.Daily = make([]APIUsageDay, len(window.days))
	for i, day := range window.days {
		result.Daily[i].Date = day
	}
	for _, row := range daily {
		if _, ok := window.day(row.Bucket); ok {
			result.Daily[row.Bucket-1].Requests = row.Requests
			result.Daily[row.Bucket-1].Errors = row.Errors
		}
	}

	var dimensions []struct {
		Protocol    string
		TypeKey     string
		APIKeyID    string
		StatusClass int16
		Requests    int64
		CacheHits   int64
		DurationMS  int64
	}
	if err := rollup.Session(&gorm.Session{}).
		Select("protocol, type_key, api_key_id, status_class, SUM(requests) AS requests, SUM(cache_hits) AS cache_hits, SUM(duration_ms) AS duration_ms").
		Group("protocol, type_key, api_key_id, status_class").Scan(&dimensions).Error; err != nil {
		return result, err
	}
	protocols, types, keys := map[string]int64{}, map[string]int64{}, map[string]int64{}
	var durationMS int64
	for _, row := range dimensions {
		result.Requests += row.Requests
		result.CacheHits += row.CacheHits
		durationMS += row.DurationMS
		switch row.StatusClass {
		case 4:
			result.ClientErrors += row.Requests
		case 5:
			result.ServerErrors += row.Requests
		}
		protocols[row.Protocol] += row.Requests
		if row.TypeKey != "" {
			types[row.TypeKey] += row.Requests
		}
		keys[row.APIKeyID] += row.Requests
	}
	if result.Requests > 0 {
		result.AvgDurationMS = durationMS / result.Requests
	}

	result.Protocols = topBreakdown(protocols, len(protocols), func(key string) string {
		if key == models.APIUsageProtocolGraphQL {
			return "GraphQL"
		}
		return "REST"
	})

	typeNames, err := labelsFor(db.Model(&models.ContentType{}).Where("site_id = ?", siteID), "key", "name", types)
	if err != nil {
		return result, err
	}
	result.ContentTypes = topBreakdown(types, analyticsTopLimit, func(key string) string {
		if name := typeNames[key]; name != "" {
			return name
		}
		return key
	})

	keyNames, err := labelsFor(db.Model(&models.SiteAPIKey{}).Where("site_id = ?", siteID), "id", "name", keys)
	if err != nil {
		return result, err
	}
	result.APIKeys = topBreakdown(keys, analyticsTopLimit, func(key string) string {
		if key == "" {
			return "No API key"
		}
		if name := keyNames[key]; name != "" {
			return name
		}
		return "Deleted key"
	})
	return result, nil
}

// labelsFor loads display names for the breakdown keys that actually occurred.
func labelsFor(query *gorm.DB, keyColumn, labelColumn string, counts map[string]int64) (map[string]string, error) {
	keys := make([]string, 0, len(counts))
	for key := range counts {
		if key != "" {
			keys = append(keys, key)
		}
	}
	labels := make(map[string]string, len(keys))
	if len(keys) == 0 {
		return labels, nil
	}
	var rows []struct {
		Key   string
		Label string
	}
	if err := query.Select(keyColumn+"::text AS key, "+labelColumn+" AS label").
		Where(keyColumn+"::text IN ?", keys).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		labels[row.Key] = row.Label
	}
	return labels, nil
}

func topBreakdown(counts map[string]int64, limit int, label func(string) string) []APIUsageBreakdown {
	items := make([]APIUsageBreakdown, 0, len(counts))
	for key, requests := range counts {
		items = append(items, APIUsageBreakdown{Key: key, Label: label(key), Requests: requests})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Requests != items[j].Requests {
			return items[i].Requests > items[j].Requests
		}
		return items[i].Key < items[j].Key
	})
	if len(items) > limit {
		items = items[:limit]
	}
	return items
}

func fillDailyCounts(days []string, counts map[string]int64) ([]DailyCount, int64) {
	series := make([]DailyCount, len(days))
	var total int64
	for i, day := range days {
		series[i] = DailyCount{Date: day, Count: counts[day]}
		total += counts[day]
	}
	return series, total
}

// ResetAnalyticsForTests clears cached summaries and pending API counters so
// each integration test starts from its own database state.
func ResetAnalyticsForTests() {
	analyticsCacheMu.Lock()
	analyticsCache = map[string]analyticsCacheEntry{}
	analyticsCacheMu.Unlock()
	apiUsage.take()
}
