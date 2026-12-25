package observability

import (
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestScrapesUseSnapshotsAndExposeCollectorFailure(t *testing.T) {
	m := New()
	m.update("plugins", map[string]float64{"plugins_failed": 2}, nil)
	m.update("plugins", nil, errors.New("database unavailable"))
	m.AuditLost.Inc()
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	for _, expected := range []string{`walnutcms_collector_up{component="plugins"} 0`, "walnutcms_plugins_failed 2", "walnutcms_audit_lost_total 1"} {
		if !strings.Contains(w.Body.String(), expected) {
			t.Fatalf("missing %q in scrape", expected)
		}
	}
	if w.Code != 200 {
		t.Fatalf("scrape failed: %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "database unavailable") {
		t.Fatal("error details exposed")
	}
	m.update("plugins", map[string]float64{"plugins_failed": 0}, nil)
	if _, err := m.Registry.Gather(); err != nil {
		t.Fatal(err)
	}
}

func TestProbePanicDoesNotStopOtherComponents(t *testing.T) {
	m := New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Run(ctx, []Probe{
			{Name: "broken", Read: func(context.Context) (map[string]float64, error) { panic("failure") }},
			{Name: "healthy", Read: func(probeCtx context.Context) (map[string]float64, error) {
				if _, ok := probeCtx.Deadline(); !ok {
					t.Error("probe has no deadline")
				}
				cancel()
				return map[string]float64{"plugins_failed": 0}, nil
			}},
		})
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("collector did not stop")
	}
	if m.snapshots["broken"].up || !m.snapshots["healthy"].up {
		t.Fatalf("unexpected snapshots: %+v", m.snapshots)
	}
	if _, err := readProbe(ctx, func(context.Context) (map[string]float64, error) { return map[string]float64{"unknown": 1}, nil }); err == nil {
		t.Fatal("unregistered metric accepted")
	}
}

func TestOccupiedMetricsPortReturnsWithoutStoppingApplication(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	Serve(context.Background(), listener.Addr().String(), New().Handler())
}
