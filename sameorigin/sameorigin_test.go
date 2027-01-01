package sameorigin

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequire(t *testing.T) {
	tests := []struct {
		name   string
		proxy  bool
		setup  func(*http.Request)
		status int
	}{
		{
			name:   "allows matching origin",
			setup:  func(r *http.Request) { r.Header.Set("Origin", "http://example.test") },
			status: http.StatusNoContent,
		},
		{
			name:   "allows matching referer",
			setup:  func(r *http.Request) { r.Header.Set("Referer", "http://example.test/form") },
			status: http.StatusNoContent,
		},
		{
			name:  "allows forwarded HTTPS behind trusted proxy",
			proxy: true,
			setup: func(r *http.Request) {
				r.Header.Set("X-Forwarded-Proto", "https")
				r.Header.Set("Origin", "https://example.test")
			},
			status: http.StatusNoContent,
		},
		{
			name: "rejects forwarded HTTPS on direct HTTP",
			setup: func(r *http.Request) {
				r.Header.Set("X-Forwarded-Proto", "https")
				r.Header.Set("Origin", "https://example.test")
			},
			status: http.StatusForbidden,
		},
		{
			name: "accepts matching transport origin despite forwarded header",
			setup: func(r *http.Request) {
				r.Header.Set("X-Forwarded-Proto", "https")
				r.Header.Set("Origin", "http://example.test")
			},
			status: http.StatusNoContent,
		},
		{
			name:  "uses actual TLS behind trusted proxy",
			proxy: true,
			setup: func(r *http.Request) {
				r.TLS = &tls.ConnectionState{}
				r.Header.Set("X-Forwarded-Proto", "http")
				r.Header.Set("Origin", "https://example.test")
			},
			status: http.StatusNoContent,
		},
		{
			name:   "rejects foreign origin",
			setup:  func(r *http.Request) { r.Header.Set("Origin", "http://evil.test") },
			status: http.StatusForbidden,
		},
		{
			name:   "rejects scheme mismatch",
			setup:  func(r *http.Request) { r.Header.Set("Origin", "https://example.test") },
			status: http.StatusForbidden,
		},
		{
			name:   "rejects origin path",
			setup:  func(r *http.Request) { r.Header.Set("Origin", "http://example.test/other") },
			status: http.StatusForbidden,
		},
		{
			name:   "rejects origin query",
			setup:  func(r *http.Request) { r.Header.Set("Origin", "http://example.test?x=1") },
			status: http.StatusForbidden,
		},
		{
			name:   "rejects origin fragment",
			setup:  func(r *http.Request) { r.Header.Set("Origin", "http://example.test#x") },
			status: http.StatusForbidden,
		},
		{
			name:   "rejects credentials",
			setup:  func(r *http.Request) { r.Header.Set("Origin", "http://user@example.test") },
			status: http.StatusForbidden,
		},
		{
			name: "rejects duplicate origin",
			setup: func(r *http.Request) {
				r.Header.Add("Origin", "http://example.test")
				r.Header.Add("Origin", "http://evil.test")
			},
			status: http.StatusForbidden,
		},
		{
			name: "rejects duplicate referer",
			setup: func(r *http.Request) {
				r.Header.Add("Referer", "http://example.test/form")
				r.Header.Add("Referer", "http://evil.test/form")
			},
			status: http.StatusForbidden,
		},
		{
			name:   "rejects missing headers",
			setup:  func(*http.Request) {},
			status: http.StatusForbidden,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://example.test/resource", nil)
			req.Host = "example.test"
			test.setup(req)
			recorder := httptest.NewRecorder()

			wrap := Require
			if test.proxy {
				wrap = RequireBehindTrustedProxy
			}
			wrap(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})(recorder, req)

			if recorder.Code != test.status {
				t.Fatalf("status = %d, want %d", recorder.Code, test.status)
			}
		})
	}
}

func TestRequireComparesEffectivePorts(t *testing.T) {
	for _, test := range []struct {
		host, source, header string
		tls                  bool
		want                 int
	}{
		{"example.test:80", "http://example.test", "Origin", false, http.StatusNoContent},
		{"example.test:080", "http://example.test", "Origin", false, http.StatusNoContent},
		{"example.test", "http://example.test:80/form", "Referer", false, http.StatusNoContent},
		{"example.test:443", "https://example.test", "Origin", true, http.StatusNoContent},
		{"[::1]:80", "http://[::1]", "Origin", false, http.StatusNoContent},
		{"example.test:8080", "http://example.test:8080", "Origin", false, http.StatusNoContent},
		{"example.test:8080", "http://example.test", "Origin", false, http.StatusForbidden},
		{"example.test", "http://example.test:8080", "Origin", false, http.StatusForbidden},
		{"example.test", "http://example.test:0", "Origin", false, http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Host = test.host
		req.Header.Set(test.header, test.source)
		if test.tls {
			req.TLS = &tls.ConnectionState{}
		}
		recorder := httptest.NewRecorder()
		Require(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})(recorder, req)
		if got := recorder.Code; got != test.want {
			t.Errorf("host %q, %s %q: status = %d, want %d", test.host, test.header, test.source, got, test.want)
		}
	}
}
