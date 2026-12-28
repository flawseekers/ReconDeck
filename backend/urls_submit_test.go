package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestParseURL(t *testing.T) {
	for input, want := range map[string]string{
		" https://Example.com ":           "https://example.com/",
		"HTTP://example.com:8080/A?b=C#d": "http://example.com:8080/A?b=C",
		"https://example.com/a%2Fb":       "https://example.com/a%2Fb",
		"http://192.0.2.1/x":              "http://192.0.2.1/x",
		"http://[2001:db8::1]:8080/x":     "http://[2001:db8::1]:8080/x",
	} {
		if got, err := parseURL(input); err != nil || got.String() != want {
			t.Errorf("parseURL(%q) = %v, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"", "example.com/page", "/page", "ftp://example.com/", "https://", "https:x", "https://a b/", "https://-a.com/", "https://example.com/\x00"} {
		if got, err := parseURL(input); err == nil {
			t.Errorf("parseURL(%q) = %v; want error", input, got)
		}
	}
}

func TestRandomSibling(t *testing.T) {
	for input, want := range map[string][2]string{
		"https://example.com/page?a=1": {"https://example.com/page", "?a=1"},
		"https://example.com/dir/":     {"https://example.com/dir/", ""},
		"https://example.com/a%2Fb":    {"https://example.com/a%2Fb", ""},
	} {
		u, err := url.Parse(input)
		if err != nil {
			t.Fatal(err)
		}
		got := randomSibling(u).String()
		if !strings.HasPrefix(got, want[0]) || !strings.HasSuffix(got, want[1]) || len(got) < len(input)+20 {
			t.Errorf("randomSibling(%q) = %q", input, got)
		}
		if u.String() != input || got == randomSibling(u).String() {
			t.Errorf("randomSibling(%q) changed its input or is not random", input)
		}
	}
}

func TestCompareURL(t *testing.T) {
	respond := func(status int, contentType, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(status)
			w.Write([]byte(body))
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", respond(200, "text/html", "catch-all")) // also for random paths
	mux.HandleFunc("/same", respond(200, "text/html", "catch-all"))
	mux.HandleFunc("/status", respond(403, "text/html", "catch-all"))
	mux.HandleFunc("/type", respond(200, "text/plain", "catch-all"))
	mux.HandleFunc("/body", respond(200, "text/html", "real page"))
	mux.Handle("/to-same", http.RedirectHandler("/", http.StatusFound))
	mux.Handle("/to-body", http.RedirectHandler("/body", http.StatusFound))
	mux.HandleFunc("/broken", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	server := httptest.NewServer(mux)
	defer server.Close()

	p := &prober{client: newProbeClient(), responseDir: t.TempDir()}
	for path, want := range map[string]bool{
		"/same": false, "/missing": false, "/to-same": false,
		"/status": true, "/type": true, "/body": true, "/to-body": true,
	} {
		u, _ := url.Parse(server.URL + path)
		_, raw, distinct, err := p.compareURL(t.Context(), u)
		if err != nil || distinct != want || !strings.HasPrefix(string(raw), "HTTP/1.1 ") {
			t.Errorf("compareURL(%s) = %v, %v; want %v", path, distinct, err, want)
		}
	}
	u, _ := url.Parse(server.URL + "/broken")
	if _, _, _, err := p.compareURL(t.Context(), u); err == nil {
		t.Error("compareURL of a failing URL succeeded")
	}
	if files, _ := os.ReadDir(p.responseDir); len(files) > 0 {
		t.Error("compareURL saved a response before the URL was accepted")
	}
}
