// Package public holds the manager's web frontend.
package public

import (
	"embed"
	"io/fs"
)

//go:embed dist
var dist embed.FS

// Webapp is the built frontend, filled by `npm run build` (vite writes it to
// dist/). Before the first build it holds only dist/README.md.
var Webapp fs.FS

func init() {
	var err error
	if Webapp, err = fs.Sub(dist, "dist"); err != nil {
		panic(err)
	}
}
