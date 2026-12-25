package public

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

// mediaServer serves local media the way the router mounts it. Local storage
// is process-wide, so these tests do not run in parallel.
func mediaServer(t *testing.T) (http.Handler, *storage.LocalClient) {
	t.Helper()
	if err := storage.ConfigureLocal(t.TempDir(), "https://cms.example.com"); err != nil {
		t.Fatalf("ConfigureLocal() error = %v", err)
	}
	t.Cleanup(func() { _ = storage.ConfigureLocal("", "") })

	handler := New(nil)
	router := chi.NewRouter()
	router.Get("/api/media/{site}/*", handler.ServeMedia)
	router.Head("/api/media/{site}/*", handler.ServeMedia)
	return router, storage.NewLocalClient("blog")
}

func storeMedia(t *testing.T, client *storage.LocalClient, key, body string) {
	t.Helper()
	if _, err := client.Upload(context.Background(), key, "", strings.NewReader(body), int64(len(body))); err != nil {
		t.Fatalf("Upload(%q) error = %v", key, err)
	}
}

func TestServeMediaReturnsStoredObject(t *testing.T) {
	router, client := mediaServer(t)
	storeMedia(t, client, "uploads/a/original.webp", "webp-bytes")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/media/blog/uploads/a/original.webp", nil))

	if recorder.Code != http.StatusOK || recorder.Body.String() != "webp-bytes" {
		t.Fatalf("GET = %d %q, want 200 with the stored bytes", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "image/webp" {
		t.Fatalf("Content-Type = %q, want image/webp", got)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if recorder.Header().Get("Last-Modified") == "" {
		t.Fatal("Last-Modified is missing")
	}
}

func TestServeMediaSupportsHeadAndRangeRequests(t *testing.T) {
	router, client := mediaServer(t)
	storeMedia(t, client, "uploads/a/original.pdf", "0123456789")

	head := httptest.NewRecorder()
	router.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/api/media/blog/uploads/a/original.pdf", nil))
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != "10" {
		t.Fatalf("HEAD = %d, body %d bytes, Content-Length %q", head.Code, head.Body.Len(), head.Header().Get("Content-Length"))
	}

	request := httptest.NewRequest(http.MethodGet, "/api/media/blog/uploads/a/original.pdf", nil)
	request.Header.Set("Range", "bytes=2-5")
	partial := httptest.NewRecorder()
	router.ServeHTTP(partial, request)
	if partial.Code != http.StatusPartialContent || partial.Body.String() != "2345" {
		t.Fatalf("Range GET = %d %q, want 206 %q", partial.Code, partial.Body.String(), "2345")
	}
}

func TestServeMediaSendsUnknownTypesAsDownloads(t *testing.T) {
	router, client := mediaServer(t)
	storeMedia(t, client, "recovery/t1/object.html", "<script>alert(1)</script>")

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/media/blog/recovery/t1/object.html", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("GET = %d, want 200", recorder.Code)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/octet-stream" {
		t.Fatalf("Content-Type = %q, want application/octet-stream", got)
	}
	if got := recorder.Header().Get("Content-Disposition"); got != "attachment" {
		t.Fatalf("Content-Disposition = %q, want attachment", got)
	}
}

func TestServeMediaHidesMissingAndUnaddressablePaths(t *testing.T) {
	router, client := mediaServer(t)
	storeMedia(t, client, "uploads/a/original.png", "png")

	for _, target := range []string{
		"/api/media/blog/uploads/a/missing.png",
		"/api/media/other-site/uploads/a/original.png",
		"/api/media/blog/uploads/a",
		"/api/media/blog/uploads/a/.upload-1234",
		"/api/media/blog/uploads/%2e%2e/%2e%2e/secret.png",
		"/api/media/blog/uploads/a%5coriginal.png",
	} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
		if recorder.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, recorder.Code)
		}
	}
}

func TestServeMediaReturnsNotFoundWhenLocalStorageIsDisabled(t *testing.T) {
	router, _ := mediaServer(t)
	if err := storage.ConfigureLocal("", ""); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/media/blog/uploads/a/original.png", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("GET = %d, want 404", recorder.Code)
	}
}
