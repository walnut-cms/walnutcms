//go:build !production

package embed

import (
	"embed"
	"io/fs"
)

// The default build embeds a tiny placeholder so a clean checkout can compile
// and run backend tests without first generating frontend artifacts.
//
//go:embed placeholder
var placeholderFS embed.FS

func frontendFS() (fs.FS, error) {
	return fs.Sub(placeholderFS, "placeholder")
}
