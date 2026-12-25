package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/models"
)

// configureLocalForTest points local storage at a temporary directory. The
// setting is process-wide, so tests that use it must not run in parallel.
func configureLocalForTest(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := ConfigureLocal(dir, "https://cms.example.com/"); err != nil {
		t.Fatalf("ConfigureLocal() error = %v", err)
	}
	t.Cleanup(func() { _ = ConfigureLocal("", "") })
	return dir
}

func TestLocalClientStoresReadsAndDeletesObjects(t *testing.T) {
	dir := configureLocalForTest(t)
	client := NewClientForSite(&models.Site{ID: "blog", StorageProvider: string(ProviderLocal)})
	ctx := context.Background()
	key := "uploads/3f0c/original.jpg"
	body := []byte("image bytes")

	result, err := client.Upload(ctx, key, "image/jpeg", bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("Upload() error = %v", err)
	}
	wantURL := "https://cms.example.com/api/media/blog/uploads/3f0c/original.jpg"
	if result.StorageKey != key || result.PublicURL != wantURL {
		t.Fatalf("Upload() = %+v, want key %q and URL %q", result, key, wantURL)
	}
	stored, err := os.ReadFile(filepath.Join(dir, "blog", "uploads", "3f0c", "original.jpg"))
	if err != nil || !bytes.Equal(stored, body) {
		t.Fatalf("stored file = %q, %v; want %q", stored, err, body)
	}

	reader, err := client.Download(ctx, key)
	if err != nil {
		t.Fatalf("Download() error = %v", err)
	}
	downloaded, readErr := io.ReadAll(reader)
	if closeErr := reader.Close(); readErr != nil || closeErr != nil || !bytes.Equal(downloaded, body) {
		t.Fatalf("Download() = %q, read %v, close %v; want %q", downloaded, readErr, closeErr, body)
	}

	if err := client.DeleteObject(ctx, key); err != nil {
		t.Fatalf("DeleteObject() error = %v", err)
	}
	if _, err := client.Download(ctx, key); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Download() after delete error = %v, want fs.ErrNotExist", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "blog", "uploads")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("empty parent directories were kept: %v", err)
	}
	if err := client.DeleteObject(ctx, key); err != nil {
		t.Fatalf("DeleteObject() of a missing object error = %v, want nil", err)
	}
	if err := NewLocalClient("never-used").DeleteObject(ctx, key); err != nil {
		t.Fatalf("DeleteObject() for a site without a directory error = %v, want nil", err)
	}
}

func TestLocalClientDeleteKeepsSiblingObjects(t *testing.T) {
	configureLocalForTest(t)
	client := NewLocalClient("blog")
	ctx := context.Background()
	for _, key := range []string{"uploads/a/original.png", "uploads/a/thumb/small.png"} {
		if _, err := client.Upload(ctx, key, "image/png", strings.NewReader("x"), 1); err != nil {
			t.Fatalf("Upload(%q) error = %v", key, err)
		}
	}
	if err := client.DeleteObject(ctx, "uploads/a/thumb/small.png"); err != nil {
		t.Fatalf("DeleteObject() error = %v", err)
	}
	reader, err := client.Download(ctx, "uploads/a/original.png")
	if err != nil {
		t.Fatalf("sibling object was removed: %v", err)
	}
	_ = reader.Close()
}

