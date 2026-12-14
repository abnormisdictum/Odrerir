// Package web holds the browser interface: plain HTML, CSS and JavaScript
// modules with no build step and no third-party code.
package web

import (
	"embed"
	"io/fs"
)

// all: keeps the vendored libraries' files whose names start with "_".
//
//go:embed all:static
var files embed.FS

// Static returns the files served at /.
func Static() fs.FS {
	sub, _ := fs.Sub(files, "static")
	return sub
}
