package imageprocessing

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"

	"github.com/disintegration/imaging"
	"github.com/gen2brain/avif"
	"github.com/gen2brain/webp"
)

const (
	MaxPixels     = 40_000_000
	MaxOutputEdge = 8192
	ThumbnailEdge = 480
	JPEGQuality   = 85
	WebPQuality   = 82
	AVIFQuality   = 60

	// maxDecodedGIFBytes bounds the frames gif.DecodeAll retains, so a GIF
	// with many large frames cannot exhaust the image worker's memory.
	maxDecodedGIFBytes = 512 << 20
)

var (
	ErrAnimated        = errors.New("animated images cannot be transformed")
	ErrUnreadable      = errors.New("image could not be read")
	ErrPixelLimit      = errors.New("image exceeds the 40 megapixel processing limit")
	ErrUnsupported     = errors.New("unsupported image format")
	ErrInvalidCrop     = errors.New("crop rectangle is outside the image")
	ErrInvalidOutput   = errors.New("invalid output dimensions")
	ErrInvalidRotation = errors.New("rotation must be 0, 90, 180, or 270")
)

type Metadata struct {
	Width      int
	Height     int
	IsAnimated bool
}

type Crop struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type Transform struct {
	Crop           *Crop `json:"crop,omitempty"`
	Width          int   `json:"width,omitempty"`
	Height         int   `json:"height,omitempty"`
	Rotation       int   `json:"rotation,omitempty"`
	FlipHorizontal bool  `json:"flip_horizontal,omitempty"`
	FlipVertical   bool  `json:"flip_vertical,omitempty"`
}

type Result struct {
	Bytes    []byte
	MimeType string
	Width    int
	Height   int
}

// Analyze reads dimensions, display orientation, and animation from the image
// container and checks its structure without decoding pixels. Persisted
// dimensions are display dimensions: EXIF (JPEG/WebP) and irot (AVIF) quarter
// turns swap them, matching what decoders and browsers render.
func Analyze(data []byte, mimeType string) (Metadata, error) {
	return AnalyzeReader(bytes.NewReader(data), int64(len(data)), mimeType)
}

// AnalyzeReader is Analyze for an image that is not in memory. It reads
// container headers through a small window, so a large upload costs no more
// memory than a small one. A failure to read the image wraps ErrUnreadable.
func AnalyzeReader(reader io.ReaderAt, size int64, mimeType string) (Metadata, error) {
	data := newSection(reader, size)
	metadata, err := analyzeHeader(data, mimeType)
	if err == nil {
		if err = validateContainer(data, mimeType); err != nil {
			err = fmt.Errorf("validate image structure: %w", err)
		}
	}
	if readErr := data.source.err; readErr != nil {
		err = fmt.Errorf("%w: %w", ErrUnreadable, readErr)
	}
	if err != nil {
		return Metadata{}, err
	}
	return metadata, nil
}

func analyzeHeader(data section, mimeType string) (Metadata, error) {
	width, height, swapsAxes, err := headerConfig(data, mimeType)
	if err != nil || width <= 0 || height <= 0 {
		if err == nil {
			err = errors.New("invalid image dimensions")
		}
		return Metadata{}, fmt.Errorf("decode image metadata: %w", err)
	}
	if swapsAxes {
		width, height = height, width
	}
	metadata := Metadata{Width: width, Height: height}
	metadata.IsAnimated, err = detectAnimation(data, mimeType)
	if err != nil {
		return Metadata{}, err
	}
	return metadata, nil
}

func decodeGIFAllWithinLimit(data []byte) (*gif.GIF, error) {
	if _, err := inspectGIF(bytesSection(data)); err != nil {
		return nil, err
	}
	decoded, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("invalid GIF image data: %w", err)
	}
	return decoded, nil
}

func decodeGIFCanvas(data []byte) (image.Image, error) {
	decoded, err := decodeGIFAllWithinLimit(data)
	if err != nil {
		return nil, err
	}
	if len(decoded.Image) == 0 || decoded.Config.Width <= 0 || decoded.Config.Height <= 0 {
		return nil, errors.New("GIF has no logical canvas")
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, decoded.Config.Width, decoded.Config.Height))
	background := color.Color(color.Transparent)
	if palette, ok := decoded.Config.ColorModel.(color.Palette); ok && int(decoded.BackgroundIndex) < len(palette) {
		background = palette[decoded.BackgroundIndex]
	}
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: background}, image.Point{}, draw.Src)
	frameBounds := decoded.Image[0].Bounds().Intersect(canvas.Bounds())
	if frameBounds.Empty() {
		return nil, errors.New("GIF frame is outside the logical canvas")
	}
	draw.Draw(canvas, frameBounds, decoded.Image[0], frameBounds.Min, draw.Over)
	return canvas, nil
}

