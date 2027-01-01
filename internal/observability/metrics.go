// Package observability records bounded operational metrics without performing
// network or database I/O on application failure paths or during scrapes.
package observability

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var Default = New()

type Metrics struct {
	Registry            *prometheus.Registry
	PluginFailures      *prometheus.CounterVec
	PluginPanics        prometheus.Counter
	WebhookDeliveries   *prometheus.CounterVec
	WebhookErrors       *prometheus.CounterVec
	AuditQueued         prometheus.Counter
	AuditLost           prometheus.Counter
	AuditReplayed       prometheus.Counter
	AuditReplayFailures prometheus.Counter
	BackupRuns          *prometheus.CounterVec
	HTTPRequests        *prometheus.HistogramVec
	mu                  sync.RWMutex
	snapshots           map[string]snapshot
	descriptors         map[string]*prometheus.Desc
}

type snapshot struct {
	values      map[string]float64
	up          bool
	lastSuccess float64
}

// Gauge names and label sets are fixed. No site IDs, URLs, payloads, plugin
// errors, or user information can create unbounded time series.
var gaugeHelp = map[string]string{
	"maintenance_active":                            "Whether this process is in maintenance mode.",
	"plugins_failed":                                "Enabled plugins with persisted failed health.",
	"plugin_restarts":                               "Persisted restart count across installed plugins (a gauge, may decrease on removal or restore).",
	"webhook_outbox_pending":                        "Non-test outbox events awaiting dispatch.",
	"webhook_outbox_oldest_timestamp_seconds":       "Oldest undispatched event timestamp, or zero if empty.",
	"webhook_deliveries_pending":                    "Non-test pending or processing deliveries for active endpoints.",
	"webhook_delivery_oldest_due_timestamp_seconds": "Oldest overdue next-attempt or expired lease timestamp, or zero.",
	"audit_queue_bytes":                             "Encrypted audit payload and key bytes in the local retry store.",
	"audit_queue_capacity_bytes":                    "Maximum payload and key bytes in the local audit retry store.",
	"audit_queue_events":                            "Events awaiting replay in the local audit store.",
	"backup_enabled":                                "Whether scheduled backups are enabled.",
	"backup_last_success_timestamp_seconds":         "Completion timestamp of the latest retained successful backup, or zero.",
	"backup_freshness_deadline_timestamp_seconds":   "Deadline for a successful scheduled backup, excluding alert grace time; zero when disabled.",
	"backup_next_scheduled_timestamp_seconds":       "Next scheduled backup timestamp, or zero.",
	"backup_oldest_run_timestamp_seconds":           "Creation timestamp of the oldest pending or running backup, or zero.",
	"restore_oldest_run_timestamp_seconds":          "Creation timestamp of the oldest pending or running restore, or zero.",
}

func New() *Metrics {
	m := &Metrics{Registry: prometheus.NewRegistry(), snapshots: make(map[string]snapshot), descriptors: make(map[string]*prometheus.Desc)}
	counter := func(name, help string) prometheus.Counter {
		c := prometheus.NewCounter(prometheus.CounterOpts{Namespace: "walnutcms", Name: name, Help: help})
		m.Registry.MustRegister(c)
		return c
	}
	vector := func(name, help, label string, values ...string) *prometheus.CounterVec {
		c := prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "walnutcms", Name: name, Help: help}, []string{label})
		m.Registry.MustRegister(c)
		for _, value := range values {
			c.WithLabelValues(value)
		}
		return c
	}
	m.PluginFailures = vector("plugin_failures_total", "Plugin failure detections in this process.", "operation", "start", "runtime", "exit")
	m.PluginPanics = counter("plugin_panics_total", "Recovered plugin panics in this process.")
	m.WebhookDeliveries = vector("webhook_delivery_results_total", "Committed delivery attempt outcomes, excluding test deliveries.", "outcome", "succeeded", "retry", "failed")
	m.WebhookErrors = vector("webhook_errors_total", "Webhook infrastructure errors.", "operation", "dispatch", "claim", "lease", "log", "finalize", "cleanup")
	m.AuditQueued = counter("audit_queued_total", "Audit events committed to retry storage after database failure.")
	m.AuditLost = counter("audit_lost_total", "Audit events lost because both database and retry storage failed.")
	m.AuditReplayed = counter("audit_replayed_total", "Queued audit events successfully replayed and acknowledged.")
	m.AuditReplayFailures = counter("audit_replay_failures_total", "Audit replay event or queue-read failures.")
	m.BackupRuns = vector("backup_results_total", "Backup and restore execution outcomes in this process.", "outcome", "backup_succeeded", "backup_failed", "restore_succeeded", "restore_failed")
	for name, help := range gaugeHelp {
		m.descriptors[name] = prometheus.NewDesc("walnutcms_"+name, help, nil, nil)
	}
	m.descriptors["collector_up"] = prometheus.NewDesc("walnutcms_collector_up", "Whether the latest background collection succeeded.", []string{"component"}, nil)
	m.descriptors["collector_last_success_timestamp_seconds"] = prometheus.NewDesc("walnutcms_collector_last_success_timestamp_seconds", "Last successful background collection timestamp, or zero.", []string{"component"}, nil)
	m.Registry.MustRegister(m)
	m.registerRuntimeCollectors()
	return m
}

func (m *Metrics) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range m.descriptors {
		ch <- desc
	}
}

func (m *Metrics) Collect(ch chan<- prometheus.Metric) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for component, state := range m.snapshots {
		up := 0.0
		if state.up {
			up = 1
		}
		ch <- prometheus.MustNewConstMetric(m.descriptors["collector_up"], prometheus.GaugeValue, up, component)
		ch <- prometheus.MustNewConstMetric(m.descriptors["collector_last_success_timestamp_seconds"], prometheus.GaugeValue, state.lastSuccess, component)
		for name, value := range state.values {
			ch <- prometheus.MustNewConstMetric(m.descriptors[name], prometheus.GaugeValue, value)
		}
	}
}

func (m *Metrics) update(component string, values map[string]float64, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state := m.snapshots[component]
	state.up = err == nil
	if err == nil {
		state.values = values
		state.lastSuccess = float64(time.Now().Unix())
	}
	m.snapshots[component] = state
}

func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{Timeout: 5 * time.Second, MaxRequestsInFlight: 2})
}

type Probe struct {
	Name string
	Read func(context.Context) (map[string]float64, error)
}

// Run polls sequentially with a per-probe deadline. Database probes use that
// context, and local queue access has its own bounded lock timeout. Scraping
// always reads the last snapshot; it never starts or duplicates collection.
func (m *Metrics) Run(ctx context.Context, probes []Probe) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		for _, probe := range probes {
			if ctx.Err() != nil {
				return
			}
			probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			values, err := readProbe(probeCtx, probe.Read)
			cancel()
			m.update(probe.Name, values, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func readProbe(ctx context.Context, read func(context.Context) (map[string]float64, error)) (values map[string]float64, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("metrics collection panicked: %T", recovered)
		}
	}()
	values, err = read(ctx)
	if err == nil {
		for name := range values {
			if _, ok := gaugeHelp[name]; !ok {
				return nil, fmt.Errorf("unknown gauge %q", name)
			}
		}
	}
	return values, err
}
