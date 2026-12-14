// Package web holds the browser interface: plain HTML, CSS and JavaScript
// modules with no build step and no third-party code.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var files embed.FS

// Static returns the files served at /.
func Static() fs.FS {
	sub, _ := fs.Sub(files, "static")
	return sub
}
