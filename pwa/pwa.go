// Package pwa provides a manifest for installable, online web applications.
package pwa

import (
	"encoding/json"
	"net/http"

	"github.com/realholgi/go-web/basepath"
)

// ManifestPath is the route to register on the application mux, before mounting.
const ManifestPath = "/manifest.webmanifest"

// Config configures install metadata. Icon paths are relative to the application
// root and may start with a slash. Supply PNGs at the indicated dimensions.
type Config struct {
	Name                   string // Defaults to AppTitle, prefixed with CompanyShortName if set.
	CompanyShortName       string
	ShortName              string // Defaults to AppTitle without the company prefix.
	Lang                   string // Defaults to de.
	BackgroundColor        string // Defaults to white.
	Icon192                string
	Icon512                string
	MaskableIcon512        string
	AppleTouchIcon         string // 180×180 PNG.
	Favicon                string // Optional browser tab icon.
	ManifestUseCredentials bool   // Include credentials when fetching a protected manifest.
}

// App provides the manifest response and metadata for the HTML head.
type App struct {
	ManifestURL            string
	ManifestUseCredentials bool
	ThemeColor             string
	AppleTouchIcon         string
	Favicon                string
	manifest               []byte
}

type icon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose"`
}

// New builds stable metadata from the application's public mount and branding.
func New(cfg Config, mount, appTitle, brandColor string) *App {
	urls := basepath.New(mount, true)
	root := urls.URL("/")
	name := cfg.Name
	if name == "" {
		name = appTitle
		if cfg.CompanyShortName != "" {
			name = cfg.CompanyShortName + " " + name
		}
	}
	var icons []icon
	for _, entry := range [...]struct{ path, size, purpose string }{
		{cfg.Icon192, "192x192", "any"},
		{cfg.Icon512, "512x512", "any"},
		{cfg.MaskableIcon512, "512x512", "maskable"},
	} {
		if entry.path != "" {
			icons = append(icons, icon{urls.URL(entry.path), entry.size, "image/png", entry.purpose})
		}
	}
	manifest, _ := json.Marshal(struct {
		ID              string `json:"id"`
		StartURL        string `json:"start_url"`
		Scope           string `json:"scope"`
		Name            string `json:"name"`
		ShortName       string `json:"short_name"`
		Lang            string `json:"lang"`
		Display         string `json:"display"`
		ThemeColor      string `json:"theme_color"`
		BackgroundColor string `json:"background_color"`
		Icons           []icon `json:"icons,omitempty"`
	}{
		ID: root, StartURL: root, Scope: root,
		Name: name, ShortName: orDefault(cfg.ShortName, appTitle),
		Lang: orDefault(cfg.Lang, "de"), Display: "standalone", ThemeColor: brandColor,
		BackgroundColor: orDefault(cfg.BackgroundColor, "#ffffff"), Icons: icons,
	})
	app := &App{
		ManifestURL: urls.URL(ManifestPath), ManifestUseCredentials: cfg.ManifestUseCredentials,
		ThemeColor: brandColor, manifest: manifest,
	}
	if cfg.AppleTouchIcon != "" {
		app.AppleTouchIcon = urls.URL(cfg.AppleTouchIcon)
	}
	if cfg.Favicon != "" {
		app.Favicon = urls.URL(cfg.Favicon)
	}
	return app
}

func orDefault(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

// ServeHTTP serves the manifest. Register it for GET (which also matches HEAD).
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/manifest+json")
	if r.Method != http.MethodHead {
		_, _ = w.Write(a.manifest)
	}
}
