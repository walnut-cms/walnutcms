package embed

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestFrontendCachePolicy(t *testing.T) {
	handler := serveFrontend(fstest.MapFS{
		"index.html":               {Data: []byte("<html>CMS</html>")},
		"assets/index-AbCd1234.js": {Data: []byte("console.log('cms')")},
	})
	for _, tc := range []struct {
		path, method, cache string
		status              int
	}{
		{"/", "GET", "no-cache", 200},
		{"/content/articles", "GET", "no-cache", 200},
		{"/assets/index-AbCd1234.js", "GET", "public, max-age=31536000, immutable", 200},
		{"/assets/index-AbCd1234.js", "HEAD", "public, max-age=31536000, immutable", 200},
		{"/assets/missing-AbCd1234.js", "GET", "no-store", 404},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != tc.status || w.Header().Get("Cache-Control") != tc.cache {
				t.Fatalf("%d %v", w.Code, w.Header())
			}
			if tc.method == http.MethodHead && w.Body.Len() != 0 {
				t.Fatal("HEAD returned a body")
			}
		})
	}
}

func TestPrecompressedAssets(t *testing.T) {
	const script = "console.log('cms')"
	var zipped bytes.Buffer
	writer := gzip.NewWriter(&zipped)
	if _, err := writer.Write([]byte(script)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	handler := serveFrontend(fstest.MapFS{
		"index.html":                  {Data: []byte("<html>CMS</html>")},
		"assets/index-AbCd1234.js.br": {Data: []byte("brotli bytes")},
		"assets/index-AbCd1234.js.gz": {Data: zipped.Bytes()},
	})
	for _, tc := range []struct{ accept, encoding, body string }{
		{"gzip, br", "br", "brotli bytes"},
		{"gzip", "gzip", zipped.String()},
		{"", "", script},
	} {
		t.Run("accepts "+tc.accept, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/assets/index-AbCd1234.js", nil)
			request.Header.Set("Accept-Encoding", tc.accept)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, request)
			if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != tc.encoding || w.Body.String() != tc.body {
				t.Fatalf("%d %v %q", w.Code, w.Header(), w.Body.String())
			}
			if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/javascript") && !strings.HasPrefix(got, "application/javascript") {
				t.Fatalf("Content-Type = %q", got)
			}
		})
	}
}

func TestIndexRevalidates(t *testing.T) {
	handler := serveFrontend(fstest.MapFS{"index.html": {Data: []byte("<html>CMS</html>")}})
	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/", nil))
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("index.html has no validator")
	}
	request := httptest.NewRequest(http.MethodGet, "/content/articles", nil)
	request.Header.Set("If-None-Match", etag)
	second := httptest.NewRecorder()
	handler.ServeHTTP(second, request)
	if second.Code != http.StatusNotModified || second.Body.Len() != 0 {
		t.Fatalf("revalidation = %d with %d bytes, want 304", second.Code, second.Body.Len())
	}
}
