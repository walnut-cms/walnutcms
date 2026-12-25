package public

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"

	"github.com/go-chi/chi/v5"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/mediaupload"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

// ServeMedia serves an object from local storage. It is the public URL of
// every asset on a site that uses the local storage provider, so it mirrors a
// public bucket: no authentication, no database access, and long-lived
// caching. Object keys are never reused, which makes a stored object immutable.
func (h *Handler) ServeMedia(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "*")
	file, info, err := storage.OpenLocalObject(chi.URLParam(r, "site"), key)
	if err != nil {
		expected := errors.Is(err, fs.ErrNotExist) ||
			errors.Is(err, storage.ErrInvalidLocalPath) ||
			errors.Is(err, storage.ErrLocalNotConfigured)
		if !expected {
			slog.ErrorContext(r.Context(), "Failed to open local media object", "error", err)
		}
		response.NotFound(w, "Media")
		return
	}
	defer file.Close()

	// The type comes from the extension the upload pipeline assigned after
	// inspecting the file contents. Anything else is sent as a download, and
	// the global nosniff header stops browsers from guessing.
	contentType, known := mediaupload.TypeForExtension(path.Ext(key))
	if !known {
		contentType = "application/octet-stream"
		w.Header().Set("Content-Disposition", "attachment")
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	// ServeContent handles HEAD, Range, and If-Modified-Since.
	http.ServeContent(w, r, "", info.ModTime(), file)
}
