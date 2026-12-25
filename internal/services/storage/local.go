package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// LocalMediaRoutePrefix is the path, under the application origin, that serves
// objects kept in local storage: <prefix>/<site id>/<object key>.
const LocalMediaRoutePrefix = "/api/media"

var (
	// ErrLocalNotConfigured means this process has no local storage directory.
	ErrLocalNotConfigured = errors.New("local storage is not configured: set LOCAL_STORAGE_DIR")
	// ErrInvalidLocalPath means a site ID or object key cannot name a file
	// inside the local storage directory.
	ErrInvalidLocalPath = errors.New("invalid local storage path")
)

type localSettings struct {
	dir           string
	publicBaseURL string
}

var local atomic.Pointer[localSettings]

// ConfigureLocal sets the directory that holds local-storage objects and the
// origin their URLs are built from. An empty dir leaves local storage
// disabled. Call it once at process startup, before any site client is built.
func ConfigureLocal(dir, publicBaseURL string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		local.Store(nil)
		return nil
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolve local storage directory: %w", err)
	}
	local.Store(&localSettings{dir: absolute, publicBaseURL: strings.TrimRight(strings.TrimSpace(publicBaseURL), "/")})
	return nil
}

// LocalEnabled reports whether this process can serve sites that use local
// storage.
func LocalEnabled() bool {
	return local.Load() != nil
}

// LocalDirectory returns the directory that holds local-storage objects, or ""
// when this process has none.
func LocalDirectory() string {
	if settings := local.Load(); settings != nil {
		return settings.dir
	}
	return ""
}

// LocalClient stores a site's objects as files under
// <local storage directory>/<site id>/<object key>. Every file operation goes
// through an os.Root opened on the site directory, so neither a crafted key
// nor a symlink inside the directory can reach a path outside it.
type LocalClient struct {
	siteID        string
	siteDir       string
	publicBaseURL string
	configErr     error
}

// NewLocalClient returns the local storage client for one site. When local
// storage is not configured, or the site ID cannot be a directory name, the
// client is still returned and every operation reports that error.
func NewLocalClient(siteID string) *LocalClient {
	client := &LocalClient{siteID: siteID}
	settings := local.Load()
	if settings == nil {
		client.configErr = ErrLocalNotConfigured
		return client
	}
	client.publicBaseURL = settings.publicBaseURL
	if !validLocalSegment(siteID) {
		client.configErr = fmt.Errorf("%w: site id %q", ErrInvalidLocalPath, siteID)
		return client
	}
	client.siteDir = filepath.Join(settings.dir, siteID)
	return client
}

// validLocalSegment accepts one path element that is safe as a file or
// directory name on every supported platform. Names starting with a dot are
// reserved for in-progress uploads and are never addressable.
func validLocalSegment(segment string) bool {
	if segment == "" || strings.HasPrefix(segment, ".") {
		return false
	}
	return !strings.ContainsAny(segment, `/\:`+"\x00")
}

// localObjectPath validates an object key and returns it as a slash-separated
// path relative to the site directory.
func localObjectPath(key string) (string, error) {
	if key == "" {
		return "", fmt.Errorf("%w: empty object key", ErrInvalidLocalPath)
	}
	for _, segment := range strings.Split(key, "/") {
		if !validLocalSegment(segment) {
			return "", fmt.Errorf("%w: object key %q", ErrInvalidLocalPath, key)
		}
	}
	return key, nil
}

// openRoot opens the site directory. With create set the directory is made
// first; otherwise a missing directory is reported as fs.ErrNotExist.
func (c *LocalClient) openRoot(create bool) (*os.Root, error) {
	if c.configErr != nil {
		return nil, c.configErr
	}
	if create {
		if err := os.MkdirAll(c.siteDir, 0o750); err != nil {
			return nil, fmt.Errorf("create local storage directory: %w", err)
		}
	}
	return os.OpenRoot(c.siteDir)
}

func (c *LocalClient) Upload(ctx context.Context, key string, _ string, body io.Reader, contentLength int64) (*UploadResult, error) {
	name, err := localObjectPath(key)
	if err != nil {
		return nil, err
	}
	root, err := c.openRoot(true)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	// Write to a temporary file and rename it into place, so a reader never
	// sees a partial object and a failed upload leaves nothing behind.
	temporary, file, err := createUploadFile(root, path.Dir(name))
	if err != nil {
		return nil, err
	}
	committed := false
	closed := false
	defer func() {
		if !closed {
			_ = file.Close()
		}
		if !committed {
			_ = root.Remove(temporary)
		}
	}()

	written, err := io.Copy(file, contextReader{ctx: ctx, reader: body})
	if err != nil {
		return nil, fmt.Errorf("write local storage object: %w", err)
	}
	if contentLength >= 0 && written != contentLength {
		return nil, fmt.Errorf("write local storage object: got %d bytes, expected %d", written, contentLength)
	}
	if err := file.Sync(); err != nil {
		return nil, fmt.Errorf("flush local storage object: %w", err)
	}
	closed = true
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("close local storage object: %w", err)
	}
	if err := root.Rename(temporary, filepath.FromSlash(name)); err != nil {
		return nil, fmt.Errorf("store local storage object: %w", err)
	}
	committed = true

	return &UploadResult{PublicURL: c.GetPublicURL(key), StorageKey: key}, nil
}

