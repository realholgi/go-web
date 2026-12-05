# go-web

`go-web` provides small HTTP server helpers: a standard server configuration,
request logging and panic recovery middleware, Windows service support,
same-origin protection for state-changing routes, and embedded shared HTML
template rendering.

## Installation

```sh
go get github.com/realholgi/go-web
```

## Packages

| Package | Purpose |
| --- | --- |
| `httpserver` | Configures HTTP server timeouts, logs requests, recovers panics, and integrates with the Windows service manager. |
| `sameorigin` | Rejects cross-origin state-changing browser requests. |
| `basepath` | Builds URLs and mounts an application below a path prefix. |
| `render` | Renders application templates with the shared layout and serves shared static assets. |

## Runnable example

The example assembles a `ServeMux`, protects its state-changing route, then adds
request logging and panic recovery. It listens only on `127.0.0.1:8080`:

```sh
go run ./example
```

In another terminal, verify the public route and the origin check:

```sh
curl -i http://127.0.0.1:8080/
# HTTP/1.1 200 OK
# ...
# go-web example is running

curl -i -X POST http://127.0.0.1:8080/settings
# HTTP/1.1 403 Forbidden

curl -i -X POST -H 'Origin: http://127.0.0.1:8080' \
  http://127.0.0.1:8080/settings
# HTTP/1.1 204 No Content
```

The full source is [`example/main.go`](example/main.go):

```go
mux := http.NewServeMux()
mux.HandleFunc("GET /{$}", home)
mux.HandleFunc("POST /settings", sameorigin.Require(updateSettings))

handler := httpserver.WithRequestLoggingAndRecovery(mux)
httpserver.Run("127.0.0.1:8080", handler, "go-web-example")
```

`httpserver.NewServer` applies read-header, read, write, and idle timeouts.
`httpserver.Run` uses that configuration and runs directly on non-Windows
platforms. On Windows, it detects the service manager and uses
`go-web-example` as the service name when applicable.
The Windows service reports `Running` only after it binds to the listen address.
If the bind fails, the service reports a startup error.
On Windows service stop, or on `SIGINT` or `SIGTERM` on Unix, the server allows
up to five seconds for active HTTP requests to finish. If the deadline expires,
it closes active HTTP connections and reports a failure.

`httpserver.WithRequestLoggingAndRecovery` logs paths without query strings.
For an unexpected panic it logs the type and stack, not the panic value. It
returns 500 if the response has not started; otherwise it aborts the response.
An explicit `http.ErrAbortHandler` always aborts the response.

## Same-origin protection

Wrap each state-changing `http.HandlerFunc` that is reachable from a browser:

```go
mux.HandleFunc("POST /settings", sameorigin.Require(updateSettings))
```

`sameorigin.Require` accepts a matching `Origin` header, or a matching
`Referer` header when `Origin` is absent; otherwise it returns 403. It compares
the transport scheme, hostname, and effective port, and ignores forwarded
headers. When migrating a TLS-terminating proxy deployment, use
`sameorigin.RequireBehindTrustedProxy` instead. Use it only if clients cannot
reach the backend directly and the proxy replaces `X-Forwarded-Proto` rather
than forwarding a client-supplied value.

## Base paths

Use `basepath.Builder` to keep redirects and template URLs correct when an
application is mounted below a path:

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

`Mount` strips `/app` before dispatching to `app`. Pass the same base path to
the renderer so its `url` function and `Redirect` method generate `/app/...`
URLs.
Base paths are literal paths, not route patterns; their segments may be
URL-escaped.

## Templates and static assets

`render.New` parses `render/base.html`, your `templates/chrome.html`, and a
requested page template (`templates/<name>`). The page templates are cached
after their first successful parse. `templates/chrome.html` must define
`home_url`, `navigation`, `navbar_right`, and `app_styles`.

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

`RequestFuncs` can provide response-specific template functions. They replace
functions of the same name while rendering without mutating the cached template.
The renderer supplies `url`, which turns an application-relative target into a
URL below `BasePath`.

The `template.HTML` values shown above must contain only trusted, application-controlled HTML.

Serve static assets through the same application mux:

```go
app.Handle(
	"GET /static/",
	http.StripPrefix("/static/", render.StaticHandler(appFS)),
)
```

`appFS` must contain a `static` directory, and the files it serves must
implement `io.Seeker` (as they do with `embed.FS` or `os.DirFS`). Application
files take precedence over the shared assets embedded below `render/static`.

## Dependencies

The Go module uses `golang.org/x/sys v0.50.0` for Windows service support.
Shared static assets vendor Bootstrap `5.3.9`, including its bundled JavaScript.

## License

MIT
