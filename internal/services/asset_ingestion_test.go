package services

import (
	"bytes"
	"context"
	"image"
	"io"
	"testing"
)

type countingReadSeeker struct {
	*bytes.Reader
	bytesRead int
}

func (r *countingReadSeeker) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.bytesRead += n
	return n, err
}

func (r *countingReadSeeker) ReadAt(p []byte, offset int64) (int, error) {
	n, err := r.Reader.ReadAt(p, offset)
	r.bytesRead += n
	return n, err
}

func TestPrepareAssetIngestionStreamsNonImages(t *testing.T) {
	content := make([]byte, 4<<20)
	copy(content, []byte("%PDF-1.7\n"))
	source := &countingReadSeeker{Reader: bytes.NewReader(content)}

	prepared, err := PrepareAssetIngestion(context.Background(), source, 5<<20)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.SizeBytes != int64(len(content)) {
		t.Fatalf("size = %d, want %d", prepared.SizeBytes, len(content))
	}
	if source.bytesRead > 512 {
		t.Fatalf("preparation read %d bytes, want at most the MIME prefix", source.bytesRead)
	}

	reader, err := prepared.Reader()
	if err != nil {
		t.Fatal(err)
	}
	streamed, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(streamed, content) {
		t.Fatal("streamed upload differs from its source")
	}
}

func TestPrepareAssetIngestionReadsOnlyImageHeaders(t *testing.T) {
	const width, height = 1200, 800
	// A JPEG header followed by a long scan stands in for a large photo.
	var encoded bytes.Buffer
	if err := jpegEncode(&encoded, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	encoded.Write(make([]byte, 8<<20))
	source := &countingReadSeeker{Reader: bytes.NewReader(encoded.Bytes())}

	prepared, err := PrepareAssetIngestion(context.Background(), source, 16<<20)
	if err != nil {
		t.Fatal(err)
	}
	if *prepared.Width != width || *prepared.Height != height {
		t.Fatalf("dimensions = %dx%d, want %dx%d", *prepared.Width, *prepared.Height, width, height)
	}
	if source.bytesRead > 256<<10 {
		t.Fatalf("preparation read %d bytes of an image, want headers only", source.bytesRead)
	}
}
