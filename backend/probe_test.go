package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
	wappalyzer "github.com/projectdiscovery/wappalyzergo"
)

func TestLookup(t *testing.T) {
	zone := map[uint16][]string{
		dns.TypeA: {
			"www.example.com. 60 IN CNAME edge.example.net.",
			"edge.example.net. 60 IN A 192.0.2.1",
			"edge.example.net. 60 IN A 192.0.2.2",
		},
		dns.TypeCNAME: {"www.example.com. 60 IN CNAME edge.example.net."},
		dns.TypeMX: {
			"www.example.com. 60 IN CNAME edge.example.net.",
			"edge.example.net. 60 IN MX 10 mail.example.net.",
		},
		dns.TypeTXT: {`www.example.com. 60 IN TXT "v=spf1 " "-all"`},
	}
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &dns.Server{PacketConn: conn, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		qtype := r.Question[0].Qtype
		if qtype == dns.TypeCAA {
			m.Rcode = dns.RcodeServerFailure
		}
		for _, line := range zone[qtype] {
			rr, err := dns.NewRR(line)
			if err != nil {
				t.Error(err)
			}
			m.Answer = append(m.Answer, rr)
		}
		w.WriteMsg(m)
	})}
	go server.ActivateAndServe()
	defer server.Shutdown()

	p := &prober{dnsServer: conn.LocalAddr().String()}
	got, err := p.lookup(t.Context(), "www.example.com")
	want := []dnsRecord{
		{"A", "192.0.2.1"}, {"A", "192.0.2.2"},
		{"CNAME", "edge.example.net"}, {"TXT", "v=spf1 -all"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("lookup = %v; want %v", got, want)
	}
	if err == nil || !strings.Contains(err.Error(), "CAA: SERVFAIL") {
		t.Errorf("lookup error = %v; want the CAA failure", err)
	}
}

func TestRecordValueMX(t *testing.T) {
	for line, want := range map[string]string{
		"example.com. IN MX 10 mail.example.com.": "10 mail.example.com",
		"example.com. IN MX 0 .":                  "0 .",
	} {
		rr, err := dns.NewRR(line)
		if err != nil {
			t.Fatal(err)
		}
		if got := recordValue(rr); got != want {
			t.Errorf("recordValue(%q) = %q; want %q", line, got, want)
		}
	}
}

func TestPageTitle(t *testing.T) {
	tests := []struct{ body, contentType, want string }{
		{"<html><head><title>\n  Tom &amp;\n Jerry </title></head></html>", "text/html", "Tom & Jerry"},
		{"<TITLE>Caf\xe9</TITLE>", "text/html; charset=iso-8859-1", "Café"},
		{"<!doctype html><title>No header</title>", "", "No header"},
		{"<title>a\x00\xffb</title>", "text/html; charset=utf-8", "a\ufffd\ufffdb"},
		{"<body><svg><title>icon</title></svg></body>", "text/html", ""},
		{"<title></title>", "text/html", ""},
		{`{"html": "<title>x</title>"}`, "application/json", ""},
	}
	for _, tt := range tests {
		if got := pageTitle([]byte(tt.body), tt.contentType); got != tt.want {
			t.Errorf("pageTitle(%q, %q) = %q; want %q", tt.body, tt.contentType, got, tt.want)
		}
	}
}

func TestFetch(t *testing.T) {
	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	host := server.Listener.Addr().String()

	var rootHandler http.HandlerFunc
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { rootHandler(w, r) })
	mux.HandleFunc("/final", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<title>Final</title>"))
	})
	redirect := func(location string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, location, http.StatusFound) }
	}

	tests := []struct {
		name    string
		handler http.HandlerFunc
		status  int
		title   string
		hops    int // responses in the raw file
	}{
		{"redirect", redirect("/final"), 200, "Final", 2},
		{"cookie", func(w http.ResponseWriter, r *http.Request) {
			if _, err := r.Cookie("seen"); err == nil {
				redirect("/final")(w, r)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "seen", Value: "1"})
			redirect("/")(w, r)
		}, 200, "Final", 3},
		{"loop", redirect("/"), 302, "", maxRedirects + 1},
		{"broken hop", redirect("http://127.0.0.1:1/"), 302, "", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rootHandler = tt.handler
			p := &prober{client: newProbeClient(), responseDir: t.TempDir()}
			got, err := p.fetch(t.Context(), "https", host)
			if err != nil {
				t.Fatal(err)
			}
			if got.status != tt.status || got.title != tt.title {
				t.Errorf("fetch = %+v; want status %d, title %q", got, tt.status, tt.title)
			}
			raw, err := os.ReadFile(got.path)
			if err != nil {
				t.Fatal(err)
			}
			if hops := strings.Count(string(raw), "HTTP/1.1 "); hops != tt.hops {
				t.Errorf("raw response has %d hops; want %d:\n%s", hops, tt.hops, raw)
			}
		})
	}
}

