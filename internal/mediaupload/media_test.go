package mediaupload

import (
	"bytes"
	"testing"
)

func TestDetectCanonicalExtension(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		mime string
		ext  string
	}{
		{"jpeg", []byte{0xff, 0xd8, 0xff, 0xe0, 0, 0, 0, 0}, "image/jpeg", ".jpg"},
		{"png", []byte("\x89PNG\r\n\x1a\n"), "image/png", ".png"},
		{"gif", []byte("GIF89a"), "image/gif", ".gif"},
		{"avif", []byte("\x00\x00\x00\x10ftypavif\x00\x00\x00\x00"), "image/avif", ".avif"},
		{"avif compatible brand", []byte("\x00\x00\x00\x14ftypmif1\x00\x00\x00\x00avif"), "image/avif", ".avif"},
		{"animated avif compatible brand", []byte("\x00\x00\x00\x14ftypmif1\x00\x00\x00\x00avis"), "image/avif", ".avif"},
		{"pdf", []byte("%PDF-1.7\n"), "application/pdf", ".pdf"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mimeType, extension, err := Detect(bytes.NewReader(tt.data))
			if err != nil {
				t.Fatal(err)
			}
			if mimeType != tt.mime || extension != tt.ext {
				t.Fatalf("got %q %q, want %q %q", mimeType, extension, tt.mime, tt.ext)
			}
		})
	}
}

func TestDetectRejectsActiveContent(t *testing.T) {
	_, extension, err := Detect(bytes.NewReader([]byte("<html><script>alert(1)</script></html>")))
	if err != nil {
		t.Fatal(err)
	}
	if extension != "" {
		t.Fatalf("active content received extension %q", extension)
	}
}

func TestCanonicalExtensions(t *testing.T) {
	expected := map[string]string{
		"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif",
		"image/webp": ".webp", "image/avif": ".avif", "application/pdf": ".pdf",
	}
	for mimeType, want := range expected {
		got, ok := Extension(mimeType)
		if !ok || got != want {
			t.Fatalf("Extension(%q) = %q, %v; want %q, true", mimeType, got, ok, want)
		}
	}
}
