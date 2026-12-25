package middleware

import (
	"bytes"
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"

	chimiddleware "github.com/go-chi/chi/v5/middleware"

	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

// CompressResponses varies both encoded and identity responses. It wraps
// response caching: cache entries set Content-Encoding themselves when they
// send stored gzip bytes, and the compressor passes those through unchanged.
func CompressResponses(next http.Handler) http.Handler {
	compressed := chimiddleware.Compress(5)(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Every media type in local storage is already compressed. Without the
		// compressing writer in between, files go out through sendfile.
		if strings.HasPrefix(r.URL.Path, storage.LocalMediaRoutePrefix+"/") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		// Chi's encoder selection matches names but does not interpret q=0.
		// Normalize explicit quality values before selecting an encoder.
		if strings.Contains(r.Header.Get("Accept-Encoding"), ";") {
			r = r.Clone(r.Context())
			var accepted []string
			for _, item := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
				parts := strings.Split(item, ";")
				quality := 1.0
				for _, parameter := range parts[1:] {
					key, value, _ := strings.Cut(strings.TrimSpace(parameter), "=")
					if strings.EqualFold(key, "q") {
						parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
						if err != nil || parsed < 0 || parsed > 1 {
							quality = 0
						} else {
							quality = parsed
						}
					}
				}
				if quality > 0 {
					accepted = append(accepted, strings.TrimSpace(parts[0]))
				}
			}
			r.Header.Set("Accept-Encoding", strings.Join(accepted, ","))
		}
		compressed.ServeHTTP(w, r)
	})
}

// compressibleContentType matches the API response types that the response
// cache stores gzip-encoded.
func compressibleContentType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json") ||
		strings.HasPrefix(mediaType, "text/")
}

var gzipWriters = sync.Pool{New: func() any {
	writer, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
	return writer
}}

// gzipBytes encodes body once for storage. The default level spends a little
// more CPU than per-request compression because the result is reused.
func gzipBytes(body []byte) ([]byte, error) {
	var buffer bytes.Buffer
	buffer.Grow(len(body)/4 + 64)
	writer := gzipWriters.Get().(*gzip.Writer)
	defer gzipWriters.Put(writer)
	writer.Reset(&buffer)
	if _, err := writer.Write(body); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return bytes.Clone(buffer.Bytes()), nil
}
