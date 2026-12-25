package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
	"github.com/walnut-cms/walnutcms/internal/imageprocessing"
	"github.com/walnut-cms/walnutcms/internal/mediaupload"
)

var (
	ErrAssetTooLarge    = errors.New("asset exceeds the maximum allowed size")
	ErrUnsupportedAsset = errors.New("unsupported asset type")
	ErrInvalidImage     = errors.New("invalid image")
)

// MediaFile is an upload held in memory or spooled to disk, such as a
// multipart file part. Media code reads it in place instead of copying it.
type MediaFile interface {
	io.ReadSeeker
	io.ReaderAt
}

type PreparedAssetIngestion struct {
	SizeBytes  int64
	MimeType   string
	Extension  string
	Width      *int
	Height     *int
	IsAnimated bool
	source     MediaFile
}

func PrepareAssetIngestion(ctx context.Context, file MediaFile, maxBytes int64) (*PreparedAssetIngestion, error) {
	mimeType, extension, err := mediaupload.Detect(file)
	if err != nil {
		return nil, err
	}
	if extension == "" {
		return nil, ErrUnsupportedAsset
	}
	sizeBytes, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if sizeBytes > maxBytes {
		return nil, ErrAssetTooLarge
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}

	prepared := &PreparedAssetIngestion{
		SizeBytes: sizeBytes,
		MimeType:  mimeType,
		Extension: extension,
		source:    file,
	}
	if strings.HasPrefix(mimeType, "image/") {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Analysis reads container headers only; pixels are never decoded in
		// the server process and the file is never loaded into memory.
		metadata, err := imageprocessing.AnalyzeReader(file, sizeBytes, mimeType)
		if errors.Is(err, imageprocessing.ErrUnreadable) {
			return nil, err
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidImage, err)
		}
		prepared.Width = &metadata.Width
		prepared.Height = &metadata.Height
		prepared.IsAnimated = metadata.IsAnimated
	}
	return prepared, nil
}

func (p *PreparedAssetIngestion) Reader() (io.Reader, error) {
	if _, err := p.source.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return p.source, nil
}

func (p *PreparedAssetIngestion) OriginalStorageKey(assetID uuid.UUID) string {
	return fmt.Sprintf("uploads/%s/original%s", assetID, p.Extension)
}

func (p *PreparedAssetIngestion) IsImage() bool {
	return strings.HasPrefix(p.MimeType, "image/")
}
