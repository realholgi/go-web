package render

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/realholgi/go-web/basepath"
	"github.com/realholgi/go-web/pwa"
)

const chrome = `{{define "home_url"}}{{url "/"}}{{end}}
{{define "navigation"}}
<li><a class="nav-link" href="{{url "/items"}}">Items</a></li>
{{end}}
{{define "navbar_right"}}<li class="nav-item">{{companyName}}</li>{{end}}
{{define "app_styles"}}.custom { color: red; }{{end}}`

func testFS(page string) fstest.MapFS {
	return fstest.MapFS{
		"templates/chrome.html": &fstest.MapFile{Data: []byte(chrome)},
		"templates/page.html":   &fstest.MapFile{Data: []byte(page)},
	}
}

func testConfig(title string) Config {
	return Config{
		BasePath: basepath.New("/app", false),
		Funcs: template.FuncMap{
			"appTitle":        func() string { return title },
			"appVersion":      func() string { return "v1" },
			"brandColor":      func() string { return "#112233" },
			"brandColorHover": func() string { return "#223344" },
			"companyName":     func() string { return "Example GmbH" },
			"changelogTrigger": func() template.HTML {
				return template.HTML(`<button type="button" data-changelog-trigger="1">v1</button>`)
			},
			"changelogModal": func() template.HTML { return template.HTML("") },
		},
	}
}

func TestRendererDefaultsToRoot(t *testing.T) {
	renderer := New(testFS(`{{define "content"}}Hello{{end}}`), Config{})
	if got := renderer.BasePath(); got != "/" {
		t.Errorf("BasePath() = %q, want /", got)
	}
	if got := renderer.AppURL("/items"); got != "/items" {
		t.Errorf("AppURL(/items) = %q, want /items", got)
	}
}

func TestRenderUsesSharedBaseAndApplicationChrome(t *testing.T) {
	renderer := New(testFS(`{{define "title"}}Items{{end}}
{{define "content"}}<main>{{url "/items"}} {{appTitle}}</main>{{end}}`), testConfig("Example"))

	recorder := httptest.NewRecorder()
	renderer.Render(recorder, "page.html", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{
		`<title>Items</title>`,
		`<a class="navbar-brand p-0 d-flex align-items-center gap-2" href="/app">`,
		`<link href="/app/static/shared/bootstrap/bootstrap.min.css" rel="stylesheet">`,
		`alt="Example GmbH"`,
		`<a class="nav-link" href="/app/items">Items</a>`,
		`<li class="nav-item">Example GmbH</li>`,
		`.custom { color: red; }`,
		`<main>/app/items Example</main>`,
		`<script src="/app/static/shared/bootstrap/bootstrap.bundle.min.js">`,
		`<button type="button" data-changelog-trigger="1">v1</button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rendered page does not contain %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"KGW", "Isotherm", "clientName", `rel="manifest"`, `rel="apple-touch-icon"`, `rel="icon"`, `name="theme-color"`} {
		if strings.Contains(body, unwanted) {
			t.Errorf("rendered page must not contain %q", unwanted)
		}
	}
	if got := recorder.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
}

func TestRendererPWA(t *testing.T) {
	cfg := testConfig(`Reports & "Notes"`)
	cfg.BasePath = basepath.New("/b ü/", false)
	cfg.PWA = &pwa.Config{
		CompanyShortName: "Example",
		AppleTouchIcon:   "/static/apple.png?v=1&name=two",
		Favicon:          "/static/favicon.png",
	}
	cfg.Funcs["brandColor"] = func() template.CSS { return "#123456" }
	r := New(testFS(`{{define "content"}}Hello{{end}}`), cfg)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) { r.Render(w, "page.html", nil) })
	mux.Handle("GET "+pwa.ManifestPath, r.ManifestHandler())
	app := basepath.Mount(r.BasePath(), mux, nil, nil)

	for path, wants := range map[string][]string{
		"/b%20%C3%BC/": {
			`<title>Reports &amp; &#34;Notes&#34;</title>`,
			`<span>Reports &amp; &#34;Notes&#34;</span>`,
			`alt="Example GmbH"`,
			`<link rel="manifest" href="/b%20%C3%BC/manifest.webmanifest">`,
			`<meta name="theme-color" content="#123456">`,
			`<link rel="apple-touch-icon" sizes="180x180" href="/b%20%C3%BC/static/apple.png?v=1&amp;name=two">`,
			`<link rel="icon" href="/b%20%C3%BC/static/favicon.png">`,
		},
		"/b%20%C3%BC/manifest.webmanifest": {
			`"name":"Example Reports \u0026 \"Notes\""`,
			`"short_name":"Reports \u0026 \"Notes\""`,
			`"theme_color":"#123456"`,
		},
	} {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: got %d", path, w.Code)
		}
		for _, want := range wants {
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("GET %s: missing %q in %s", path, want, w.Body.String())
			}
		}
	}
}

func TestRendererProtectedManifest(t *testing.T) {
	cfg := testConfig("Example")
	cfg.PWA = &pwa.Config{ManifestUseCredentials: true}
	r := New(testFS(`{{define "content"}}Hello{{end}}`), cfg)
	w := httptest.NewRecorder()
	r.Render(w, "page.html", nil)
	want := `<link rel="manifest" href="/app/manifest.webmanifest" crossorigin="use-credentials">`
	if !strings.Contains(w.Body.String(), want) {
		t.Errorf("missing %q in %s", want, w.Body.String())
	}
}

func TestRendererDisabledManifest(t *testing.T) {
	r := New(testFS(``), Config{})
	w := httptest.NewRecorder()
	r.ManifestHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, pwa.ManifestPath, nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("disabled manifest returned %d, want 404", w.Code)
	}
}

func TestRenderUsesDefaultTitle(t *testing.T) {
	renderer := New(testFS(`{{define "content"}}{{end}}`), testConfig("Example"))

	recorder := httptest.NewRecorder()
	renderer.Render(recorder, "page.html", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if body := recorder.Body.String(); !strings.Contains(body, "<title>Example</title>") {
		t.Errorf("rendered page does not contain the default title:\n%s", body)
	}
}

func TestRenderUsesRequestFunctionsWithoutLeakingValues(t *testing.T) {
	config := testConfig("Example")
	config.RequestFuncs = func(w http.ResponseWriter) template.FuncMap {
		name := w.Header().Get("X-Client-Name")
		if name == "" {
			return nil
		}
		return template.FuncMap{"companyName": func() string { return name }}
	}
	renderer := New(testFS(`{{define "content"}}{{end}}`), config)

	for _, name := range []string{"", "Ada", "", "Berta"} {
		recorder := httptest.NewRecorder()
		recorder.Header().Set("X-Client-Name", name)
		renderer.Render(recorder, "page.html", nil)
		want := name
		if want == "" {
			want = "Example GmbH"
		}
		if body := recorder.Body.String(); recorder.Code != http.StatusOK || !strings.Contains(body, ">"+want+"</li>") {
			t.Fatalf("request name %q: status = %d, body = %q, want 200 with %q", name, recorder.Code, body, want)
		}
	}
}
