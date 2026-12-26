// Package web embeds the built single-page web app, so the server is one self-contained binary.
//
// The app is built into web/dist (task web:build). That directory is build output and git-ignored, except for the
// placeholder web/dist/.gitkeep: without any file there, go:embed would fail and the Go code would not compile on
// a checkout whose web app was never built. Vite empties the directory on every build, so web/vite.config.ts
// writes the placeholder again. A binary built without the web app serves 404 problems for non-API paths, which
// is why the build and release tasks build the web app first.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built web app with index.html at its root.
func Dist() fs.FS {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		// The directory name is a constant that the embed directive above guarantees to exist.
		panic("opening the embedded web app: " + err.Error())
	}

	return files
}