// TransformImage decodes, transforms, and re-encodes an image in its source
// format. It is CPU and memory heavy and runs only in the isolated image worker
// process, never in the server process.
func TransformImage(data []byte, mimeType string, spec Transform) (*Result, error) {
	metadata, err := analyzeHeader(bytesSection(data), mimeType)
	if err != nil {
		return nil, err
	}
	if metadata.IsAnimated {
		return nil, ErrAnimated
	}
	if !withinPixelLimit(metadata.Width, metadata.Height) {
		return nil, ErrPixelLimit
	}
	if err := validateSpec(spec); err != nil {
		return nil, err
	}

	img, err := decode(bytes.NewReader(data), mimeType)
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}
	bounds := img.Bounds()
	width, height, err := PlanOutput(bounds.Dx(), bounds.Dy(), spec)
	if err != nil {
		return nil, err
	}
	img = applyOrientationTransform(img, spec)
	if spec.Crop != nil {
		crop := spec.Crop
		img = imaging.Crop(img, image.Rect(crop.X, crop.Y, crop.X+crop.Width, crop.Y+crop.Height))
	}
	if current := img.Bounds(); current.Dx() != width || current.Dy() != height {
		img = imaging.Resize(img, width, height, imaging.Lanczos)
	}

	var output bytes.Buffer
	if err := encode(&output, img, mimeType); err != nil {
		return nil, fmt.Errorf("encode image: %w", err)
	}
	return &Result{Bytes: output.Bytes(), MimeType: mimeType, Width: width, Height: height}, nil
}

func Thumbnail(data []byte, mimeType string) (*Result, error) {
	return TransformImage(data, mimeType, ThumbnailTransform())
}

func Transformable(metadata Metadata) (bool, string) {
	if metadata.IsAnimated {
		return false, "animated"
	}
	if !withinPixelLimit(metadata.Width, metadata.Height) {
		return false, "pixel_limit"
	}
	return true, ""
}

func validateSpec(spec Transform) error {
	if spec.Rotation != 0 && spec.Rotation != 90 && spec.Rotation != 180 && spec.Rotation != 270 {
		return ErrInvalidRotation
	}
	if spec.Width < 0 || spec.Height < 0 || spec.Width > MaxOutputEdge || spec.Height > MaxOutputEdge {
		return ErrInvalidOutput
	}
	if spec.Width > 0 && spec.Height > 0 && !withinPixelLimit(spec.Width, spec.Height) {
		return ErrInvalidOutput
	}
	return nil
}

func applyOrientationTransform(img image.Image, spec Transform) image.Image {
	switch spec.Rotation {
	case 90:
		img = imaging.Rotate270(img)
	case 180:
		img = imaging.Rotate180(img)
	case 270:
		img = imaging.Rotate90(img)
	}
	if spec.FlipHorizontal {
		img = imaging.FlipH(img)
	}
	if spec.FlipVertical {
		img = imaging.FlipV(img)
	}
	return img
}

func decode(r io.Reader, mimeType string) (image.Image, error) {
	switch mimeType {
	case "image/jpeg", "image/png":
		return imaging.Decode(r, imaging.AutoOrientation(true))
	case "image/gif":
		data, err := io.ReadAll(r)
		if err != nil {
			return nil, err
		}
		return decodeGIFCanvas(data)
	case "image/webp":
		return webp.Decode(r, webp.Options{AutoRotate: true})
	case "image/avif":
		return avif.Decode(r, avif.Options{AutoRotate: true})
	default:
		return nil, ErrUnsupported
	}
}

func encode(w io.Writer, img image.Image, mimeType string) error {
	switch mimeType {
	case "image/jpeg":
		return jpeg.Encode(w, img, &jpeg.Options{Quality: JPEGQuality})
	case "image/png":
		encoder := png.Encoder{CompressionLevel: png.BestCompression}
		return encoder.Encode(w, img)
	case "image/gif":
		return gif.Encode(w, img, nil)
	case "image/webp":
		return webp.Encode(w, img, webp.Options{Quality: WebPQuality, Method: webp.DefaultMethod, Exact: true})
	case "image/avif":
		return avif.Encode(w, img, avif.Options{Quality: AVIFQuality, Speed: avif.DefaultSpeed})
	default:
		return ErrUnsupported
	}
}

func detectAnimation(data section, mimeType string) (bool, error) {
	switch mimeType {
	case "image/gif":
		return animatedGIF(data)
	case "image/webp":
		return animatedWebP(data), nil
	case "image/avif":
		return animatedAVIF(data), nil
	case "image/png":
		return animatedPNG(data), nil
	case "image/jpeg":
		return false, nil
	default:
		return false, ErrUnsupported
	}
}

