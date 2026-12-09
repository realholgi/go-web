# go-web

`go-web` provides default settings for HTTP servers and supports Windows
services. Its middleware logs requests and recovers from panics. It also
checks the origin of requests that change state and renders pages from
embedded shared HTML templates.

## Installation

```sh
go get github.com/realholgi/go-web
```

## Packages

| Package | Purpose |
| --- | --- |
| `httpserver` | Sets HTTP server timeouts, logs requests, recovers from panics, and supports the Windows service manager. |
| `sameorigin` | Rejects cross-origin browser requests that change state. |
| `basepath` | Builds URLs and mounts an application below a path prefix. |
| `render` | Renders application templates with the shared layout and serves shared static assets. |
| `pwa` | Builds an optional web app manifest for an online application. |

## Runnable example

The example serves an installable page. It checks the origin of requests to
the route that changes settings. It also logs requests and recovers from
panics.

Start the example. It listens only on `127.0.0.1:8080`.

```sh
go run ./example
```

In another terminal, check the page, the manifest, and the origin check:

```sh
curl -i http://127.0.0.1:8080/
# HTTP/1.1 200 OK
# ...
# ... <h1>go-web example is running</h1> ...

curl -i http://127.0.0.1:8080/manifest.webmanifest
# Content-Type: application/manifest+json

curl -i -X POST http://127.0.0.1:8080/settings
# HTTP/1.1 403 Forbidden

curl -i -X POST -H 'Origin: http://127.0.0.1:8080' \
  http://127.0.0.1:8080/settings
# HTTP/1.1 204 No Content
```

[`example/main.go`](example/main.go) shows how to set up the server.

`httpserver.NewServer` applies read-header, read, write, and idle timeouts.
`httpserver.Run` uses these timeouts. It runs the server directly on systems
other than Windows. On Windows, it detects the service manager. If it runs as
a service, it uses `go-web-example` as the service name.

The Windows service reports `Running` only after it binds to the listen
address. If the bind fails, the service reports a startup error.

When the Windows service stops, the server gives active HTTP requests up to
five seconds to finish. On Unix, `SIGINT` and `SIGTERM` start the same
shutdown. If time runs out, the server closes active HTTP connections and
reports a failure.

`httpserver.WithRequestLoggingAndRecovery` logs paths without query strings.
If an unexpected panic occurs, the middleware logs the type and stack. It
omits the panic value. If the response has not started, it returns 500.
Otherwise, it aborts the response.
An explicit `http.ErrAbortHandler` always aborts the response.

## Same-origin protection

If a browser can reach a `http.HandlerFunc` that changes state, wrap it:

```go
mux.HandleFunc("POST /settings", sameorigin.Require(updateSettings))
```

`sameorigin.Require` checks the `Origin` header. If `Origin` is absent, it
checks the `Referer` header. It returns 403 if neither check finds a match.
It compares the transport scheme, hostname, and effective port. It ignores
forwarded headers.

If you migrate to a proxy that terminates TLS, use
`sameorigin.RequireBehindTrustedProxy` only when both conditions apply:

- Clients cannot reach the backend directly.
- The proxy sets `X-Forwarded-Proto` itself. It does not forward the value
  from the client.

## Base paths

If you mount an app under a path, use `basepath.Builder` to build its
redirects and template URLs:

```go
app := http.NewServeMux()
app.HandleFunc("GET /{$}", home)

handler := basepath.Mount(
	"/app",
	app,
	basepath.TrailingSlashRedirect("/app"),
	http.NotFoundHandler(),
)
```

`Mount` strips `/app` before it passes the request to `app`. Pass the same
base path to the renderer. Its `url` function and `Redirect` method then
generate `/app/...` URLs.

Base paths are literal paths. Do not use route patterns. You can URL-escape
the path segments.

## Templates and static assets

`render.New` sets up the renderer. The renderer parses `render/base.html`,
`templates/chrome.html`, and the requested page template (`templates/<name>`).
It caches each page template after the first successful parse.

Define `home_url`, `navigation`, `navbar_right`, and `app_styles` in
`templates/chrome.html`.

