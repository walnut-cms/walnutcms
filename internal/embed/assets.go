package embed

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/httpencoding"
)

// encodings lists how the frontend build may have compressed a file, best
// first. The build replaces a compressible file with its encoded forms, which
// keeps the binary small and means no request pays for compression.
var encodings = []struct{ name, suffix string }{
	{"br", ".br"},
	{"gzip", ".gz"},
}

// asset is one frontend file as the browser names it.
type asset struct {
	name        string
	contentType string
	etag        string
	// encoded maps a content encoding to the file holding it. A file the build
	// left alone has none and is served from name.
	encoded map[string]string
}

// indexAssets lists the files a browser may request. It reads every file once
// at startup so each has a validator: the embedded filesystem has no
// modification times, without which no browser could revalidate.
func indexAssets(dist fs.FS) (map[string]*asset, error) {
	assets := map[string]*asset{}
	err := fs.WalkDir(dist, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, encoding := file, ""
		for _, candidate := range encodings {
			if trimmed, found := strings.CutSuffix(file, candidate.suffix); found {
				name, encoding = trimmed, candidate.name
				break
			}
		}
		item := assets[name]
		if item == nil {
			item = &asset{name: name, contentType: mime.TypeByExtension(path.Ext(name)), encoded: map[string]string{}}
			assets[name] = item
		}
		if encoding != "" {
			item.encoded[encoding] = file
		}
		// Hashed files are immutable and never revalidated. The rest are tiny.
		if item.etag == "" && !hashedAsset.MatchString(name) {
			content, err := fs.ReadFile(dist, file)
			if err != nil {
				return err
			}
			digest := sha256.Sum256(content)
			item.etag = `W/"` + hex.EncodeToString(digest[:12]) + `"`
		}
		return nil
	})
	return assets, err
}

// serve writes the asset in the best encoding the client accepts. Setting
// Content-Encoding keeps the compression middleware from touching it.
func (a *asset) serve(w http.ResponseWriter, r *http.Request, dist fs.FS) {
	if a.contentType != "" {
		w.Header().Set("Content-Type", a.contentType)
	}
	if a.etag != "" {
		w.Header().Set("ETag", a.etag)
	}
	if len(a.encoded) == 0 {
		a.serveFile(w, r, dist, a.name)
		return
	}
	for _, encoding := range encodings {
		if file, ok := a.encoded[encoding.name]; ok && httpencoding.Accepts(r, encoding.name) {
			w.Header().Set("Content-Encoding", encoding.name)
			a.serveFile(w, r, dist, file)
			return
		}
	}
	a.serveDecoded(w, r, dist)
}

func (a *asset) serveFile(w http.ResponseWriter, r *http.Request, dist fs.FS, file string) {
	opened, err := dist.Open(file)
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	defer opened.Close()
	// Embedded files are seekable, so they are sent without being copied.
	content, seekable := opened.(io.ReadSeeker)
	info, err := opened.Stat()
	if err != nil || !seekable {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if w.Header().Get("Content-Encoding") != "" {
		// ServeContent leaves the length out of an encoded response.
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	}
	http.ServeContent(w, r, a.name, info.ModTime(), content)
}

// serveDecoded handles a client that accepts neither encoding.
func (a *asset) serveDecoded(w http.ResponseWriter, r *http.Request, dist fs.FS) {
	file, err := dist.Open(a.encoded["gzip"])
	if err != nil {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, reader)
	}
}
