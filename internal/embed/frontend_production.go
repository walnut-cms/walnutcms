//go:build production

package embed

import (
	"embed"
	"io/fs"
)

// Production builds are intentionally coupled to a completed Vite build. If
// dist is missing, compilation fails instead of shipping a placeholder UI.
//
//go:embed all:dist
var productionFS embed.FS

func frontendFS() (fs.FS, error) {
	return fs.Sub(productionFS, "dist")
}
