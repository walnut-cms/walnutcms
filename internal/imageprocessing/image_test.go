package imageprocessing

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"strings"
	"testing"
)

func TestTransformPreservesSourceFormat(t *testing.T) {
	t.Parallel()
	formats := []string{"image/jpeg", "image/png", "image/gif", "image/webp", "image/avif"}
	for _, mimeType := range formats {
		mimeType := mimeType
		t.Run(mimeType, func(t *testing.T) {
			source := testImage(32, 20)
			var encoded bytes.Buffer
			if err := encode(&encoded, source, mimeType); err != nil {
				t.Fatal(err)
			}
			result, err := TransformImage(encoded.Bytes(), mimeType, Transform{
				Crop: &Crop{X: 2, Y: 2, Width: 24, Height: 16}, Width: 12, Height: 12,
			})
			if err != nil {
				t.Fatal(err)
			}
			if result.MimeType != mimeType {
				t.Fatalf("variant MIME = %q, want %q", result.MimeType, mimeType)
			}
			decoded, err := decode(bytes.NewReader(result.Bytes), mimeType)
			if err != nil {
				t.Fatalf("same-format decoder rejected output: %v", err)
			}
			if bounds := decoded.Bounds(); bounds.Dx() != 12 || bounds.Dy() != 8 {
				t.Fatalf("output size = %dx%d, want 12x8", bounds.Dx(), bounds.Dy())
			}
			if err := ValidateRendition(result.Bytes, mimeType, 12, 8); err != nil {
				t.Fatalf("header validation rejected worker output: %v", err)
			}
		})
	}
}

