package basepath

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	for input, want := range map[string]string{
		"": "/", ".": "/", "/": "/", "app": "/app", "/app/": "/app", "/app//v1": "/app/v1", "../app": "/app",
	} {
		if got := Normalize(input); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestBuilderURL(t *testing.T) {
	for _, test := range []struct {
		builder Builder
		target  string
		want    string
	}{
		{New("/app/", false), "/", "/app"},
		{New("/app/", true), "/", "/app/"},
		{New("/app/", true), "items", "/app/items"},
		{New("/app/", true), "/items", "/app/items"},
		{New("/app", false), "/?x=1", "/app?x=1"},
		{New("/app", false), "/a//items/?next=/a/../b#x/y", "/app/a/items/?next=/a/../b#x/y"},
		{New("/app", false), "/items#x/../y", "/app/items#x/../y"},
		{New("/app", false), "../items/", "/app/items/"},
		{New("/", false), "/items/?", "/items/?"},
		{New("/app", false), "/%2e%2e/admin", "/app/admin"},
		{New("/app", false), "/.%2e/admin", "/app/admin"},
		{New("/app", false), "/%2E./admin", "/app/admin"},
		{New("/app", false), "/items/%2e", "/app/items/"},
		{New("/app", false), "/items/detail/.%2E?x=1#notes", "/app/items/?x=1#notes"},
		{New("/app", false), "/items/%2e%2e", "/app/"},
		{New("/", false), "/%2e", "/"},
		{New("/app", false), "/items/%252e", "/app/items/%252e"},
	} {
		if got := test.builder.URL(test.target); got != test.want {
			t.Errorf("URL(%q) = %q, want %q", test.target, got, test.want)
		}
		recorder := httptest.NewRecorder()
		test.builder.Redirect(recorder, httptest.NewRequest(http.MethodGet, "/old", nil), test.target, http.StatusSeeOther)
		if got := recorder.Header().Get("Location"); recorder.Code != http.StatusSeeOther || got != test.want {
			t.Errorf("Redirect(%q) = (%d, %q), want (303, %q)", test.target, recorder.Code, got, test.want)
		}
	}
}

func TestRedirectEscapesNonASCIIWithoutCleaningSuffix(t *testing.T) {
	recorder := httptest.NewRecorder()
	New("/app", false).Redirect(recorder, httptest.NewRequest(http.MethodGet, "/", nil),
		"/café/?next=/a/../b&name=Müller%20#größer/../z", http.StatusSeeOther)
	want := "/app/caf%C3%A9/?next=/a/../b&name=M%C3%BCller%20#gr%C3%B6%C3%9Fer/../z"
	if got := recorder.Header().Get("Location"); recorder.Code != http.StatusSeeOther || got != want {
		t.Fatalf("redirect = (%d, %q), want (303, %q)", recorder.Code, got, want)
	}
}

func TestTrailingSlashRedirectAtRoot(t *testing.T) {
	for _, query := range []string{"", "?", "?x=1"} {
		recorder := httptest.NewRecorder()
		TrailingSlashRedirect("/").ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/old"+query, nil))
		if got, want := recorder.Header().Get("Location"), "/"+query; recorder.Code != http.StatusFound || got != want {
			t.Errorf("root redirect = (%d, %q), want (302, %q)", recorder.Code, got, want)
		}
	}
}

func TestMountRoutesMountedBareAndFallbackPaths(t *testing.T) {
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("app:" + r.URL.Path))
	})
	bare := TrailingSlashRedirect("/app")
	fallback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fallback:" + r.URL.Path))
	})
	handler := Mount("/app", app, bare, fallback)

	for requestPath, want := range map[string]struct {
		code int
		body string
	}{
		"/app/items": {http.StatusOK, "app:/items"},
		"/outside":   {http.StatusOK, "fallback:/outside"},
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, requestPath, nil))
		if recorder.Code != want.code || recorder.Body.String() != want.body {
			t.Errorf("GET %s = (%d, %q), want (%d, %q)", requestPath, recorder.Code, recorder.Body.String(), want.code, want.body)
		}
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/app?x=1", nil))
	if recorder.Code != http.StatusFound || recorder.Header().Get("Location") != "/app/?x=1" {
		t.Fatalf("bare redirect = (%d, %q)", recorder.Code, recorder.Header().Get("Location"))
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/app", nil))
	if got := recorder.Header().Get("Location"); got != "/app/" {
		t.Fatalf("second bare redirect location = %q, want /app/", got)
	}
}

func TestMountUsesLiteralSegments(t *testing.T) {
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.URL.Path + " " + r.URL.EscapedPath()))
	})
	for _, test := range []struct {
		base, generated, alternate string
	}{
		{"/my app/{team}", "/my%20app/%7Bteam%7D", "/%6dy%20app/%7bteam%7d"},
		{"/my%20app/%7Bteam%7D", "/my%20app/%7Bteam%7D", "/my%20app/%7bteam%7d"},
		{"/a%2fb", "/a%2Fb", "/a%2fb"},
	} {
		mounted := Mount(test.base, app, TrailingSlashRedirect(test.base), nil)
		builder := New(test.base, false)
		target := builder.URL("/items%2Fdetail")
		if want := test.generated + "/items%2Fdetail"; target != want {
			t.Errorf("URL below %q = %q, want %q", test.base, target, want)
		}
		for _, path := range []string{target, test.alternate + "/items%2Fdetail"} {
			recorder := httptest.NewRecorder()
			mounted.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
			if got := recorder.Body.String(); recorder.Code != http.StatusOK || got != "/items/detail /items%2Fdetail" {
				t.Errorf("GET %s = (%d, %q), want (200, /items/detail /items%%2Fdetail)", path, recorder.Code, got)
			}
		}
		recorder := httptest.NewRecorder()
		mounted.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, test.alternate+"?x=1", nil))
		if got, want := recorder.Header().Get("Location"), test.generated+"/?x=1"; recorder.Code != http.StatusFound || got != want {
			t.Errorf("bare redirect for %q = (%d, %q), want (302, %q)", test.base, recorder.Code, got, want)
		}
	}

	handler := Mount("/{team}", app, nil, nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/sales/items", nil))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("literal mount matched a different path: status = %d, want 404", recorder.Code)
	}
}

func TestMountDefaultRedirectPreservesEscapedPathAndPost(t *testing.T) {
	handler := Mount("/a%2Fb", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, r.Method+" "+r.URL.RequestURI()+" "+string(payload))
	}), nil, nil)
	server := httptest.NewServer(handler)
	defer server.Close()

	resp, err := server.Client().Post(server.URL+"/a%2fb?next=x%2Fy", "text/plain", strings.NewReader("payload"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := resp.Request.URL.EscapedPath(), "/a%2Fb/"; got != want {
		t.Errorf("redirected path = %q, want %q", got, want)
	}
	if got, want := string(body), "POST /?next=x%2Fy payload"; resp.StatusCode != http.StatusOK || got != want {
		t.Errorf("redirected request = (%d, %q), want (200, %q)", resp.StatusCode, got, want)
	}
}