func animatedPNG(data section) bool {
	if !data.hasPrefix(pngSignature) {
		return false
	}
	for pos := int64(len(pngSignature)); pos+12 <= data.size; {
		header, ok := data.bytes(pos, 8)
		if !ok {
			return false
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		if size > data.size-pos-12 {
			return false
		}
		if string(header[4:8]) == "acTL" {
			return true
		}
		pos += 12 + size
	}
	return false
}

func animatedGIF(data section) (bool, error) {
	inspection, err := inspectGIF(data)
	return inspection.frames > 1, err
}

type gifInspection struct {
	frames       int
	decodedBytes uint64
}

func inspectGIF(data section) (gifInspection, error) {
	inspection := gifInspection{}
	header, ok := data.bytes(0, 13)
	if !ok || (string(header[:6]) != "GIF87a" && string(header[:6]) != "GIF89a") {
		return inspection, errors.New("invalid GIF header")
	}
	pos := int64(13)
	packed := header[10]
	if packed&0x80 != 0 {
		pos += 3 * (1 << ((packed & 0x07) + 1))
	}
	for pos < data.size {
		introducer, ok := data.bytes(pos, 1)
		if !ok {
			return inspection, errors.New("truncated GIF block")
		}
		switch introducer[0] {
		case 0x3b:
			if inspection.frames == 0 || pos != data.size-1 {
				return inspection, errors.New("invalid GIF trailer")
			}
			return inspection, nil
		case 0x2c:
			descriptor, ok := data.bytes(pos, 10)
			if !ok {
				return inspection, errors.New("invalid GIF image descriptor")
			}
			width := uint64(binary.LittleEndian.Uint16(descriptor[5:7]))
			height := uint64(binary.LittleEndian.Uint16(descriptor[7:9]))
			if width == 0 || height == 0 {
				return inspection, errors.New("invalid GIF frame dimensions")
			}
			// gif.DecodeAll retains every frame. Include conservative per-frame
			// overhead so many tiny frames cannot bypass the memory bound.
			frameBytes := width*height + 4096
			if frameBytes > uint64(maxDecodedGIFBytes)-inspection.decodedBytes {
				return inspection, errors.New("GIF decoded data exceeds structural validation limit")
			}
			inspection.frames++
			inspection.decodedBytes += frameBytes
			localPacked := descriptor[9]
			pos += 10
			if localPacked&0x80 != 0 {
				pos += 3 * (1 << ((localPacked & 0x07) + 1))
			}
			if pos >= data.size {
				return inspection, errors.New("invalid GIF image data")
			}
			pos++
			var err error
			pos, err = skipSubBlocks(data, pos)
			if err != nil {
				return inspection, err
			}
		case 0x21:
			if pos+2 > data.size {
				return inspection, errors.New("invalid GIF extension")
			}
			pos += 2
			var err error
			pos, err = skipSubBlocks(data, pos)
			if err != nil {
				return inspection, err
			}
		default:
			return inspection, errors.New("invalid GIF block")
		}
	}
	return inspection, errors.New("missing GIF trailer")
}

func skipSubBlocks(data section, pos int64) (int64, error) {
	for pos < data.size {
		length, ok := data.bytes(pos, 1)
		if !ok {
			break
		}
		size := int64(length[0])
		pos++
		if size == 0 {
			return pos, nil
		}
		if pos+size > data.size {
			return 0, errors.New("invalid image data block")
		}
		pos += size
	}
	return 0, errors.New("unterminated image data block")
}

func animatedWebP(data section) bool {
	header, ok := data.bytes(0, 12)
	if !ok || string(header[:4]) != "RIFF" || string(header[8:12]) != "WEBP" {
		return false
	}
	for pos := int64(12); pos+8 <= data.size; {
		chunk, ok := data.bytes(pos, 8)
		if !ok {
			return false
		}
		name := string(chunk[:4])
		if name == "ANIM" || name == "ANMF" {
			return true
		}
		size := int64(binary.LittleEndian.Uint32(chunk[4:8]))
		pos += 8 + size + size%2
	}
	return false
}

func animatedAVIF(data section) bool {
	animated := false
	_ = walkAVIFBoxes(data, func(name string, payload section) {
		if animated || name != "ftyp" || payload.size < 8 {
			return
		}
		// The major brand, then the compatible brands after the minor version.
		for pos := int64(0); pos+4 <= payload.size; pos += 4 {
			if pos == 4 {
				continue
			}
			brand, ok := payload.bytes(pos, 4)
			if !ok {
				return
			}
			if string(brand) == "avis" {
				animated = true
				return
			}
		}
	})
	return animated
}

func walkAVIFBoxes(data section, visit func(name string, payload section)) error {
	for pos := int64(0); pos < data.size; {
		header, ok := data.bytes(pos, 8)
		if !ok {
			return errors.New("truncated AVIF box")
		}
		size := uint64(binary.BigEndian.Uint32(header[:4]))
		name := string(header[4:8])
		headerSize := uint64(8)
		if size == 1 {
			extended, ok := data.bytes(pos+8, 8)
			if !ok {
				return errors.New("truncated AVIF extended box")
			}
			size = binary.BigEndian.Uint64(extended)
			headerSize = 16
		} else if size == 0 {
			size = uint64(data.size - pos)
		}
		if size < headerSize || size > uint64(data.size-pos) {
			return errors.New("invalid AVIF box length")
		}
		visit(name, data.sub(pos+int64(headerSize), int64(size-headerSize)))
		pos += int64(size)
	}
	return nil
}

func withinPixelLimit(width, height int) bool {
	return width > 0 && height > 0 && int64(width)*int64(height) <= MaxPixels
}