// uploadDirectoryAttempts bounds how often Upload recreates a parent
// directory that a concurrent DeleteObject pruned.
const uploadDirectoryAttempts = 5

// createUploadFile creates the object's parent directory and an exclusive
// temporary file in it. DeleteObject removes parent directories once they are
// empty, so a concurrent delete can remove the directory between the two
// steps. That shows up as a missing directory, or on Windows, while the
// removal is pending, as access denied or as a directory that both exists and
// cannot be found. Those errors are retried a bounded number of times so a
// genuinely unwritable directory still fails. Once the temporary file exists
// the directory is no longer empty and stays in place until the rename.
func createUploadFile(root *os.Root, directory string) (string, *os.File, error) {
	for attempt := 1; ; attempt++ {
		temporary, file, err := tryCreateUploadFile(root, directory)
		if err == nil {
			return temporary, file, nil
		}
		retryable := errors.Is(err, fs.ErrNotExist) ||
			errors.Is(err, fs.ErrPermission) ||
			errors.Is(err, fs.ErrExist)
		if !retryable || attempt == uploadDirectoryAttempts {
			return "", nil, err
		}
		time.Sleep(time.Duration(attempt) * time.Millisecond)
	}
}

func tryCreateUploadFile(root *os.Root, directory string) (string, *os.File, error) {
	if directory != "." {
		if err := root.MkdirAll(filepath.FromSlash(directory), 0o750); err != nil {
			return "", nil, fmt.Errorf("create local storage directory: %w", err)
		}
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return "", nil, err
	}
	temporary := filepath.FromSlash(path.Join(directory, localUploadPrefix+hex.EncodeToString(suffix)))
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return "", nil, fmt.Errorf("create local storage object: %w", err)
	}
	return temporary, file, nil
}

func (c *LocalClient) Download(_ context.Context, key string) (io.ReadCloser, error) {
	file, _, err := c.open(key)
	if err != nil {
		return nil, fmt.Errorf("failed to download from local storage: %w", err)
	}
	return file, nil
}

// open returns the object's file and metadata. The file stays usable after
// the directory handle is closed.
func (c *LocalClient) open(key string) (*os.File, fs.FileInfo, error) {
	name, err := localObjectPath(key)
	if err != nil {
		return nil, nil, err
	}
	root, err := c.openRoot(false)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	file, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, nil, fs.ErrNotExist
	}
	return file, info, nil
}

// DeleteObject removes an object. Like object stores, deleting an object that
// does not exist succeeds.
func (c *LocalClient) DeleteObject(_ context.Context, key string) error {
	name, err := localObjectPath(key)
	if err != nil {
		return err
	}
	root, err := c.openRoot(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(filepath.FromSlash(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete local storage object: %w", err)
	}
	// Drop the now-empty parent directories; a directory that still holds
	// files fails to remove and ends the walk.
	for directory := path.Dir(name); directory != "."; directory = path.Dir(directory) {
		if root.Remove(filepath.FromSlash(directory)) != nil {
			break
		}
	}
	return nil
}

func (c *LocalClient) GetPublicURL(key string) string {
	segments := strings.Split(key, "/")
	for index, segment := range segments {
		segments[index] = url.PathEscape(segment)
	}
	return c.publicBaseURL + LocalMediaRoutePrefix + "/" + url.PathEscape(c.siteID) + "/" + strings.Join(segments, "/")
}

// GetSignedURL returns the public URL: local objects are served without
// authentication, so there is nothing to sign.
func (c *LocalClient) GetSignedURL(_ context.Context, key string, _ int64) (string, error) {
	if c.configErr != nil {
		return "", c.configErr
	}
	return c.GetPublicURL(key), nil
}

// CheckWritable proves the site directory can be created and written, so a
// misconfigured or read-only directory is reported when a site is saved
// rather than on its first upload.
func (c *LocalClient) CheckWritable() error {
	root, err := c.openRoot(true)
	if err != nil {
		return err
	}
	defer root.Close()
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	probe := localProbePrefix + hex.EncodeToString(suffix)
	file, err := root.OpenFile(probe, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return fmt.Errorf("local storage directory is not writable: %w", err)
	}
	closeErr := file.Close()
	removeErr := root.Remove(probe)
	if err := errors.Join(closeErr, removeErr); err != nil {
		return fmt.Errorf("local storage directory is not writable: %w", err)
	}
	return nil
}

// Unfinished uploads and write probes start with these prefixes. They are not
// stored objects, so copies of the directory leave them out.
const (
	localUploadPrefix = ".upload-"
	localProbePrefix  = ".probe-"
)

// LocalTemporaryPatterns matches the files in the local storage directory that
// are not stored objects.
var LocalTemporaryPatterns = []string{localUploadPrefix + "*", localProbePrefix + "*"}

// OpenLocalObject opens a stored object for serving. A missing object, a
// missing site directory, and an unaddressable path all satisfy
// errors.Is(err, fs.ErrNotExist) or ErrInvalidLocalPath; the caller closes the
// returned file.
func OpenLocalObject(siteID, key string) (*os.File, fs.FileInfo, error) {
	return NewLocalClient(siteID).open(key)
}

// contextReader stops a copy when the request that feeds it is canceled.
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}
