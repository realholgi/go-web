package pwa

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestManifestMounts(t *testing.T) {
	for _, tc := range []struct{ base, root string }{
		{"", "/"}, {"/", "/"},
		{"/orders", "/orders/"}, {"orders/", "/orders/"},
		{"//tools/./orders//", "/tools/orders/"}, {"/tools/orders-old", "/tools/orders-old/"},
		{"/x?/Größe/#", "/x%3F/Gr%C3%B6%C3%9Fe/%23/"},
	} {
		t.Run(tc.base, func(t *testing.T) {
			a := New(Config{}, tc.base, "Orders", "#002244")
			if got := a.ManifestURL; got != tc.root+"manifest.webmanifest" {
				t.Errorf("manifest URL = %q", got)
			}
			var m map[string]string
			readManifest(t, a, &m)
			want := map[string]string{
				"id": tc.root, "start_url": tc.root, "scope": tc.root,
				"name": "Orders", "short_name": "Orders", "lang": "de",
				"display": "standalone", "theme_color": "#002244", "background_color": "#ffffff",
			}
			if !reflect.DeepEqual(m, want) {
				t.Errorf("manifest = %#v, want %#v", m, want)
			}
		})
	}
}

func TestManifestOverridesAndIcons(t *testing.T) {
	const name = `Field "Notes" & <Co>`
	a := New(Config{
		Name: name, CompanyShortName: "Ignored", ShortName: "fieldNOTES",
		Lang: "en-GB", BackgroundColor: "#010203",
		Icon192: "static/icon%20192.png?v=1&v=2", Icon512: "/static/icon.png",
		MaskableIcon512: "/static/masked.png", AppleTouchIcon: "/static/apple.png",
	}, "/reports", "Reports", "#112233")
	var m struct {
		Name            string
		ShortName       string `json:"short_name"`
		Lang            string
		BackgroundColor string `json:"background_color"`
		Icons           []icon
	}
	readManifest(t, a, &m)
	if m.Name != name || m.ShortName != "fieldNOTES" || m.Lang != "en-GB" || m.BackgroundColor != "#010203" {
		t.Errorf("manifest overrides = %#v", m)
	}
	want := []icon{
		{"/reports/static/icon%20192.png?v=1&v=2", "192x192", "image/png", "any"},
		{"/reports/static/icon.png", "512x512", "image/png", "any"},
		{"/reports/static/masked.png", "512x512", "image/png", "maskable"},
	}
	if !reflect.DeepEqual(m.Icons, want) {
		t.Errorf("manifest icons = %#v, want %#v", m.Icons, want)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest(http.MethodHead, a.ManifestURL, nil))
	if w.Code != http.StatusOK || w.Body.Len() != 0 || w.Header().Get("Content-Type") != "application/manifest+json" {
		t.Fatalf("HEAD: code %d, headers %v, body %s", w.Code, w.Header(), w.Body)
	}
}

func readManifest(t *testing.T, a *App, dst any) {
	t.Helper()
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://public.example"+a.ManifestURL, nil))
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/manifest+json" {
		t.Fatalf("GET: code %d, headers %v", w.Code, w.Header())
	}
	if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
		t.Fatalf("invalid manifest %s: %v", w.Body, err)
	}
}
