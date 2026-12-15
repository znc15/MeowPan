//go:build embedweb

package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embeddedDist embed.FS

// HasEmbedded reports whether the production frontend bundle was compiled into this binary.
func HasEmbedded() bool {
	return true
}

// DistFS returns the embedded frontend dist filesystem rooted at dist/.
func DistFS() (fs.FS, error) {
	return fs.Sub(embeddedDist, "dist")
}
