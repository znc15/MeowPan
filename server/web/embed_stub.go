//go:build !embedweb

package web

import (
	"errors"
	"io/fs"
)

// HasEmbedded reports false when built without `-tags embedweb` (fast dev / api-only builds).
func HasEmbedded() bool {
	return false
}

// DistFS returns fs.ErrNotExist when built without `-tags embedweb`.
func DistFS() (fs.FS, error) {
	return nil, errors.New("embedded web assets not compiled; build with -tags embedweb or set MEOWPAN_WEB_DIST")
}