func TestThumbnailPreservesFormatAndDoesNotUpscale(t *testing.T) {
	t.Parallel()
	var source bytes.Buffer
	if err := png.Encode(&source, testImage(40, 20)); err != nil {
		t.Fatal(err)
	}
	result, err := Thumbnail(source.Bytes(), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if result.MimeType != "image/png" || result.Width != 40 || result.Height != 20 {
		t.Fatalf("thumbnail = %s %dx%d", result.MimeType, result.Width, result.Height)
	}
}

func TestHeaderAnalysisMatchesEncoderDimensions(t *testing.T) {
	t.Parallel()
	for _, mimeType := range []string{"image/jpeg", "image/png", "image/gif", "image/webp", "image/avif"} {
		mimeType := mimeType
		t.Run(mimeType, func(t *testing.T) {
			var encoded bytes.Buffer
			if err := encode(&encoded, testImage(8, 6), mimeType); err != nil {
				t.Fatal(err)
			}
			metadata, err := Analyze(encoded.Bytes(), mimeType)
			if err != nil {
				t.Fatalf("valid container rejected: %v", err)
			}
			if metadata.Width != 8 || metadata.Height != 6 || metadata.IsAnimated {
				t.Fatalf("header metadata = %+v, want static 8x6", metadata)
			}
		})
	}
}

func TestHeaderOrientationMatchesDecoder(t *testing.T) {
	t.Parallel()
	var jpegSource bytes.Buffer
	if err := encode(&jpegSource, testImage(6, 4), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	var webpSource bytes.Buffer
	if err := encode(&webpSource, testImage(6, 4), "image/webp"); err != nil {
		t.Fatal(err)
	}
	for name, source := range map[string]struct {
		data     []byte
		mimeType string
	}{
		"jpeg": {insertEXIFOrientation(jpegSource.Bytes(), 6), "image/jpeg"},
		"webp": {appendWebPChunk(webpSource.Bytes(), "EXIF", tiffWithOrientation(6)), "image/webp"},
	} {
		source := source
		t.Run(name, func(t *testing.T) {
			metadata, err := Analyze(source.data, source.mimeType)
			if err != nil {
				t.Fatal(err)
			}
			result, err := TransformImage(source.data, source.mimeType, Transform{})
			if err != nil {
				t.Fatal(err)
			}
			if metadata.Width != 4 || metadata.Height != 6 || result.Width != metadata.Width || result.Height != metadata.Height {
				t.Fatalf("header %dx%d, decoder %dx%d, want 4x6", metadata.Width, metadata.Height, result.Width, result.Height)
			}
		})
	}
}

func TestPlanOutputMatchesBrowserRendererCases(t *testing.T) {
	t.Parallel()
	// web/src/lib/imageRendition/plan.test.ts asserts the same table.
	cases := []struct {
		name                  string
		width, height         int
		spec                  Transform
		wantWidth, wantHeight int
		wantErr               error
	}{
		{"identity", 1200, 800, Transform{}, 1200, 800, nil},
		{"thumbnail landscape", 4000, 3000, ThumbnailTransform(), 480, 360, nil},
		{"thumbnail portrait", 3000, 4000, ThumbnailTransform(), 360, 480, nil},
		{"thumbnail truncates", 1000, 333, ThumbnailTransform(), 480, 159, nil},
		{"thumbnail never upscales", 40, 20, ThumbnailTransform(), 40, 20, nil},
		{"width only rounds height", 1001, 667, Transform{Width: 500}, 500, 333, nil},
		{"height only", 1600, 900, Transform{Height: 450}, 800, 450, nil},
		{"rotation swaps axes", 1600, 900, Transform{Rotation: 90, Width: 300}, 300, 533, nil},
		{"crop then fit", 2400, 1600, Transform{Crop: &Crop{X: 0, Y: 125, Width: 2400, Height: 1350}, Width: 1600}, 1600, 900, nil},
		{"crop uses rotated space", 900, 1600, Transform{Rotation: 270, Crop: &Crop{X: 100, Y: 0, Width: 1500, Height: 900}}, 1500, 900, nil},
		{"crop outside", 100, 100, Transform{Crop: &Crop{X: 90, Y: 0, Width: 20, Height: 10}}, 0, 0, ErrInvalidCrop},
		{"edge limit", 10000, 100, Transform{}, 0, 0, ErrInvalidOutput},
		{"requested edge limit", 100, 100, Transform{Width: 8193}, 0, 0, ErrInvalidOutput},
		{"rotation", 100, 100, Transform{Rotation: 45}, 0, 0, ErrInvalidRotation},
	}
	for _, tc := range cases {
		width, height, err := PlanOutput(tc.width, tc.height, tc.spec)
		if !errors.Is(err, tc.wantErr) || width != tc.wantWidth || height != tc.wantHeight {
			t.Errorf("%s: PlanOutput = %dx%d, %v; want %dx%d, %v", tc.name, width, height, err, tc.wantWidth, tc.wantHeight, tc.wantErr)
		}
	}
}

func TestValidateRenditionRequiresPlannedHeader(t *testing.T) {
	t.Parallel()
	var source bytes.Buffer
	if err := png.Encode(&source, testImage(1000, 333)); err != nil {
		t.Fatal(err)
	}
	thumbnail, err := Thumbnail(source.Bytes(), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	width, height, err := PlanOutput(1000, 333, ThumbnailTransform())
	if err != nil {
		t.Fatal(err)
	}
	if thumbnail.Width != width || thumbnail.Height != height {
		t.Fatalf("worker thumbnail %dx%d, plan %dx%d", thumbnail.Width, thumbnail.Height, width, height)
	}
	if err := ValidateRendition(thumbnail.Bytes, "image/png", width, height); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRendition(thumbnail.Bytes, "image/png", width, height+1); !errors.Is(err, ErrRenditionMismatch) {
		t.Fatalf("mismatched rendition error = %v", err)
	}
	if err := ValidateRendition(thumbnail.Bytes[:len(thumbnail.Bytes)-4], "image/png", width, height); err == nil {
		t.Fatal("truncated rendition was accepted")
	}
}

func TestTransformOrderRotationFlipThenCrop(t *testing.T) {
	t.Parallel()
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	red := color.NRGBA{R: 255, A: 255}
	cyan := color.NRGBA{G: 255, B: 255, A: 255}
	img.Set(0, 0, red)
	img.Set(0, 1, cyan)
	var source bytes.Buffer
	if err := png.Encode(&source, img); err != nil {
		t.Fatal(err)
	}
	result, err := TransformImage(source.Bytes(), "image/png", Transform{
		Rotation: 90, FlipHorizontal: true, Crop: &Crop{X: 0, Y: 0, Width: 1, Height: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(result.Bytes))
	if err != nil {
		t.Fatal(err)
	}
	got := color.NRGBAModel.Convert(decoded.At(0, 0)).(color.NRGBA)
	if got.R < 250 || got.G > 5 || got.B > 5 {
		t.Fatalf("top-left pixel = %#v, want red after clockwise rotate, flip, crop", got)
	}
}

func TestAnalyzeEXIFCorrectedDimensions(t *testing.T) {
	t.Parallel()
	var source bytes.Buffer
	if err := encode(&source, testImage(6, 4), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	oriented := insertEXIFOrientation(source.Bytes(), 6)
	metadata, err := Analyze(oriented, "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Width != 4 || metadata.Height != 6 {
		t.Fatalf("corrected dimensions = %dx%d, want 4x6", metadata.Width, metadata.Height)
	}
}

func TestAnimationDetectionAndRejection(t *testing.T) {
	t.Parallel()
	palette := color.Palette{color.Black, color.White}
	frames := []*image.Paletted{
		image.NewPaletted(image.Rect(0, 0, 2, 2), palette),
		image.NewPaletted(image.Rect(0, 0, 2, 2), palette),
	}
	var source bytes.Buffer
	if err := gif.EncodeAll(&source, &gif.GIF{Image: frames, Delay: []int{1, 1}}); err != nil {
		t.Fatal(err)
	}
	metadata, err := Analyze(source.Bytes(), "image/gif")
	if err != nil {
		t.Fatal(err)
	}
	if !metadata.IsAnimated {
		t.Fatal("animated GIF was not detected")
	}
	if _, err := TransformImage(source.Bytes(), "image/gif", Transform{}); !errors.Is(err, ErrAnimated) {
		t.Fatalf("transform error = %v, want ErrAnimated", err)
	}
	if !animatedPNG(bytesSection(appendPNGChunk(pngSignatureOnly(), "acTL", make([]byte, 8)))) {
		t.Fatal("APNG animation chunk was not detected")
	}
	if !animatedWebP(bytesSection([]byte("RIFF\x08\x00\x00\x00WEBPANIM\x00\x00\x00\x00"))) {
		t.Fatal("animated WebP chunk was not detected")
	}
	if !animatedAVIF(bytesSection(avifFileTypeBox("avis", "avif"))) {
		t.Fatal("animated AVIF brand was not detected")
	}
	if animatedAVIF(bytesSection(avifFileTypeBox("avif", "avis"))) {
		t.Fatal("AVIF minor version was mistaken for an animation brand")
	}
}

func TestGIFLogicalCanvasDimensionsAndTransform(t *testing.T) {
	t.Parallel()
	palette := color.Palette{color.Black, color.RGBA{R: 255, A: 255}}
	frame := image.NewPaletted(image.Rect(2, 1, 4, 3), palette)
	for i := range frame.Pix {
		frame.Pix[i] = 1
	}
	var source bytes.Buffer
	if err := gif.EncodeAll(&source, &gif.GIF{
		Image: []*image.Paletted{frame}, Delay: []int{0},
		Config: image.Config{ColorModel: palette, Width: 6, Height: 4}, BackgroundIndex: 0,
	}); err != nil {
		t.Fatal(err)
	}
	metadata, err := Analyze(source.Bytes(), "image/gif")
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Width != 6 || metadata.Height != 4 || metadata.IsAnimated {
		t.Fatalf("GIF metadata = %+v, want static 6x4 logical canvas", metadata)
	}
	result, err := TransformImage(source.Bytes(), "image/gif", Transform{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Width != 6 || result.Height != 4 {
		t.Fatalf("GIF transform size = %dx%d, want 6x4", result.Width, result.Height)
	}
	transformed, err := gif.Decode(bytes.NewReader(result.Bytes))
	if err != nil {
		t.Fatal(err)
	}
	background := color.NRGBAModel.Convert(transformed.At(0, 0)).(color.NRGBA)
	foreground := color.NRGBAModel.Convert(transformed.At(2, 1)).(color.NRGBA)
	if background.R != 0 || foreground.R < 250 {
		t.Fatalf("GIF canvas pixels = background %#v foreground %#v", background, foreground)
	}
}

func TestStaticAVIFIgnoresIncidentalAVISBytes(t *testing.T) {
	t.Parallel()
	var source bytes.Buffer
	if err := encode(&source, testImage(8, 6), "image/avif"); err != nil {
		t.Fatal(err)
	}
	data := append([]byte(nil), source.Bytes()...)
	if !setAVIFMinorVersion(data, "avis") {
		t.Fatal("encoded AVIF has no file-type box")
	}
	metadata, err := Analyze(data, "image/avif")
	if err != nil {
		t.Fatal(err)
	}
	if metadata.IsAnimated {
		t.Fatal("static AVIF minor version was mistaken for an animation brand")
	}
}

func TestAnalyzeRejectsGIFExceedingDecodedFrameBudget(t *testing.T) {
	t.Parallel()
	if _, err := Analyze(gifWithExcessDecodedFrames(2048, 2048, 128), "image/gif"); err == nil || !strings.Contains(err.Error(), "GIF decoded data exceeds") {
		t.Fatalf("animated GIF frame-budget error = %v", err)
	}
}

func TestProcessingLimitsAndValidation(t *testing.T) {
	t.Parallel()
	oversized := syntheticPNG(8000, 6000)
	metadata, err := Analyze(oversized, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if ok, reason := Transformable(metadata); ok || reason != "pixel_limit" {
		t.Fatalf("transformable = %v, %q", ok, reason)
	}
	if _, err := Analyze(truncatedSyntheticPNG(8000, 6000), "image/png"); err == nil {
		t.Fatal("truncated oversized PNG was accepted")
	}
	if _, err := Analyze(oversizedGIF(8000, 5001), "image/gif"); err != nil {
		t.Fatalf("valid oversized GIF was rejected: %v", err)
	}
	// Upload analysis reads headers only, so a structurally valid container
	// with corrupt pixel data is accepted and fails when a rendition is made.
	for name, corrupt := range map[string]struct {
		data     []byte
		mimeType string
	}{
		"png filter": {syntheticPNGWithFilter(8, 6, 5), "image/png"},
		"jpeg scan":  {malformedOversizedJPEG(8, 6), "image/jpeg"},
		"gif lzw":    {malformedOversizedGIF(8, 6), "image/gif"},
		"webp vp8":   {malformedOversizedWebP(8, 6), "image/webp"},
		"avif av1C":  {malformedAVIF(8, 6), "image/avif"},
	} {
		if _, err := Analyze(corrupt.data, corrupt.mimeType); err != nil {
			t.Fatalf("%s: header-valid image rejected at analysis: %v", name, err)
		}
		if _, err := TransformImage(corrupt.data, corrupt.mimeType, Transform{}); err == nil {
			t.Fatalf("%s: corrupt pixel data was rendered", name)
		}
	}
	if _, err := TransformImage(oversized, "image/png", Transform{}); !errors.Is(err, ErrPixelLimit) {
		t.Fatalf("oversized transform error = %v", err)
	}

	var source bytes.Buffer
	_ = png.Encode(&source, testImage(10, 10))
	if _, err := TransformImage(source.Bytes(), "image/png", Transform{Crop: &Crop{X: 9, Y: 9, Width: 2, Height: 2}}); !errors.Is(err, ErrInvalidCrop) {
		t.Fatalf("crop error = %v", err)
	}
	if _, err := TransformImage(source.Bytes(), "image/png", Transform{Width: 8193}); !errors.Is(err, ErrInvalidOutput) {
		t.Fatalf("output error = %v", err)
	}
	if _, err := TransformImage(source.Bytes(), "image/png", Transform{Rotation: 45}); !errors.Is(err, ErrInvalidRotation) {
		t.Fatalf("rotation error = %v", err)
	}
	if JPEGQuality != 85 || WebPQuality != 82 || AVIFQuality != 60 {
		t.Fatal("backend encoding defaults changed unexpectedly")
	}
}

func testImage(width, height int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 7), G: uint8(y * 11), B: 100, A: 255})
		}
	}
	return img
}

func insertEXIFOrientation(jpegData []byte, orientation uint16) []byte {
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 0x01, 3, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	binary.LittleEndian.PutUint16(tiff[18:20], orientation)
	payload := append([]byte("Exif\x00\x00"), tiff...)
	segment := []byte{0xff, 0xe1, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	segment = append(segment, payload...)
	result := append([]byte{}, jpegData[:2]...)
	result = append(result, segment...)
	return append(result, jpegData[2:]...)
}

func pngSignatureOnly() []byte {
	return []byte("\x89PNG\r\n\x1a\n")
}

func avifFileTypeBox(majorBrand, minorVersion string) []byte {
	box := make([]byte, 20)
	binary.BigEndian.PutUint32(box[:4], uint32(len(box)))
	copy(box[4:8], "ftyp")
	copy(box[8:12], majorBrand)
	copy(box[12:16], minorVersion)
	copy(box[16:20], "avif")
	return box
}

func setAVIFMinorVersion(data []byte, value string) bool {
	found := false
	_ = walkAVIFBoxes(bytesSection(data), func(name string, payload section) {
		if !found && name == "ftyp" && payload.size >= 8 {
			copy(data[payload.offset+4:payload.offset+8], value)
			found = true
		}
	})
	return found
}

func appendPNGChunk(data []byte, name string, payload []byte) []byte {
	chunk := make([]byte, 12+len(payload))
	binary.BigEndian.PutUint32(chunk[:4], uint32(len(payload)))
	copy(chunk[4:8], name)
	copy(chunk[8:], payload)
	binary.BigEndian.PutUint32(chunk[8+len(payload):], crc32.ChecksumIEEE(chunk[4:8+len(payload)]))
	return append(data, chunk...)
}

func gifWithExcessDecodedFrames(width, height uint16, frames int) []byte {
	data := append([]byte("GIF89a"), byte(width), byte(width>>8), byte(height), byte(height>>8), 0x80, 0, 0)
	data = append(data, 0, 0, 0, 0xff, 0xff, 0xff)
	for range frames {
		data = append(data,
			0x2c,
			0, 0, 0, 0,
			byte(width), byte(width>>8), byte(height), byte(height>>8),
			0,
			2, 1, 0, 0,
		)
	}
	return append(data, 0x3b)
}

func syntheticPNG(width, height uint32) []byte {
	return syntheticPNGWithFilter(width, height, 0)
}

func syntheticPNGWithFilter(width, height uint32, filter byte) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8], ihdr[9] = 1, 0
	data := appendPNGChunk(pngSignatureOnly(), "IHDR", ihdr)
	var compressed bytes.Buffer
	writer, _ := zlib.NewWriterLevel(&compressed, zlib.BestSpeed)
	row := make([]byte, 1+(int(width)+7)/8)
	row[0] = filter
	for range height {
		_, _ = writer.Write(row)
	}
	_ = writer.Close()
	data = appendPNGChunk(data, "IDAT", compressed.Bytes())
	return appendPNGChunk(data, "IEND", nil)
}

func truncatedSyntheticPNG(width, height uint32) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8], ihdr[9] = 1, 0
	data := appendPNGChunk(pngSignatureOnly(), "IHDR", ihdr)
	return appendPNGChunk(data, "IEND", nil)
}

func malformedOversizedJPEG(width, height uint16) []byte {
	var encoded bytes.Buffer
	_ = encode(&encoded, testImage(8, 6), "image/jpeg")
	data := append([]byte(nil), encoded.Bytes()...)
	for pos := 2; pos+4 <= len(data); {
		if data[pos] != 0xff {
			break
		}
		marker := data[pos+1]
		size := int(binary.BigEndian.Uint16(data[pos+2 : pos+4]))
		if marker >= 0xc0 && marker <= 0xc3 {
			binary.BigEndian.PutUint16(data[pos+5:pos+7], height)
			binary.BigEndian.PutUint16(data[pos+7:pos+9], width)
		}
		if marker == 0xda {
			scanStart := pos + 2 + size
			return append(data[:scanStart], 0xff, 0x02, 0xff, 0xd9)
		}
		pos += 2 + size
	}
	return data
}

func oversizedGIF(width, height uint16) []byte {
	var encoded bytes.Buffer
	_ = encode(&encoded, testImage(8, 6), "image/gif")
	data := append([]byte(nil), encoded.Bytes()...)
	binary.LittleEndian.PutUint16(data[6:8], width)
	binary.LittleEndian.PutUint16(data[8:10], height)
	return data
}

func malformedOversizedGIF(width, height uint16) []byte {
	data := oversizedGIF(width, height)
	pos := 13
	if packed := data[10]; packed&0x80 != 0 {
		pos += 3 * (1 << ((packed & 0x07) + 1))
	}
	for pos < len(data) {
		switch data[pos] {
		case 0x2c:
			packed := data[pos+9]
			pos += 10
			if packed&0x80 != 0 {
				pos += 3 * (1 << ((packed & 0x07) + 1))
			}
			data[pos] = 9
			return data
		case 0x21:
			pos += 2
			for pos < len(data) && data[pos] != 0 {
				pos += 1 + int(data[pos])
			}
			pos++
		default:
			return data
		}
	}
	return data
}

func malformedOversizedWebP(width, height uint16) []byte {
	var encoded bytes.Buffer
	_ = encode(&encoded, testImage(8, 6), "image/webp")
	data := append([]byte(nil), encoded.Bytes()...)
	for pos := 12; pos+8 <= len(data); {
		size := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		if string(data[pos:pos+4]) == "VP8 " && size >= 11 {
			payload := pos + 8
			binary.LittleEndian.PutUint16(data[payload+6:payload+8], width)
			binary.LittleEndian.PutUint16(data[payload+8:payload+10], height)
			data = append(data[:payload+11], 0)
			binary.LittleEndian.PutUint32(data[pos+4:pos+8], 11)
			binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)-8))
			return data
		}
		pos += 8 + size + size%2
	}
	return data
}

