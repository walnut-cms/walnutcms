package email

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr error
	}{
		{name: "trim and lower", raw: "  Admin@Example.COM ", want: "admin@example.com"},
		{name: "empty", raw: "   ", wantErr: ErrEmpty},
		{name: "too long", raw: strings.Repeat("a", 321) + "@x.com", wantErr: ErrTooLong},
		{name: "display name rejected", raw: "Name <a@b.com>", wantErr: ErrInvalid},
		{name: "missing at", raw: "not-an-email", wantErr: ErrInvalid},
		{name: "invalid utf8", raw: string([]byte{0xff, 0xfe, '@', 'a', '.', 'c'}), wantErr: ErrInvalidUTF8},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := Normalize(tt.raw)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("expected %v, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Normalize: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNormalizeErrorMessage(t *testing.T) {
	t.Parallel()
	if msg := NormalizeErrorMessage(ErrEmpty); msg != "Email is required" {
		t.Fatalf("unexpected empty message: %q", msg)
	}
	if msg := NormalizeErrorMessage(ErrInvalid); !strings.Contains(msg, "valid email") {
		t.Fatalf("unexpected invalid message: %q", msg)
	}
}
