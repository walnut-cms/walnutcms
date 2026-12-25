package imageworker

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/imageprocessing"
)

func TestMain(m *testing.M) {
	RunIfChild()
	os.Exit(m.Run())
}

func testPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 90, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func TestRenderRunsTransformInChildProcess(t *testing.T) {
	source := testPNG(t, 64, 40)
	result, err := Render(context.Background(), bytes.NewReader(source), "image/png",
		imageprocessing.Transform{Crop: &imageprocessing.Crop{X: 0, Y: 0, Width: 32, Height: 40}, Width: 16}, int64(len(source)))
	if err != nil {
		t.Fatal(err)
	}
	width, height, err := imageprocessing.PlanOutput(64, 40, imageprocessing.Transform{
		Crop: &imageprocessing.Crop{X: 0, Y: 0, Width: 32, Height: 40}, Width: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.MimeType != "image/png" || result.Width != width || result.Height != height {
		t.Fatalf("rendition = %s %dx%d, want image/png %dx%d", result.MimeType, result.Width, result.Height, width, height)
	}
}

func TestRenderReportsPermanentFailures(t *testing.T) {
	source := testPNG(t, 8, 8)
	corrupt := append([]byte(nil), source...)
	corrupt[len(corrupt)/2] ^= 0xff
	for name, tc := range map[string]struct {
		data []byte
		spec imageprocessing.Transform
	}{
		"corrupt pixels": {corrupt, imageprocessing.Transform{}},
		"invalid crop":   {source, imageprocessing.Transform{Crop: &imageprocessing.Crop{X: 4, Y: 4, Width: 8, Height: 8}}},
	} {
		if _, err := Render(context.Background(), bytes.NewReader(tc.data), "image/png", tc.spec, int64(len(tc.data))); !errors.Is(err, ErrInvalidImage) {
			t.Fatalf("%s: error = %v, want ErrInvalidImage", name, err)
		}
	}
	if _, err := Render(context.Background(), bytes.NewReader(source), "image/png", imageprocessing.Transform{}, int64(len(source)-1)); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("oversized source error = %v, want ErrInvalidImage", err)
	}
}

func TestRenderStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	<-ctx.Done()
	source := testPNG(t, 8, 8)
	if _, err := Render(ctx, bytes.NewReader(source), "image/png", imageprocessing.Transform{}, int64(len(source))); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancelled render error = %v", err)
	}
}

func TestCappedBufferLimitsChildOutput(t *testing.T) {
	strict := &cappedBuffer{limit: 4}
	if _, err := strict.Write([]byte("12345")); err == nil {
		t.Fatal("output beyond the limit was accepted")
	}
	diagnostics := &cappedBuffer{limit: 4, truncate: true}
	if n, err := diagnostics.Write([]byte("123456")); err != nil || n != 6 || diagnostics.String() != "1234" {
		t.Fatalf("truncating write = %d, %v, %q", n, err, diagnostics.String())
	}
}