func TestSaveResponseStaysInside(t *testing.T) {
	p := &prober{responseDir: t.TempDir()}
	if _, err := p.saveResponse("../escape", "x", nil); err == nil {
		t.Error("saveResponse accepted a path outside responseDir")
	}
}

func TestRemoveResponses(t *testing.T) {
	base := t.TempDir()
	p := &prober{responseDir: filepath.Join(base, "responses")}
	if err := p.removeResponses("a.example.com"); err != nil {
		t.Errorf("removeResponses without a data directory: %v", err)
	}
	removed, err := p.saveResponse("a.example.com", "x.http", nil)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := p.saveResponse("b.example.com", "x.http", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.removeResponses("a.example.com"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(removed); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("response still exists: %v", err)
	}
	p.removeResponses("..")
	p.removeResponses("../responses")
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("another target's response is gone: %v", err)
	}
}

func TestClaim(t *testing.T) {
	q := newProbeQueue()
	if !q.claim("a") || q.claim("a") {
		t.Error("a running probe must be claimed exactly once")
	}
	q.release("a", true)
	if q.claim("a") {
		t.Error("a failed probe was claimed before its retry time")
	}
	q.retryAt["a"] = time.Now().Add(-time.Second)
	if !q.claim("a") {
		t.Error("a failed probe was not claimed after its retry time")
	}
	q.release("a", false)
	for i := range maxQueued {
		q.claim(fmt.Sprint(i))
	}
	if q.claim("one more") {
		t.Error("claimed more than maxQueued probes")
	}
}

func TestFetchStopsWithContext(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer server.Close()
	defer close(release)

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	p := &prober{client: newProbeClient(), responseDir: t.TempDir()}
	if _, err := p.fetch(ctx, "http", server.Listener.Addr().String()); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("fetch error = %v; want the context's", err)
	}
}

func TestClearRetries(t *testing.T) {
	p := &prober{dnsQueue: newProbeQueue(), httpQueue: newProbeQueue()}
	for name, queue := range map[string]*probeQueue{"dns": p.dnsQueue, "http": p.httpQueue} {
		queue.claim("a.example.com")
		queue.release("a.example.com", true)
		p.clearRetries("a.example.com")
		if !queue.claim("a.example.com") {
			t.Errorf("%s still waits for a retry after clearRetries", name)
		}
	}
}

func TestDetectTechnologies(t *testing.T) {
	detector, err := wappalyzer.New()
	if err != nil {
		t.Fatal(err)
	}
	p := &prober{wappalyzer: detector}
	header := http.Header{"Server": {"nginx/1.18.0"}}
	body := []byte(`<script src="/js/jquery-3.6.0.min.js"></script>`)
	want := []technology{
		{"Nginx", "1.18.0", "Web servers"},
		{"jQuery", "3.6.0", "JavaScript libraries"},
	}
	for range 4 { // probes share the detector; run with -race
		t.Run("", func(t *testing.T) {
			t.Parallel()
			got := p.detectTechnologies(header, body)
			for _, w := range want {
				if !slices.Contains(got, w) {
					t.Errorf("detectTechnologies = %v; want it to contain %v", got, w)
				}
			}
		})
	}
	if got := p.detectTechnologies(http.Header{}, nil); len(got) != 0 {
		t.Errorf("detectTechnologies of an empty response = %v; want none", got)
	}
}

func TestColumnText(t *testing.T) {
	for in, want := range map[string]string{"1.2.3": "1.2.3", "1\x00.2\xff": "1.2", "abcdé": "abcd"} {
		if got := columnText(in, 5); got != want {
			t.Errorf("columnText(%q) = %q; want %q", in, got, want)
		}
	}
}

// startSilentHost accepts connections but never answers. It counts them in attempts,
// unless that is nil.
func startSilentHost(t *testing.T, attempts *atomic.Int32) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { conn.Close() })
			if attempts != nil {
				attempts.Add(1)
			}
		}
	}()
	return listener.Addr().String()
}

func TestProbeHTTPAttempts(t *testing.T) {
	probe := func(addr string) error {
		client := newProbeClient()
		client.Timeout = 200 * time.Millisecond
		client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, addr)
		}
		return (&prober{client: client, responseDir: t.TempDir()}).probeHTTP(t.Context(), "a.example.com")
	}

	// HTTPS once, then HTTP: a second HTTPS attempt would only time out again.
	var attempts atomic.Int32
	if err := probe(startSilentHost(t, &attempts)); err == nil || attempts.Load() != 2 {
		t.Errorf("silent host: %d attempts, error %v; want 2", attempts.Load(), err)
	}

	// Other failures, which are quick, still get the second HTTPS attempt.
	attempts.Store(0)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			attempts.Add(1)
			conn.Close()
		}
	}()
	if err := probe(listener.Addr().String()); err == nil || attempts.Load() < 3 {
		t.Errorf("closing host: %d attempts, error %v; want 3", attempts.Load(), err)
	}
}
