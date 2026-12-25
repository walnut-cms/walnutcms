package observability

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestScrapeIncludesRuntimePoolAndHTTPMetrics(t *testing.T) {
	m := New()
	pool := sql.OpenDB(nil)
	defer pool.Close()
	current := pool
	m.RegisterDBPool("main", func() *sql.DB { return current })
	m.ObserveHTTPRequest(http.MethodGet, "/api/v1/{site}/content/{typeKey}", http.StatusOK, 20*time.Millisecond)
	m.ObserveHTTPRequest("PROPFIND", "", http.StatusNotFound, time.Millisecond)

	body := scrape(t, m)
	for _, expected := range []string{
		"go_goroutines",
		`go_sql_open_connections{db_name="main"}`,
		`walnutcms_http_request_duration_seconds_count{method="GET",route="/api/v1/{site}/content/{typeKey}",status="2xx"} 1`,
		`walnutcms_http_request_duration_seconds_count{method="other",route="unmatched",status="4xx"} 1`,
	} {
		if !strings.Contains(body, expected) {
			t.Fatalf("missing %q in scrape", expected)
		}
	}

	current = nil
	if body := scrape(t, m); strings.Contains(body, "go_sql_open_connections") {
		t.Fatal("pool metrics reported without a pool")
	}
}

func scrape(t *testing.T, m *Metrics) string {
	t.Helper()
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("scrape failed: %d %s", w.Code, w.Body.String())
	}
	return w.Body.String()
}
