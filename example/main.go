package main

import (
	"embed"
	"html/template"
	"net/http"

	"github.com/realholgi/go-web/httpserver"
	"github.com/realholgi/go-web/pwa"
	"github.com/realholgi/go-web/render"
	"github.com/realholgi/go-web/sameorigin"
)

//go:embed templates static
var assets embed.FS

func main() {
	renderer := render.New(assets, render.Config{
		Funcs: template.FuncMap{
			"appTitle":         func() string { return "go-web example" },
			"companyName":      func() string { return "go-web" },
			"brandColor":       func() string { return "#123456" },
			"brandColorHover":  func() string { return "#0d47a1" },
			"changelogTrigger": func() template.HTML { return "" },
			"changelogModal":   func() template.HTML { return "" },
		},
		PWA: &pwa.Config{
			Icon192:         "/static/icon-192.png",
			Icon512:         "/static/icon-512.png",
			MaskableIcon512: "/static/icon-maskable-512.png",
			AppleTouchIcon:  "/static/apple-touch-icon.png",
			Favicon:         "/static/logo.png",
		},
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		renderer.Render(w, "home.html", nil)
	})
	mux.Handle("GET "+pwa.ManifestPath, renderer.ManifestHandler())
	mux.Handle("GET /static/", http.StripPrefix("/static/", render.StaticHandler(assets)))
	mux.HandleFunc("POST /settings", sameorigin.Require(updateSettings))

	handler := httpserver.WithRequestLoggingAndRecovery(mux)
	httpserver.Run("127.0.0.1:8080", handler, "go-web-example")
}

func updateSettings(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}
