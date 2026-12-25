package plugins

import (
	"errors"
	"fmt"
	"testing"

	"gorm.io/gorm"
)

func TestIsRuntimeFault(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "not configured", err: ErrNotConfigured, want: true},
		{name: "unavailable", err: ErrUnavailable, want: true},
		{name: "wrapped not configured", err: fmt.Errorf("start: %w", ErrNotConfigured), want: true},
		{name: "runtime error", err: &RuntimeError{PluginID: "ai.openai", Err: errors.New("boom")}, want: true},
		{name: "wrapped runtime error", err: fmt.Errorf("reconcile: %w", &RuntimeError{PluginID: "ai.openai", Err: errors.New("boom")}), want: true},
		{name: "database error", err: gorm.ErrRecordNotFound, want: false},
		{name: "generic error", err: errors.New("connection refused"), want: false},
		{name: "not found is control-plane", err: ErrNotFound, want: false},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := IsRuntimeFault(tc.err); got != tc.want {
				t.Fatalf("IsRuntimeFault(%v) = %t, want %t", tc.err, got, tc.want)
			}
		})
	}
}

func TestRuntimeErrorUnwrapsCause(t *testing.T) {
	t.Parallel()

	cause := errors.New("spawn failed")
	err := &RuntimeError{PluginID: "sidecar.wp-migration", Err: cause}
	if !errors.Is(err, cause) {
		t.Fatalf("errors.Is(%v, cause) = false, want true", err)
	}
	if got := err.Error(); got == "" || got == cause.Error() {
		t.Fatalf("RuntimeError.Error() = %q, want plugin context included", got)
	}
}
