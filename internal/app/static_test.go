package app

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// @feature docs/feature/install-offline/architecture.md
func TestStaticPWACacheHeaders(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"index.html":            "<!doctype html>",
		"sw.js":                 "self.addEventListener('fetch',()=>{})",
		"manifest.webmanifest":  `{"name":"Voices"}`,
		"theme.js":              "void 0",
		"assets/index-abc12.js": "void 0",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{Config: Config{WebDir: dir}}
	for _, tc := range []struct {
		path, cache, contentType string
		status                   int
	}{
		{"/", "no-cache", "text/html; charset=utf-8", 200},
		{"/recordings/42", "no-cache", "text/html; charset=utf-8", 200},
		{"/sw.js", "no-cache", "text/javascript; charset=utf-8", 200},
		{"/manifest.webmanifest", "no-cache", "application/manifest+json", 200},
		{"/assets/index-abc12.js", "public, max-age=31536000, immutable", "text/javascript; charset=utf-8", 200},
		{"/assets/missing.js", "no-cache", "text/html; charset=utf-8", 200},
		{"/theme.js", "", "text/javascript; charset=utf-8", 200},
	} {
		t.Run(tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			a.static(w, httptest.NewRequest("GET", tc.path, nil))
			if w.Code != tc.status {
				t.Fatalf("status=%d want %d", w.Code, tc.status)
			}
			if got := w.Header().Get("Cache-Control"); got != tc.cache {
				t.Fatalf("Cache-Control=%q want %q", got, tc.cache)
			}
			if got := w.Header().Get("Content-Type"); got != tc.contentType {
				t.Fatalf("Content-Type=%q want %q", got, tc.contentType)
			}
		})
	}
}

// @feature docs/feature/install-offline/architecture.md
func TestStaticPWAUnderBasePath(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"index.html", "sw.js", "manifest.webmanifest"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{Config: Config{WebDir: dir, PublicBaseURL: "https://voices.example/voices"}}
	h := a.Handler()
	for path, contentType := range map[string]string{
		"/voices/sw.js":                "text/javascript; charset=utf-8",
		"/voices/manifest.webmanifest": "application/manifest+json",
		"/voices/":                     "text/html; charset=utf-8",
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("Content-Type") != contentType {
			t.Fatalf("%s: status=%d headers=%v", path, w.Code, w.Header())
		}
		if csp := w.Header().Get("Content-Security-Policy"); csp == "" {
			t.Fatalf("%s: missing CSP", path)
		}
	}
}
