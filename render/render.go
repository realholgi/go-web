// Package render renders embedded HTML templates with application-relative URLs.
package render

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"sync"
	texttemplate "text/template"

	"github.com/realholgi/go-web/basepath"
	"github.com/realholgi/go-web/pwa"
)

//go:embed base.html
var baseFS embed.FS

// Config configures a Renderer. Funcs are available while templates are parsed.
// RequestFuncs may replace those functions for an individual response.
type Config struct {
	BasePath     basepath.Builder
	Funcs        template.FuncMap
	RequestFuncs func(http.ResponseWriter) template.FuncMap
	PWA          *pwa.Config
}

// Renderer reuses each valid page template across requests.
type Renderer struct {
	templateFS    fs.FS
	basePath      basepath.Builder
	funcs         template.FuncMap
	requestFuncs  func(http.ResponseWriter) template.FuncMap
	webApp        *pwa.App
	templateCache sync.Map // name -> *templateEntry
}

type templateEntry struct {
	load func() (*template.Template, error)
}

// New creates a renderer for application templates rooted at templates/chrome.html.
func New(templateFS fs.FS, cfg Config) *Renderer {
	mount := basepath.New(cfg.BasePath.BasePath, cfg.BasePath.RootTrailingSlash)
	var webApp *pwa.App
	if cfg.PWA != nil {
		webApp = pwa.New(*cfg.PWA, mount.BasePath,
			pwaBranding(cfg.Funcs, "appTitle"), pwaBranding(cfg.Funcs, "brandColor"))
	}
	return &Renderer{
		templateFS:   templateFS,
		basePath:     mount,
		funcs:        cloneFuncs(cfg.Funcs),
		requestFuncs: cfg.RequestFuncs,
		webApp:       webApp,
	}
}

// pwaBranding evaluates the same configured functions as the HTML templates,
// without HTML escaping or per-request overrides.
func pwaBranding(funcs template.FuncMap, name string) string {
	t := texttemplate.Must(texttemplate.New(name).Funcs(texttemplate.FuncMap(funcs)).Parse("{{" + name + "}}"))
	var value bytes.Buffer
	if err := t.Execute(&value, nil); err != nil {
		panic(err)
	}
	return value.String()
}

// ManifestHandler serves install metadata, or returns 404 if PWA is disabled.
// Register it for GET at pwa.ManifestPath on the application mux.
func (r *Renderer) ManifestHandler() http.Handler {
	if r.webApp == nil {
		return http.NotFoundHandler()
	}
	return r.webApp
}

// BasePath returns the normalized application mount path.
func (r *Renderer) BasePath() string {
	return r.basePath.BasePath
}

// AppURL returns an application-relative URL.
func (r *Renderer) AppURL(target string) string {
	return r.basePath.URL(target)
}

// Redirect redirects to an application-relative URL.
func (r *Renderer) Redirect(w http.ResponseWriter, req *http.Request, target string, code int) {
	r.basePath.Redirect(w, req, target, code)
}

// Render renders name using the shared base template, templates/chrome.html, and templates/name.
func (r *Renderer) Render(w http.ResponseWriter, name string, data any) {
	value, ok := r.templateCache.Load(name)
	if !ok {
		entry := &templateEntry{load: sync.OnceValues(func() (*template.Template, error) {
			funcs := cloneFuncs(r.funcs)
			funcs["url"] = r.AppURL
			funcs["webAppManifest"] = func() *pwa.App { return r.webApp }
			return parseTemplate(funcs, r.templateFS, name)
		})}
		value, _ = r.templateCache.LoadOrStore(name, entry)
	}
	entry := value.(*templateEntry)
	cached, err := entry.load()
	if err != nil {
		r.templateCache.CompareAndDelete(name, entry)
		serverError(w, err, "render parse "+name)
		return
	}

	if r.requestFuncs != nil {
		// Executing the cached template would prevent later requests from cloning it.
		clone, err := cached.Clone()
		if err != nil {
			serverError(w, err, "render clone "+name)
			return
		}
		cached = clone.Funcs(r.requestFuncs(w))
	}

	var buf bytes.Buffer
	if err := cached.ExecuteTemplate(&buf, "base", data); err != nil {
		// Contextual escaping runs lazily. Unlike a request's execution error,
		// a direct *template.Error means the parsed page itself cannot be used.
		if _, invalid := err.(*template.Error); invalid {
			r.templateCache.CompareAndDelete(name, entry)
		}
		serverError(w, err, "render template "+name)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = buf.WriteTo(w)
}

func parseTemplate(funcs template.FuncMap, templateFS fs.FS, name string) (*template.Template, error) {
	parsed, err := template.New("").Funcs(funcs).ParseFS(baseFS, "base.html")
	if err != nil {
		return nil, err
	}
	return parsed.ParseFS(templateFS, "templates/chrome.html", "templates/"+name)
}

func cloneFuncs(source template.FuncMap) template.FuncMap {
	clone := make(template.FuncMap, len(source))
	for name, function := range source {
		clone[name] = function
	}
	return clone
}

func serverError(w http.ResponseWriter, err error, operation string) {
	log.Printf("%s: %v", operation, err)
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}