func TestLocalClientRejectsSizeMismatchWithoutLeavingFiles(t *testing.T) {
	dir := configureLocalForTest(t)
	client := NewLocalClient("blog")

	_, err := client.Upload(context.Background(), "uploads/a/original.png", "image/png", strings.NewReader("short"), 99)
	if err == nil {
		t.Fatal("Upload() with a wrong content length succeeded")
	}
	entries, readErr := os.ReadDir(filepath.Join(dir, "blog", "uploads", "a"))
	if readErr != nil {
		t.Fatalf("ReadDir() error = %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("failed upload left %d file(s) behind", len(entries))
	}
}

func TestLocalClientStopsWhenContextIsCanceled(t *testing.T) {
	configureLocalForTest(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewLocalClient("blog").Upload(ctx, "uploads/a/original.png", "image/png", strings.NewReader("data"), 4)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Upload() error = %v, want context.Canceled", err)
	}
}

func TestLocalClientRejectsPathsOutsideTheSiteDirectory(t *testing.T) {
	dir := configureLocalForTest(t)
	outside := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	client := NewLocalClient("blog")
	ctx := context.Background()
	if _, err := client.Upload(ctx, "ok.png", "image/png", strings.NewReader("x"), 1); err != nil {
		t.Fatalf("Upload() error = %v", err)
	}

	for _, key := range []string{
		"", "../secret.txt", "uploads/../../secret.txt", "/secret.txt", `..\secret.txt`,
		"uploads//a.png", ".hidden", "uploads/.upload-abc", "C:secret.txt", "uploads/./a.png",
	} {
		if _, err := client.Upload(ctx, key, "image/png", strings.NewReader("x"), 1); !errors.Is(err, ErrInvalidLocalPath) {
			t.Errorf("Upload(%q) error = %v, want ErrInvalidLocalPath", key, err)
		}
		if _, err := client.Download(ctx, key); !errors.Is(err, ErrInvalidLocalPath) {
			t.Errorf("Download(%q) error = %v, want ErrInvalidLocalPath", key, err)
		}
		if err := client.DeleteObject(ctx, key); !errors.Is(err, ErrInvalidLocalPath) {
			t.Errorf("DeleteObject(%q) error = %v, want ErrInvalidLocalPath", key, err)
		}
	}
	for _, siteID := range []string{"", "..", ".", "a/b", `a\b`, ".git"} {
		if _, _, err := OpenLocalObject(siteID, "ok.png"); !errors.Is(err, ErrInvalidLocalPath) {
			t.Errorf("OpenLocalObject(site %q) error = %v, want ErrInvalidLocalPath", siteID, err)
		}
	}
	if content, err := os.ReadFile(outside); err != nil || string(content) != "secret" {
		t.Fatalf("file outside the site directory changed: %q, %v", content, err)
	}
}

func TestLocalClientDoesNotFollowSymlinksOutOfTheSiteDirectory(t *testing.T) {
	dir := configureLocalForTest(t)
	client := NewLocalClient("blog")
	if err := client.CheckWritable(); err != nil {
		t.Fatalf("CheckWritable() error = %v", err)
	}
	outside := filepath.Join(dir, "outside")
	if err := os.Mkdir(outside, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.png"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "blog", "link")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("creating symlinks needs elevated rights on this machine: %v", err)
		}
		t.Fatal(err)
	}
	if reader, err := client.Download(context.Background(), "link/secret.png"); err == nil {
		_ = reader.Close()
		t.Fatal("Download() followed a symlink out of the site directory")
	}
}

func TestLocalClientReportsMissingConfiguration(t *testing.T) {
	if err := ConfigureLocal("", ""); err != nil {
		t.Fatal(err)
	}
	if LocalEnabled() {
		t.Fatal("LocalEnabled() = true without a directory")
	}
	client := NewLocalClient("blog")
	ctx := context.Background()
	if _, err := client.Upload(ctx, "a.png", "image/png", strings.NewReader("x"), 1); !errors.Is(err, ErrLocalNotConfigured) {
		t.Fatalf("Upload() error = %v, want ErrLocalNotConfigured", err)
	}
	if _, err := client.Download(ctx, "a.png"); !errors.Is(err, ErrLocalNotConfigured) {
		t.Fatalf("Download() error = %v, want ErrLocalNotConfigured", err)
	}
	if err := client.DeleteObject(ctx, "a.png"); !errors.Is(err, ErrLocalNotConfigured) {
		t.Fatalf("DeleteObject() error = %v, want ErrLocalNotConfigured", err)
	}
	if err := client.CheckWritable(); !errors.Is(err, ErrLocalNotConfigured) {
		t.Fatalf("CheckWritable() error = %v, want ErrLocalNotConfigured", err)
	}
}

func TestLocalClientEscapesPublicURLSegments(t *testing.T) {
	configureLocalForTest(t)
	got := NewLocalClient("blog").GetPublicURL("uploads/a b/original#1.png")
	want := "https://cms.example.com/api/media/blog/uploads/a%20b/original%231.png"
	if got != want {
		t.Fatalf("GetPublicURL() = %q, want %q", got, want)
	}
}

// A delete that empties a directory prunes it. An upload into that directory
// at the same time must recreate it rather than fail.
func TestLocalClientUploadSurvivesConcurrentDirectoryPruning(t *testing.T) {
	configureLocalForTest(t)
	client := NewClientForSite(&models.Site{ID: "blog", StorageProvider: string(ProviderLocal)})
	ctx := context.Background()
	body := []byte("bytes")

	for round := range 200 {
		if _, err := client.Upload(ctx, "uploads/shared/original", "", bytes.NewReader(body), int64(len(body))); err != nil {
			t.Fatalf("round %d: seed Upload() error = %v", round, err)
		}
		deleted := make(chan error, 1)
		go func() { deleted <- client.DeleteObject(ctx, "uploads/shared/original") }()
		_, uploadErr := client.Upload(ctx, "uploads/shared/thumbnail", "", bytes.NewReader(body), int64(len(body)))
		if err := <-deleted; err != nil {
			t.Fatalf("round %d: DeleteObject() error = %v", round, err)
		}
		if uploadErr != nil {
			t.Fatalf("round %d: Upload() during a concurrent delete error = %v", round, uploadErr)
		}
		if err := client.DeleteObject(ctx, "uploads/shared/thumbnail"); err != nil {
			t.Fatalf("round %d: cleanup DeleteObject() error = %v", round, err)
		}
	}
}
