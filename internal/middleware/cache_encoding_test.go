package middleware

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCachedJSONIsStoredOnceGzipEncoded(t *testing.T) {
	body := []byte(`{"items":[` + strings.Repeat(`{"title":"walnut"},`, 200) + `{}]}`)
	entry := newCacheEntry(body, "application/json; charset=utf-8", `W/"etag"`, http.StatusOK)
	if entry.Body != nil || len(entry.Gzip) == 0 || len(entry.Gzip) >= len(body) {
		t.Fatalf("entry was not stored gzip-only: body=%d gzip=%d", len(entry.Body), len(entry.Gzip))
	}
	if entry.size("key", "site") >= len(body) {
		t.Fatalf("gzip entry accounted as %d bytes, larger than the %d-byte body", entry.size("key", "site"), len(body))
	}

	handler := CompressResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", entry.ContentType)
		entry.write(w, r)
	}))
	for _, test := range []struct {
		name, acceptEncoding, wantEncoding string
	}{
		{"gzip client receives stored bytes", "gzip, br", "gzip"},
		{"gzip refused with q=0", "gzip;q=0", ""},
		{"identity client", "", ""},
		{"deflate-only client", "deflate", "deflate"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/v1/site/content/post", nil)
			if test.acceptEncoding != "" {
				request.Header.Set("Accept-Encoding", test.acceptEncoding)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if got := response.Header().Get("Content-Encoding"); got != test.wantEncoding {
				t.Fatalf("Content-Encoding = %q, want %q", got, test.wantEncoding)
			}
			if test.wantEncoding == "gzip" && !bytes.Equal(response.Body.Bytes(), entry.Gzip) {
				t.Fatal("gzip client did not receive the stored bytes")
			}
			if got := decodeResponseBody(t, response); !bytes.Equal(got, body) {
				t.Fatalf("decoded body differs: %q", got)
			}
		})
	}
}

func TestCachedIncompressibleResponsesKeepIdentityBytes(t *testing.T) {
	body := []byte("tiny")
	for _, contentType := range []string{"application/json", "image/png"} {
		entry := newCacheEntry(body, contentType, `W/"etag"`, http.StatusOK)
		if entry.Gzip != nil || !bytes.Equal(entry.Body, body) {
			t.Fatalf("%s: incompressible body was not kept as identity bytes", contentType)
		}
	}
}

func decodeResponseBody(t *testing.T, response *httptest.ResponseRecorder) []byte {
	t.Helper()
	var reader io.Reader = response.Body
	switch response.Header().Get("Content-Encoding") {
	case "gzip":
		gz, err := gzip.NewReader(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		reader = gz
	case "deflate":
		reader = flate.NewReader(response.Body)
	}
	decoded, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}
