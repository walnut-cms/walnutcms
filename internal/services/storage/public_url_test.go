package storage

import "testing"

func TestNormalizePublicURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "bare host defaults to HTTPS", input: "static.example.com", want: "https://static.example.com"},
		{name: "trims whitespace and trailing slash", input: "  https://cdn.example.com/assets/  ", want: "https://cdn.example.com/assets"},
		{name: "allows explicit HTTP", input: "http://localhost:9000/media", want: "http://localhost:9000/media"},
		{name: "rejects unsupported scheme", input: "ftp://cdn.example.com", wantErr: true},
		{name: "rejects query", input: "https://cdn.example.com?token=value", wantErr: true},
		{name: "rejects credentials", input: "https://user:pass@cdn.example.com", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizePublicURL(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("NormalizePublicURL(%q) unexpectedly succeeded with %q", tt.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizePublicURL(%q): %v", tt.input, err)
			}
			if got != tt.want {
				t.Fatalf("NormalizePublicURL(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestPublicURLForKeyNormalizesLegacyBareHost(t *testing.T) {
	t.Parallel()

	got := PublicURLForKey("static.example.com/", "/uploads/image.jpg")
	if got != "https://static.example.com/uploads/image.jpg" {
		t.Fatalf("unexpected public object URL: %q", got)
	}
}
