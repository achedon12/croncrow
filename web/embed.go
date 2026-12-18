// Package web embeds the built UI (web/dist). The folder holds only a
// .gitkeep until `npm run build` (or `make ui`) runs; the server then
// shows a placeholder page instead of the UI.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built UI and whether it contains an index.html.
func Dist() (fs.FS, bool) {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, false
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil, false
	}
	return sub, true
}
