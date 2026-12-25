package observability

import (
	"database/sql"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// registerRuntimeCollectors exports Go runtime and process resource metrics,
// which locate memory growth, goroutine leaks, and CPU saturation.
func (m *Metrics) registerRuntimeCollectors() {
	m.Registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	m.HTTPRequests = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "walnutcms",
		Name:      "http_request_duration_seconds",
		Help:      "HTTP request latency by method, matched route pattern, and status class.",
		Buckets:   prometheus.DefBuckets,
	}, []string{"method", "route", "status"})
	m.Registry.MustRegister(m.HTTPRequests)
}

// ObserveHTTPRequest records one request. route must be a router pattern, not
// a raw path, so label values stay bounded.
func (m *Metrics) ObserveHTTPRequest(method, route string, status int, duration time.Duration) {
	if route == "" {
		route = "unmatched"
	}
	m.HTTPRequests.WithLabelValues(boundedMethod(method), route, statusClass(status)).Observe(duration.Seconds())
}

func boundedMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	}
	return "other"
}

func statusClass(status int) string {
	if status < 100 || status > 599 {
		return "other"
	}
	return strconv.Itoa(status/100) + "xx"
}

// RegisterDBPool exports connection pool statistics, including waits for a
// free connection. pool is called on every scrape, so a pool replaced after a
// reconnect or restore is reported without re-registration; nil skips it.
func (m *Metrics) RegisterDBPool(name string, pool func() *sql.DB) {
	m.Registry.MustRegister(&dbPoolCollector{name: name, pool: pool})
}

type dbPoolCollector struct {
	name string
	pool func() *sql.DB
}

func (c *dbPoolCollector) Describe(ch chan<- *prometheus.Desc) {
	collectors.NewDBStatsCollector(nil, c.name).Describe(ch)
}

func (c *dbPoolCollector) Collect(ch chan<- prometheus.Metric) {
	if db := c.pool(); db != nil {
		collectors.NewDBStatsCollector(db, c.name).Collect(ch)
	}
}
