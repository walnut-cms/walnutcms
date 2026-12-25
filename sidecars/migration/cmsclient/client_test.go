package cmsclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestUploadAssetInvalidBaseURLDoesNotBlockMultipartProducer(t *testing.T) {
	client := New("http://[::1", "token", "site-1")
	done := make(chan error, 1)

	go func() {
		_, err := client.UploadAsset(
			context.Background(),
			"wordpress",
			"media-1",
			"checksum",
			"Alt text",
			"image.jpg",
			"image/jpeg",
			1<<20,
			strings.NewReader(strings.Repeat("x", 1<<20)),
		)
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected invalid base URL error")
		}
	case <-time.After(time.Second):
		t.Fatal("UploadAsset blocked waiting for the multipart producer")
	}
}

func TestRunHonorsRetryAfterAndSendsRunToken(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cmsp_run" {
			t.Errorf("unexpected Authorization header %q", r.Header.Get("Authorization"))
		}
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"code":"rate_limited","message":"slow down"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"run_id":"run-1","plugin_id":"sidecar.test","site_id":"site-1","permissions":["content:import"],"job":{"id":"job-1","kind":"test_import","status":"pending","payload":{},"file_name":"a.xml","file_size":3}}}`)
	}))
	defer server.Close()

	started := time.Now()
	run, err := New(server.URL, "cmsp_run", "site-1").Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(started); waited < time.Second {
		t.Fatalf("retried after %s, want the server's Retry-After of 1s", waited)
	}
	if run.RunID != "run-1" || run.Job == nil || run.Job.ID != "job-1" || run.Job.Status != "pending" {
		t.Fatalf("unexpected run context %+v", run)
	}
}

func TestRetryDelayCapsRetryAfter(t *testing.T) {
	if got := retryDelay(1, time.Hour); got != maxRetryAfter {
		t.Fatalf("retryDelay = %s, want %s", got, maxRetryAfter)
	}
}

// A rate-limited upload is sent again from the start of the file instead of
// failing the media item.
func TestUploadAssetRetriesFromTheStartAfterRateLimit(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, _, err := r.FormFile("file")
		if err != nil {
			t.Errorf("read upload: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(file)
		if string(body) != "image-bytes" {
			t.Errorf("attempt %d sent %q, want the whole file", calls.Load()+1, body)
		}
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"code":"rate_limited","message":"slow down"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"asset_id":"asset-1","url":"/a.jpg","action":"created"}}`)
	}))
	defer server.Close()

	result, err := New(server.URL, "cmsp_run", "site-1").UploadAsset(
		context.Background(), "wordpress", "media-1", "checksum", "", "a.jpg", "image/jpeg", 11,
		strings.NewReader("image-bytes"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || result.AssetID != "asset-1" {
		t.Fatalf("calls = %d, result = %+v; want one retry and the created asset", calls.Load(), result)
	}
}
