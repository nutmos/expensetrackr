// Package web embeds the static web interface (plain HTML + TypeScript).
//
// The page's scripts live in src/ and are bundled into static/app.js by
// `make web`, which has to run before the server is built.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var embedded embed.FS

// Static returns the static assets rooted at web/static. It panics when the
// binary was built without the page's scripts: the page would stay blank.
func Static() fs.FS {
	sub, err := fs.Sub(embedded, "static")
	if err != nil {
		panic(err)
	}
	if _, err := fs.Stat(sub, "app.js"); err != nil {
		panic("web: static/app.js is missing from this build; run `make web`, then build again")
	}
	return sub
}