```go
renderer := render.New(templateFS, render.Config{
	BasePath: basepath.New("/app", true),
	Funcs: template.FuncMap{
		"appTitle":         func() string { return "Example" },
		"companyName":      func() string { return "Example GmbH" },
		"brandColor":       func() string { return "#123456" },
		"brandColorHover":  func() string { return "#0d47a1" },
		"changelogTrigger": func() template.HTML { return "" },
		"changelogModal":   func() template.HTML { return "" },
	},
})

func home(w http.ResponseWriter, r *http.Request) {
	renderer.Render(w, "home.html", nil)
}
```

In `templates/home.html`, put the page body inside the `content` block:

```html
{{define "content"}}
<main>Hello from the example.</main>
{{end}}
```

Use `RequestFuncs` to supply template functions for one response. During
rendering, these functions replace ones with the same name. The renderer
does not change the cached template.

Use the renderer's `url` function to build a URL under `BasePath` from a
target relative to the app.

Pass only trusted HTML that your app controls as `template.HTML` values.

Serve static assets through the same application mux:

```go
app.Handle(
	"GET /static/",
	http.StripPrefix("/static/", render.StaticHandler(appFS)),
)
```

Include a `static` directory in `appFS`. The files that `appFS` serves must
implement `io.Seeker`. This includes files from `embed.FS` or `os.DirFS`.
If both the app and `render/static` have a file at the same path, the
handler serves the app's file.

## Optional PWA support

Set `render.Config.PWA` to enable PWA support. If `PWA: nil`, the renderer
omits PWA metadata. `ManifestHandler` returns 404.

```go
// cfg is the render.Config you pass to render.New.
cfg.PWA = &pwa.Config{
	CompanyShortName: "Example",
	Icon192:          "/static/icon-192.png",
	Icon512:          "/static/icon-512.png",
	MaskableIcon512:  "/static/icon-maskable-512.png",
	AppleTouchIcon:   "/static/apple-touch-icon.png",
}

// Register on the application mux, before calling basepath.Mount.
app.Handle("GET "+pwa.ManifestPath, renderer.ManifestHandler())
```

The manifest uses the `appTitle` and `brandColor` functions from the
renderer configuration. These functions must return stable values when you
create the renderer. `RequestFuncs` does not affect the manifest.

`CompanyShortName` adds a prefix to the manifest's `name`. It leaves
`short_name` and the visible brand unchanged. Set `Name` or `ShortName` to
override the corresponding value. The default `Lang` is `de`. The default
`BackgroundColor` is `#ffffff`. Set `Favicon` to add an icon for browser tabs.

Embed the app's PNGs and serve them with `render.StaticHandler`. Supply these
images:

- Regular icons at 192×192 and 512×512.
- A separate 512×512 maskable icon. Keep its artwork inside the safe zone.
- A 180×180 Apple touch icon.

Use paths relative to the app. Percent-encode reserved characters in filenames.

The install URL, scope, and ID use the normalized public mount path with a
trailing slash. At the origin root, they use `/`. Keep the mount path the
same to preserve the install identity. If you mount the PWA at `/app`, use
`basepath.New("/app", true)`. Redirect `/app` to `/app/` to keep links to
the app root in scope.

If apps share an origin, give each app a different mount path. The manifest
URLs do not include a hostname or scheme.

For local development, use loopback HTTP. If you use a reverse proxy, use
HTTPS on its public side. Set the renderer's base path to the public mount
path. Route manifest and static requests through the proxy.

The app remains responsible for its CSP and same-origin checks. If you
restrict `manifest-src` or `img-src`, allow the same-origin manifest and
icons. Keep the existing script policy.

PWA support does not add a service worker, offline storage, background sync,
or write retries. If the browser offers an install action, use it.
See [browser verification](testdata/browser/README.md) for the automated
Chromium checks.

## Dependencies

The Go module uses `golang.org/x/sys v0.50.0` for Windows service support.
The shared static assets include Bootstrap `5.3.9` and its bundled JavaScript.

## License

MIT
