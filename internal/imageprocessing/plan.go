package imageprocessing

import (
	"bytes"
	"errors"
	"io"
	"math"
)

// ErrRenditionMismatch reports a client-rendered image whose header does not
// match the dimensions planned for its transform.
var ErrRenditionMismatch = errors.New("rendered image does not match the planned output")

// ThumbnailTransform is the admin thumbnail rendition: fit within a square
// edge without upscaling.
func ThumbnailTransform() Transform {
	return Transform{Width: ThumbnailEdge, Height: ThumbnailEdge}
}

// PlanOutput computes the exact output size of spec applied to an image whose
// display size is width x height. The browser renderer
// (web/src/lib/imageRendition/plan.ts) mirrors this function, and
// TransformImage resizes to it, so a client rendition can be validated from its
// header alone and both renderers agree on every pixel dimension.
//
// Order: rotate clockwise, flip, crop in the rotated space, then fit within the
// requested box. A zero width or height derives from the other. Images never
// upscale.
func PlanOutput(width, height int, spec Transform) (int, int, error) {
	if err := validateSpec(spec); err != nil {
		return 0, 0, err
	}
	if width <= 0 || height <= 0 {
		return 0, 0, ErrInvalidOutput
	}
	if spec.Rotation == 90 || spec.Rotation == 270 {
		width, height = height, width
	}
	if crop := spec.Crop; crop != nil {
		if crop.X < 0 || crop.Y < 0 || crop.Width <= 0 || crop.Height <= 0 ||
			crop.X+crop.Width > width || crop.Y+crop.Height > height {
			return 0, 0, ErrInvalidCrop
		}
		width, height = crop.Width, crop.Height
	}
	width, height, err := planFit(width, height, spec.Width, spec.Height)
	if err != nil {
		return 0, 0, err
	}
	if !withinPixelLimit(width, height) || width > MaxOutputEdge || height > MaxOutputEdge {
		return 0, 0, ErrInvalidOutput
	}
	return width, height, nil
}

func planFit(sourceWidth, sourceHeight, width, height int) (int, int, error) {
	if width < 0 || height < 0 || width > MaxOutputEdge || height > MaxOutputEdge {
		return 0, 0, ErrInvalidOutput
	}
	if width == 0 && height == 0 {
		return sourceWidth, sourceHeight, nil
	}
	// A single requested edge is honored exactly; the other edge keeps the
	// source aspect ratio.
	if width == 0 {
		if height >= sourceHeight {
			return sourceWidth, sourceHeight, nil
		}
		return max(1, int(math.Round(float64(sourceWidth)*float64(height)/float64(sourceHeight)))), height, nil
	}
	if height == 0 {
		if width >= sourceWidth {
			return sourceWidth, sourceHeight, nil
		}
		return width, max(1, int(math.Round(float64(sourceHeight)*float64(width)/float64(sourceWidth)))), nil
	}
	if !withinPixelLimit(width, height) {
		return 0, 0, ErrInvalidOutput
	}
	maxWidth, maxHeight := min(width, sourceWidth), min(height, sourceHeight)
	if sourceWidth <= maxWidth && sourceHeight <= maxHeight {
		return sourceWidth, sourceHeight, nil
	}
	sourceAspect := float64(sourceWidth) / float64(sourceHeight)
	if sourceAspect > float64(maxWidth)/float64(maxHeight) {
		return maxWidth, max(1, int(float64(maxWidth)/sourceAspect)), nil
	}
	return max(1, int(float64(maxHeight)*sourceAspect)), maxHeight, nil
}

// ValidateRendition accepts a rendered image only when its container is
// structurally valid, static, and exactly the planned size. It reads headers
// only, so accepting a browser rendition costs the server no decoding.
func ValidateRendition(data []byte, mimeType string, width, height int) error {
	return ValidateRenditionReader(bytes.NewReader(data), int64(len(data)), mimeType, width, height)
}

// ValidateRenditionReader is ValidateRendition for a rendition that is not in
// memory.
func ValidateRenditionReader(reader io.ReaderAt, size int64, mimeType string, width, height int) error {
	metadata, err := AnalyzeReader(reader, size, mimeType)
	if err != nil {
		return err
	}
	if metadata.IsAnimated {
		return ErrAnimated
	}
	if metadata.Width != width || metadata.Height != height {
		return ErrRenditionMismatch
	}
	return nil
}
