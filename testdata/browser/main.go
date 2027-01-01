// This fixture serves the browser check; see README.md.
package main

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing/fstest"

	"github.com/realholgi/go-web/basepath"
	"github.com/realholgi/go-web/pwa"
	"github.com/realholgi/go-web/render"
)

func main() {
	assets := os.DirFS(os.Args[1])
	chrome, err := fs.ReadFile(assets, "templates/chrome.html")
	if err != nil {
		panic(err)
	}
	chrome = []byte(strings.Replace(string(chrome), `{{define "navigation"}}{{end}}`, `{{define "navigation"}}
<li><a id="items-nav" class="nav-link" href="{{url "/items"}}">Items</a></li>
<li><a id="bytes-nav" class="nav-link" href="{{url "/bytes/%FFx%2Fleaf"}}">Bytes</a></li>
{{end}}`, 1))
	root := http.NewServeMux()
	for _, app := range []struct {
		mount string
		pwa   *pwa.Config
	}{
		{"/", &pwa.Config{Icon192: "static/icon-192.png", Icon512: "static/icon-512.png", MaskableIcon512: "static/icon-maskable-512.png", AppleTouchIcon: "static/apple-touch-icon.png", Favicon: "static/logo.png"}},
		{"/two", &pwa.Config{Icon192: "static/icon-192.png", Icon512: "static/icon-512.png", MaskableIcon512: "static/icon-maskable-512.png", AppleTouchIcon: "static/apple-touch-icon.png", Favicon: "static/logo.png"}},
		{"/plain", nil},
	} {
		mount := basepath.New(app.mount, true)
		mux := http.NewServeMux()
		r := render.New(fixtureFS{base: assets, chrome: chrome}, render.Config{
			BasePath: mount, PWA: app.pwa,
			Funcs: template.FuncMap{
				"appTitle":         func() string { return "Browser fixture" },
				"companyName":      func() string { return "go-web" },
				"brandColor":       func() string { return "#123456" },
				"brandColorHover":  func() string { return "#0d47a1" },
				"changelogTrigger": func() template.HTML { return "" },
				"changelogModal":   func() template.HTML { return "" },
			},
		})
		mux.Handle("GET "+pwa.ManifestPath, r.ManifestHandler())
		// Use exact hashes for these fixed fixture pages, not unsafe-inline.
		rec := httptest.NewRecorder()
		r.Render(rec, "home.html", nil)
		if rec.Code != http.StatusOK {
			panic(rec.Body.String())
		}
		html := rec.Body.String()
		csp := "default-src 'none'; script-src 'self'" + hashes(html, `(?s)<script>(.*?)</script>`) +
			"; style-src 'self'" + hashes(html, `(?s)<style>(.*?)</style>`) +
			"; style-src-attr 'unsafe-hashes'" + hashes(html, ` style="([^"]*)"`) +
			"; img-src 'self' data:; connect-src 'self'; manifest-src 'self'; frame-ancestors 'none'"
		page := func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Security-Policy", csp)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprint(w, html)
		}
		mux.HandleFunc("GET /{$}", page)
		mux.HandleFunc("GET /items", page)
		mux.HandleFunc("GET /items/", page)
		mux.HandleFunc("GET /bytes/", page)
		mux.Handle("GET /static/", http.StripPrefix("/static/", render.StaticHandler(assets)))
		mounted := basepath.Mount(app.mount, mux, nil, nil)
		root.Handle(mount.URL("/"), mounted)
		if app.mount != "/" {
			root.Handle(app.mount, mounted)
		}
	}
	backend := httptest.NewServer(root)
	defer backend.Close()
	upstream, _ := url.Parse(backend.URL)
	proxy := httptest.NewTLSServer(httputil.NewSingleHostReverseProxy(upstream))
	defer proxy.Close()
	pin := sha256.Sum256(proxy.Certificate().RawSubjectPublicKeyInfo)
	fmt.Println(backend.URL, proxy.URL, base64.StdEncoding.EncodeToString(pin[:]))
	_, _ = os.Stdin.Read(make([]byte, 1))
}

type fixtureFS struct {
	base   fs.FS
	chrome []byte
}

func (f fixtureFS) Open(name string) (fs.File, error) {
	if name == "templates/chrome.html" {
		return (fstest.MapFS{name: &fstest.MapFile{Data: f.chrome}}).Open(name)
	}
	return f.base.Open(name)
}

func hashes(source, pattern string) string {
	var result strings.Builder
	for _, match := range regexp.MustCompile(pattern).FindAllStringSubmatch(source, -1) {
		sum := sha256.Sum256([]byte(match[1]))
		fmt.Fprintf(&result, " 'sha256-%s'", base64.StdEncoding.EncodeToString(sum[:]))
	}
	return result.String()
}
