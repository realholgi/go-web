// Package sameorigin provides protection for state-changing HTTP routes.
package sameorigin

import (
	"net/http"
	"net/url"
	"strings"
)

// Require rejects cross-site requests using Origin or Referer checks.
func Require(next http.HandlerFunc) http.HandlerFunc {
	return require(next, RequestScheme)
}

// RequireBehindTrustedProxy is like Require but honors X-Forwarded-Proto for non-TLS requests.
// Use it only when the backend is reachable exclusively through a proxy that replaces that header.
func RequireBehindTrustedProxy(next http.HandlerFunc) http.HandlerFunc {
	return require(next, forwardedRequestScheme)
}

func require(next http.HandlerFunc, scheme func(*http.Request) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requestMatches(r, scheme(r)) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func requestMatches(r *http.Request, scheme string) bool {
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		return matchesRequestOrigin(origin, scheme, r.Host)
	}
	if referer := strings.TrimSpace(r.Header.Get("Referer")); referer != "" {
		return matchesRequestOrigin(referer, scheme, r.Host)
	}
	return false
}

func matchesRequestOrigin(raw, scheme, host string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !strings.EqualFold(u.Scheme, scheme) {
		return false
	}
	request := url.URL{Host: host}
	return strings.EqualFold(u.Hostname(), request.Hostname()) &&
		effectivePort(u.Port(), scheme) == effectivePort(request.Port(), scheme)
}

func effectivePort(port, scheme string) string {
	if port != "" {
		port = strings.TrimLeft(port, "0")
		if port == "" {
			return "0"
		}
		return port
	}
	if scheme == "https" {
		return "443"
	}
	return "80"
}

// RequestScheme returns the transport scheme without trusting forwarded headers.
func RequestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func forwardedRequestScheme(r *http.Request) string {
	if scheme := RequestScheme(r); scheme == "https" {
		return scheme
	}
	forwarded, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	scheme := strings.ToLower(strings.TrimSpace(forwarded))
	if scheme == "http" || scheme == "https" {
		return scheme
	}
	return "http"
}