func malformedAVIF(width, height uint32) []byte {
	var encoded bytes.Buffer
	_ = encode(&encoded, testImage(8, 6), "image/avif")
	data := append([]byte(nil), encoded.Bytes()...)
	if ispe := bytes.Index(data, []byte("ispe")); ispe >= 0 && ispe+16 <= len(data) {
		binary.BigEndian.PutUint32(data[ispe+8:ispe+12], width)
		binary.BigEndian.PutUint32(data[ispe+12:ispe+16], height)
	}
	if av1Config := bytes.Index(data, []byte("av1C")); av1Config >= 0 && av1Config+5 <= len(data) {
		data[av1Config+4] = 0
	}
	return data
}

func appendWebPChunk(data []byte, name string, payload []byte) []byte {
	out := append([]byte(nil), data...)
	var header [8]byte
	copy(header[:4], name)
	binary.LittleEndian.PutUint32(header[4:], uint32(len(payload)))
	out = append(out, header[:]...)
	out = append(out, payload...)
	if len(payload)%2 == 1 {
		out = append(out, 0)
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}

func tiffWithOrientation(orientation uint16) []byte {
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0}
	entry := make([]byte, 12)
	binary.LittleEndian.PutUint16(entry[0:2], 0x0112)
	binary.LittleEndian.PutUint16(entry[2:4], 3)
	binary.LittleEndian.PutUint32(entry[4:8], 1)
	binary.LittleEndian.PutUint16(entry[8:10], orientation)
	return append(append(tiff, entry...), 0, 0, 0, 0)
}
