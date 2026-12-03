package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed static
var staticFS embed.FS

func Handler() http.Handler {
	sub, _ := fs.Sub(staticFS, "static")
	fsHandler := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/energy":
			http.Redirect(w, r, "/energy/", http.StatusMovedPermanently)
			return
		case "/energy/ac":
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/energy/ac.html"
			fsHandler.ServeHTTP(w, r2)
			return
		}
		fsHandler.ServeHTTP(w, r)
	})
}
