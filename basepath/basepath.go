// Package basepath builds application URLs and mounts applications below a URL path.
package basepath

import (
	"net/http"
	"net/url"
	"path"
	"strings"
)

// Builder builds URLs for an application mounted below BasePath.
type Builder struct {
	BasePath          string
	RootTrailingSlash bool
}

// New returns a Builder with a normalized, URL-escaped base path.
func New(raw string, rootTrailingSlash bool) Builder {
	return Builder{BasePath: mountPath(raw), RootTrailingSlash: rootTrailingSlash}
}

// Normalize returns a clean, absolute base path.
func Normalize(raw string) string {
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	return path.Clean(raw)
}

// mountPath canonicalizes literal segments before they become mux patterns.
func mountPath(raw string) string {
	segments := strings.Split(raw, "/")
	n := 0
	for _, segment := range segments {
		if decoded, err := url.PathUnescape(segment); err == nil {
			segment = decoded
		}
		switch segment {
		case "", ".":
		case "..":
			if n > 0 {
				n--
			}
		default:
			segments[n] = url.PathEscape(segment)
			n++
		}
	}
	return "/" + strings.Join(segments[:n], "/")
}

// URL prefixes an application-relative target while preserving its query and fragment.
func (b Builder) URL(target string) string {
	var suffix string
	if i := strings.IndexAny(target, "?#"); i >= 0 {
		target, suffix = target[:i], target[i:]
	}
	clean, encodedDirectory := cleanTarget(target)
	base := b.BasePath
	if base == "/" {
		base = ""
	}
	if clean == "/" {
		if base != "" && !b.RootTrailingSlash && !encodedDirectory {
			clean = ""
		}
	} else if encodedDirectory || strings.HasSuffix(target, "/") {
		clean += "/"
	}
	return base + clean + suffix
}

var escapePathSeparators = strings.NewReplacer("\\", "%5C", "\t", "%09", "\r", "%0D", "\n", "%0A")

func cleanTarget(target string) (path string, encodedDirectory bool) {
	if strings.ContainsAny(target, "\\\t\r\n") {
		target = escapePathSeparators.Replace(target)
	}
	if strings.Contains(target, "%2e") || strings.Contains(target, "%2E") {
		segments := strings.Split(target, "/")
		for i, segment := range segments {
			if len(segment) < 3 || len(segment) > 6 {
				continue
			}
			// Browsers also treat percent-encoded dots as path navigation.
			if decoded, _ := url.PathUnescape(segment); decoded == "." || decoded == ".." {
				segments[i] = decoded
				// A terminal encoded dot segment also implies a trailing slash.
				encodedDirectory = i == len(segments)-1
			}
		}
		target = strings.Join(segments, "/")
	}
	return Normalize(target), encodedDirectory
}

// Redirect redirects to an application-relative target.
func (b Builder) Redirect(w http.ResponseWriter, _ *http.Request, target string, code int) {
	// The path is already clean; http.Redirect can also clean a fragment.
	w.Header().Set("Location", escapeNonASCII(b.URL(target)))
	w.WriteHeader(code)
}

func escapeNonASCII(location string) string {
	i := strings.IndexFunc(location, func(r rune) bool { return r >= 0x80 })
	if i < 0 {
		return location
	}

	const hex = "0123456789ABCDEF"
	var escaped strings.Builder
	escaped.Grow(len(location) + 2)
	escaped.WriteString(location[:i])
	for ; i < len(location); i++ {
		c := location[i]
		if c < 0x80 {
			escaped.WriteByte(c)
		} else {
			escaped.WriteByte('%')
			escaped.WriteByte(hex[c>>4])
			escaped.WriteByte(hex[c&15])
		}
	}
	return escaped.String()
}

// TrailingSlashRedirect redirects a bare base path to its trailing-slash form
// while retaining the original query string.
func TrailingSlashRedirect(basePath string) http.Handler {
	return slashRedirect(New(basePath, true).URL("/"), http.StatusFound)
}

func slashRedirect(target string, status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		location := target
		if r.URL.ForceQuery || r.URL.RawQuery != "" {
			location += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, location, status)
	}
}

// Mount serves app below a literal base path, whose segments may be URL-escaped.
// bare handles GET and HEAD without a trailing slash. Other methods (or all
// methods if bare is nil) are redirected to the slash form. An optional
// fallback handles paths outside the mount.
func Mount(basePath string, app, bare, fallback http.Handler) http.Handler {
	basePath = mountPath(basePath)
	if basePath == "/" {
		return app
	}

	mux := http.NewServeMux()
	mux.Handle(basePath+"/", stripMount(basePath, app))
	mux.Handle(basePath, slashRedirect(basePath+"/", http.StatusTemporaryRedirect))
	if bare != nil {
		mux.Handle("GET "+basePath, bare)
	}
	if fallback != nil {
		mux.Handle("/", fallback)
	}
	return mux
}

func stripMount(basePath string, app http.Handler) http.HandlerFunc {
	prefix, _ := url.PathUnescape(basePath)
	segments := strings.Count(basePath, "/")
	return func(w http.ResponseWriter, r *http.Request) {
		req, u := *r, *r.URL
		if u.RawPath != "" {
			// A matched segment can have more than one escaped spelling.
			raw := u.EscapedPath()
			for range segments {
				raw = raw[strings.IndexByte(raw[1:], '/')+1:]
			}
			u.RawPath = raw
		}
		u.Path = strings.TrimPrefix(u.Path, prefix)
		req.URL = &u
		app.ServeHTTP(w, &req)
	}
}
