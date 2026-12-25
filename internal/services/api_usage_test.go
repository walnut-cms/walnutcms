package services

import (
	"strings"
	"testing"
	"time"
)

func TestRecordAPIUsageAggregatesPerHour(t *testing.T) {
	TakeAPIUsageForTests()
	at := time.Date(2026, 10, 20, 9, 42, 0, 0, time.FixedZone("IST", 5*3600+1800))
	RecordAPIUsage("site", "rest", "article", "", 200, true, 40*time.Millisecond, at)
	RecordAPIUsage("site", "rest", "article", "", 204, false, 20*time.Millisecond, at.Add(10*time.Minute))
	RecordAPIUsage("site", "rest", "", "", 503, false, time.Millisecond, at)
	RecordAPIUsage("site", "rest", "", "", 0, false, 0, at)

	pending := TakeAPIUsageForTests()
	hour := time.Date(2026, 10, 20, 4, 0, 0, 0, time.UTC)
	ok := pending[APIUsageKey{SiteID: "site", Hour: hour, Protocol: "rest", TypeKey: "article", StatusClass: 2}]
	if ok.Requests != 2 || ok.CacheHits != 1 || ok.DurationMS != 60 {
		t.Fatalf("2xx counters = %#v", ok)
	}
	if failed := pending[APIUsageKey{SiteID: "site", Hour: hour, Protocol: "rest", StatusClass: 5}]; failed.Requests != 1 {
		t.Fatalf("5xx counters = %#v", failed)
	}
	// Out-of-range statuses are clamped into the stored 1..5 classes.
	if clamped := pending[APIUsageKey{SiteID: "site", Hour: hour, Protocol: "rest", StatusClass: 1}]; clamped.Requests != 1 {
		t.Fatalf("clamped counters = %#v", clamped)
	}
	if len(TakeAPIUsageForTests()) != 0 {
		t.Fatal("take must drain pending counters")
	}
}

func TestAPIUsageRecorderBoundsPendingKeys(t *testing.T) {
	recorder := &apiUsageRecorder{pending: map[APIUsageKey]APIUsageCounts{}}
	for i := range apiUsageMaxPending + 5 {
		recorder.add(APIUsageKey{SiteID: "site", StatusClass: int16(i%5 + 1), TypeKey: string(rune('a' + i%26)), APIKeyID: time.Duration(i).String()}, APIUsageCounts{Requests: 1})
	}
	batch, dropped := recorder.take()
	if len(batch) != apiUsageMaxPending || dropped != 5 {
		t.Fatalf("pending=%d dropped=%d", len(batch), dropped)
	}
	// Existing keys keep accumulating after the bound is reached.
	recorder.restore(batch)
	for key := range batch {
		recorder.add(key, APIUsageCounts{Requests: 1})
		if got := recorder.pending[key].Requests; got != 2 {
			t.Fatalf("existing key requests = %d, want 2", got)
		}
		break
	}
}

func TestAnalyticsDaysAndFill(t *testing.T) {
	location := AnalyticsLocation("Asia/Kolkata")
	start := time.Date(2026, 3, 30, 0, 0, 0, 0, location)
	window := newAnalyticsWindow(start, 7)
	days := window.days
	if days[0] != "2026-03-30" || days[6] != "2026-04-05" {
		t.Fatalf("days = %v", days)
	}
	if !strings.HasPrefix(window.bounds, "{2026-03-30T00:00:00+05:30,") || !strings.HasSuffix(window.bounds, ",2026-04-06T00:00:00+05:30}") {
		t.Fatalf("bounds = %s", window.bounds)
	}
	if day, ok := window.day(1); !ok || day != "2026-03-30" {
		t.Fatalf("bucket 1 = %q %v", day, ok)
	}
	if _, ok := window.day(0); ok {
		t.Fatal("bucket before the window must be rejected")
	}
	if _, ok := window.day(8); ok {
		t.Fatal("bucket after the window must be rejected")
	}
	// Each bound is local midnight, so days stay aligned across DST changes.
	newYork := AnalyticsLocation("America/New_York")
	dst := newAnalyticsWindow(time.Date(2026, 3, 7, 0, 0, 0, 0, newYork), 2)
	if dst.bounds != "{2026-03-07T00:00:00-05:00,2026-03-08T00:00:00-05:00,2026-03-09T00:00:00-04:00}" {
		t.Fatalf("dst bounds = %s", dst.bounds)
	}
	series, total := fillDailyCounts(days, map[string]int64{"2026-03-31": 3, "2026-04-05": 2, "2026-01-01": 9})
	if total != 5 || series[1].Count != 3 || series[0].Count != 0 || len(series) != 7 {
		t.Fatalf("series = %#v total = %d", series, total)
	}
	if AnalyticsLocation("Not/AZone") != time.UTC || AnalyticsLocation("") != time.UTC {
		t.Fatal("unknown timezones must fall back to UTC")
	}
}

func TestTopBreakdownOrdersAndLimits(t *testing.T) {
	items := topBreakdown(map[string]int64{"a": 1, "b": 5, "c": 5, "d": 2}, 3, func(key string) string { return "label-" + key })
	if len(items) != 3 || items[0].Key != "b" || items[1].Key != "c" || items[2].Key != "d" || items[0].Label != "label-b" {
		t.Fatalf("items = %#v", items)
	}
}

func TestGetSiteAnalyticsRejectsUnsupportedRange(t *testing.T) {
	if _, err := GetSiteAnalytics(nil, "site", 14, time.UTC); err != ErrInvalidAnalyticsRange {
		t.Fatalf("err = %v", err)
	}
}

func TestFlushAPIUsageDoesNotWaitForMaintenance(t *testing.T) {
	TakeAPIUsageForTests()
	gate := installTestAPITrafficGate(t)
	RecordAPIUsage("site", "rest", "article", "", 200, false, time.Millisecond, time.Now())

	// An update holds the gate until the next release runs.
	gate.requests.Lock()
	defer gate.requests.Unlock()
	flushed := make(chan struct{})
	go func() {
		defer close(flushed)
		FlushAPIUsage()
	}()
	select {
	case <-flushed:
	case <-time.After(5 * time.Second):
		t.Fatal("the final flush waited for maintenance to end")
	}
	if len(TakeAPIUsageForTests()) != 1 {
		t.Fatal("counters were lost instead of staying in memory")
	}
}
