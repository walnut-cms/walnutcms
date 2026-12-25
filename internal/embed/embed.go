package embed

import (
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
)

func StaticHandler(isProduction bool) http.Handler {
	if !isProduction {
		return developmentFallbackHandler()
	}
	return productionHandler()
}

var hashedAsset = regexp.MustCompile(`-[A-Za-z0-9_-]{8,}\.[a-zA-Z0-9]+$`)

func productionHandler() http.Handler {
	dist, err := frontendFS()
	if err != nil {
		panic(err)
	}

	return serveFrontend(dist)
}

func serveFrontend(dist fs.FS) http.Handler {
	assets, err := indexAssets(dist)
	if err != nil {
		panic(err)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assetPath := path.Clean(r.URL.Path)
		if assetPath == "/" {
			assetPath = "/index.html"
		}
		item, found := assets[strings.TrimPrefix(assetPath, "/")]
		if !found {
			if strings.HasPrefix(assetPath, "/assets/") || path.Ext(assetPath) != "" {
				w.Header().Set("Cache-Control", "no-store")
				http.NotFound(w, r)
				return
			}
			assetPath = "/index.html"
			if item, found = assets["index.html"]; !found {
				http.NotFound(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		if strings.HasPrefix(assetPath, "/assets/") && hashedAsset.MatchString(assetPath) {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}

		item.serve(w, r, dist)
	})
}

func developmentFallbackHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api") || r.URL.Path == "/health" {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}

		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("Development mode: Frontend is served by Vite at http://localhost:5173\n\nRun 'cd web && pnpm dev' to start the frontend dev server."))
	})
}
