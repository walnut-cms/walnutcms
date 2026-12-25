package services

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/google/uuid"
	"github.com/walnut-cms/walnutcms/internal/imageprocessing"
	"github.com/walnut-cms/walnutcms/internal/models"
)

func encodedTestImage(t *testing.T, width, height int, encode func(*bytes.Buffer, image.Image) error) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 120, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func pngEncode(buffer *bytes.Buffer, img image.Image) error { return png.Encode(buffer, img) }

func jpegEncode(buffer *bytes.Buffer, img image.Image) error {
	return jpeg.Encode(buffer, img, &jpeg.Options{Quality: 85})
}

func TestValidateClientRenditionChecksFormatAndPlannedSize(t *testing.T) {
	width, height := 1000, 333
	asset := models.Asset{ID: uuid.New(), MimeType: "image/png", Width: &width, Height: &height}
	spec := imageprocessing.ThumbnailTransform()

	result, err := validateClientRendition(asset, spec, bytes.NewReader(encodedTestImage(t, 480, 159, pngEncode)))
	if err != nil {
		t.Fatal(err)
	}
	if result.width != 480 || result.height != 159 {
		t.Fatalf("accepted rendition = %dx%d", result.width, result.height)
	}
	for name, data := range map[string][]byte{
		"wrong size":   encodedTestImage(t, 480, 160, pngEncode),
		"wrong format": encodedTestImage(t, 480, 159, jpegEncode),
		"empty":        nil,
		"not an image": []byte("<html></html>"),
	} {
		if _, err := validateClientRendition(asset, spec, bytes.NewReader(data)); !errors.Is(err, ErrRenditionRejected) {
			t.Fatalf("%s: error = %v, want ErrRenditionRejected", name, err)
		}
	}

	asset.IsAnimated = true
	if _, err := validateClientRendition(asset, spec, bytes.NewReader(encodedTestImage(t, 480, 159, pngEncode))); !errors.Is(err, imageprocessing.ErrAnimated) {
		t.Fatalf("animated asset error = %v", err)
	}
}

func TestStoredTransformRoundTripsStrictly(t *testing.T) {
	spec := imageprocessing.Transform{
		Crop: &imageprocessing.Crop{X: 1, Y: 2, Width: 30, Height: 40}, Width: 12, Rotation: 90, FlipVertical: true,
	}
	decoded, err := transformFromJSONMap(transformToJSONMap(spec))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Crop == nil || *decoded.Crop != *spec.Crop || decoded.Width != 12 || decoded.Rotation != 90 || !decoded.FlipVertical {
		t.Fatalf("decoded transform = %+v", decoded)
	}
	if _, err := transformFromJSONMap(models.JSONMap{"width": 12, "format": "image/webp"}); err == nil {
		t.Fatal("unknown stored transform field was accepted")
	}
}

func TestPresentAssetSeparatesRenderJobsFromRenditions(t *testing.T) {
	width, height := 64, 40
	asset := models.Asset{
		ID: uuid.New(), MimeType: "image/png", Width: &width, Height: &height,
		Variants: []models.AssetVariant{
			{Name: "thumbnail", Kind: models.AssetVariantKindAdminThumbnail, Status: models.AssetVariantStatusPending},
			{Name: "hero", Kind: models.AssetVariantKindCustom, Status: models.AssetVariantStatusReady, URL: "https://cdn.example.com/hero.png"},
			{Name: "hero", Kind: models.AssetVariantKindCustom, Status: models.AssetVariantStatusPending, Transform: models.JSONMap{"width": 10}},
			{Name: "card", Kind: models.AssetVariantKindCustom, Status: models.AssetVariantStatusFailed, Attempts: maxRenderAttempts},
		},
	}
	presented := PresentAsset(asset)
	if presented.Thumbnail != nil || presented.Variants["hero"].URL == "" || len(presented.Variants) != 1 {
		t.Fatalf("renditions = thumbnail %v variants %+v", presented.Thumbnail, presented.Variants)
	}
	if job := presented.RenderJobs["hero"]; job.Status != models.AssetVariantStatusPending || !job.Retrying {
		t.Fatalf("queued job = %+v", job)
	}
	if job := presented.RenderJobs["card"]; job.Status != models.AssetVariantStatusFailed || job.Retrying {
		t.Fatalf("exhausted job = %+v", job)
	}
	if _, listed := presented.RenderJobs["thumbnail"]; listed {
		t.Fatal("admin thumbnail job was listed as a custom render job")
	}
}
