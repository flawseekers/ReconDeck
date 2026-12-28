package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSONErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/items/{id}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, r.PathValue("id"))
	})
	for _, tt := range []struct {
		route, body, allow string
		status             int
	}{
		{"GET /api/items/7", `"7"`, "", 200},
		{"GET /api/unknown", `{"error":"not found"}`, "", 404},
		{"POST /api/items/7", `{"error":"method not allowed"}`, "GET, HEAD", 405},
	} {
		method, path, _ := strings.Cut(tt.route, " ")
		w := httptest.NewRecorder()
		jsonErrors(mux).ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != tt.status || strings.TrimSpace(w.Body.String()) != tt.body || w.Header().Get("Allow") != tt.allow ||
			w.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s = %d %s %v", tt.route, w.Code, w.Body, w.Header())
		}
	}
}

func TestServePages(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"index.html": "app", "assets/a.js": "script", "../secret": "secret"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]string{
		"/": "200 app", "/targets": "200 app", "/urls/": "200 app", "/a/b": "200 app",
		"/assets/a.js": "200 script", "/assets/old.js": "404 404 page not found",
		"/../secret": "400 invalid URL path",
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/", nil)
		r.URL.Path = path
		servePages(dir).ServeHTTP(w, r)
		if got := fmt.Sprintf("%d %s", w.Code, strings.TrimSpace(w.Body.String())); got != want {
			t.Errorf("GET %s = %q; want %q", path, got, want)
		}
	}
}
