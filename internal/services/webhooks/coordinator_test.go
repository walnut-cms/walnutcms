package webhooks

import (
	"context"
	"testing"
	"time"
)

func TestPollBackoff(t *testing.T) {
	for _, base := range []time.Duration{500 * time.Millisecond, 8 * time.Second} {
		b := pollBackoff{base: base}
		for range 20 {
			delay := b.next(false, 1)
			if delay < base || delay > max(base, idlePollCeiling) {
				t.Fatalf("invalid delay %s", delay)
			}
		}
		if got := b.next(true, 0); got != base {
			t.Fatalf("work did not reset: %s", got)
		}
		if got := b.next(false, 0); got != max(base, time.Duration(float64(min(base*2, max(base, idlePollCeiling)))*0.8)) {
			t.Fatalf("invalid jitter: %s", got)
		}
	}
}

func TestCoordinatorCancellationStopsIdleTimers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	// Maintenance keeps the immediately-started cleanup job from using a database.
	c := NewCoordinator(nil, nil, func() bool { return true }, nil)
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("idle coordinator did not stop")
	}
}
