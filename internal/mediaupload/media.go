package mediaupload

import (
	"bytes"
	"encoding/binary"
	"io"
	"net/http"
	"strings"
)

// MultipartMemoryBytes keeps only a small prefix of uploaded files in memory;
// larger file parts are spooled to disk by net/http.
const MultipartMemoryBytes int64 = 1 << 20

var extensions = map[string]string{
	"image/jpeg":      ".jpg",
	"image/png":       ".png",
	"image/gif":       ".gif",
	"image/webp":      ".webp",
	"image/avif":      ".avif",
	"application/pdf": ".pdf",
}

// Detect identifies an allowed media type from file contents and rewinds file.
func Detect(file io.ReadSeeker) (mimeType, extension string, err error) {
	buf := make([]byte, 512)
	n, err := file.Read(buf)
	if err != nil && err != io.EOF {
		return "", "", err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", "", err
	}
	mimeType = http.DetectContentType(buf[:n])
	if hasAVIFBrand(buf[:n]) {
		mimeType = "image/avif"
	}
	if idx := strings.IndexByte(mimeType, ';'); idx >= 0 {
		mimeType = strings.TrimSpace(mimeType[:idx])
	}
	return mimeType, extensions[mimeType], nil
}

func hasAVIFBrand(data []byte) bool {
	for offset := 0; len(data)-offset >= 8; {
		box := data[offset:]
		size := uint64(binary.BigEndian.Uint32(box[:4]))
		headerSize := 8
		if size == 1 {
			if len(box) < 16 {
				return false
			}
			size = binary.BigEndian.Uint64(box[8:16])
			headerSize = 16
		}
		if size != 0 && size < uint64(headerSize) {
			return false
		}

		availableSize := len(box)
		if size != 0 && size < uint64(availableSize) {
			availableSize = int(size)
		}
		if bytes.Equal(box[4:8], []byte("ftyp")) {
			payload := box[headerSize:availableSize]
			if len(payload) < 8 {
				return false
			}
			if isAVIFBrand(payload[:4]) {
				return true
			}
			for compatible := payload[8:]; len(compatible) >= 4; compatible = compatible[4:] {
				if isAVIFBrand(compatible[:4]) {
					return true
				}
			}
			return false
		}
		if size == 0 || size > uint64(len(box)) {
			return false
		}
		offset += int(size)
	}
	return false
}

func isAVIFBrand(brand []byte) bool {
	return bytes.Equal(brand, []byte("avif")) || bytes.Equal(brand, []byte("avis"))
}

// TypeForExtension returns the media type stored under a file extension
// (".jpg"), the reverse of Extension.
func TypeForExtension(extension string) (string, bool) {
	for mimeType, known := range extensions {
		if strings.EqualFold(known, extension) {
			return mimeType, true
		}
	}
	return "", false
}

func Extension(mimeType string) (string, bool) {
	extension, ok := extensions[mimeType]
	return extension, ok
}
