// Package ui serves the React app built into dist by `make web`.
package ui

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// Dist is the built app. dist/.gitkeep keeps the embed valid before the
// first frontend build; the handler then serves a page that says so.
//
//go:embed all:dist
var Dist embed.FS

const notBuilt = `<!doctype html><meta charset="utf-8"><title>Omnidelta</title>
<p>The web app is not built into this binary. Run <code>make web</code>, then build again.</p>`

// Handler serves files from fsys (the contents of dist) and answers every
// other path with index.html, so the app's own routes work on reload.
// Hashed bundles under static/ are cached for a year; a missing one is a 404.
func Handler(fsys fs.FS) http.Handler { return handler(fsys, nil) }

// Live serves the app as the public page: index.html says so on its html
// element, and the app then shows the page alone, from /live.json.
func Live(fsys fs.FS) http.Handler {
	return handler(fsys, func(index []byte) []byte {
		return bytes.Replace(index, []byte("<html"), []byte(`<html data-mode="live"`), 1)
	})
}

func handler(fsys fs.FS, page func([]byte) []byte) http.Handler {
	index, err := fs.ReadFile(fsys, "index.html")
	if err == nil && page != nil {
		index = page(index)
	}
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(notBuilt))
			return
		}
		p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if p != "" && p != "index.html" {
			if st, statErr := fs.Stat(fsys, p); statErr == nil && !st.IsDir() {
				if strings.HasPrefix(p, "static/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
			if strings.HasPrefix(p, "static/") {
				http.NotFound(w, r)
				return
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
}

// Built returns the embedded app, rooted at dist.
func Built() fs.FS {
	sub, err := fs.Sub(Dist, "dist")
	if err != nil {
		panic(err) // dist is embedded at build time; Sub only fails on a bad pattern
	}
	return sub
}
