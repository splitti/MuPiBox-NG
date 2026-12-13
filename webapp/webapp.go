package webapp

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

// content is the same companion app that is published at app.mupibox.de.
// Keeping it embedded in every MuPiBox also gives Safari/iOS a same-origin
// fallback: an HTTPS page is not allowed to fetch the box's local HTTP API.
//
//go:embed index.html app.css app.js manifest.webmanifest sw.js icons oauth
var content embed.FS

func Handler() http.Handler {
	index, err := fs.ReadFile(content, "index.html")
	if err != nil {
		panic(err)
	}
	files := http.FileServer(http.FS(content))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		w.Header().Set("Cache-Control", "no-store")
		if path == "" || path == "index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(index)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/" + path
		files.ServeHTTP(w, r2)
	})
}

// Exists is deliberately tiny test support without exporting the embedded FS.
func Exists(name string) bool {
	_, err := fs.Stat(content, strings.TrimPrefix(name, "/"))
	return err == nil
}
