package main

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/miekg/dns"
)

// testDB returns a new database with the schema, which is dropped after the test. The
// database named in TEST_DATABASE_URL is only connected to, never changed.
func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	adminURL := os.Getenv("TEST_DATABASE_URL")
	if adminURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	schema, err := os.ReadFile("../db/schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background() // t.Context() is already canceled during cleanup
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(ctx) })
	name := fmt.Sprintf("recondeck_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	config, err := pgxpool.ParseConfig(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.Database = name
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	mustExec(t, db, string(schema))
	return db
}

// mustExec runs one or more statements without parameters.
func mustExec(t *testing.T, db *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := db.Exec(t.Context(), sql, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatal(err)
	}
}

// countRows returns the number of rows a target has in each table.
func countRows(t *testing.T, db *pgxpool.Pool, hostname string) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, table := range []string{"targets", "dns_records", "http_probes", "technologies"} {
		var n int
		if err := db.QueryRow(t.Context(), "SELECT count(*) FROM "+table+" WHERE hostname = $1", hostname).Scan(&n); err != nil {
			t.Fatal(err)
		}
		counts[table] = n
	}
	return counts
}

// testProber returns a prober that sends every HTTP request to addr, whatever the host,
// and finds no DNS records except A 192.0.2.1.
func testProber(t *testing.T, db *pgxpool.Pool, addr string) *prober {
	t.Helper()
	p, err := newProber(db, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.dnsServer = startDNS(t)
	p.client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, addr)
	}
	return p
}

func startDNS(t *testing.T) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &dns.Server{PacketConn: conn, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg).SetReply(r)
		if q := r.Question[0]; q.Qtype == dns.TypeA {
			rr, _ := dns.NewRR(q.Name + " 60 IN A 192.0.2.1")
			m.Answer = append(m.Answer, rr)
		}
		w.WriteMsg(m)
	})}
	go server.ActivateAndServe()
	t.Cleanup(func() { server.Shutdown() })
	return conn.LocalAddr().String()
}

func startSite(t *testing.T) string {
	t.Helper()
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", "nginx/1.18.0")
		fmt.Fprint(w, "<title>Hello</title>")
	}))
	t.Cleanup(site.Close)
	return site.Listener.Addr().String()
}

func TestProbeSavesTechnologies(t *testing.T) {
	db := testDB(t)
	p := testProber(t, db, startSite(t))
	mustExec(t, db, "INSERT INTO targets (hostname, root_domain) VALUES ('a.example.com', 'example.com')")
	if err := p.probeHTTP(t.Context(), "a.example.com"); err != nil {
		t.Fatal(err)
	}
	var title, version string
	err := db.QueryRow(t.Context(), `SELECT h.title, x.version FROM http_probes h JOIN technologies x USING (hostname)
		WHERE x.name = 'Nginx'`).Scan(&title, &version)
	if err != nil || title != "Hello" || version != "1.18.0" {
		t.Errorf("saved %q, Nginx %q, %v", title, version, err)
	}

	// A target removed during its probe leaves nothing behind.
	if err := p.probeHTTP(t.Context(), "removed.example.com"); err != nil {
		t.Fatal(err)
	}
	if got := countRows(t, db, "removed.example.com"); got["http_probes"]+got["technologies"] != 0 {
		t.Errorf("rows of a removed target: %v", got)
	}
	if _, err := os.Stat(filepath.Join(p.responseDir, "removed.example.com")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("responses of a removed target: %v; want none", err)
	}
}

// The HTTP result marks a target as probed, so it must never be saved without the
// technologies: they would not be detected again.
func TestProbeSavesAllOrNothing(t *testing.T) {
	db := testDB(t)
	p := testProber(t, db, startSite(t))
	mustExec(t, db, `
		INSERT INTO targets (hostname, root_domain) VALUES ('a.example.com', 'example.com');
		CREATE FUNCTION fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'test failure'; END $$;
		CREATE TRIGGER fail BEFORE INSERT ON technologies FOR EACH ROW EXECUTE FUNCTION fail()`)
	if err := p.probeHTTP(t.Context(), "a.example.com"); err == nil || !strings.Contains(err.Error(), "test failure") {
		t.Errorf("probe error = %v; want the failed insert", err)
	}
	if got := countRows(t, db, "a.example.com"); got["http_probes"] != 0 {
		t.Fatalf("after the failure: %v; want no HTTP probe", got)
	}

	mustExec(t, db, "DROP TRIGGER fail ON technologies")
	if err := p.probeHTTP(t.Context(), "a.example.com"); err != nil {
		t.Fatal(err)
	}
	if got := countRows(t, db, "a.example.com"); got["http_probes"] != 1 || got["technologies"] == 0 {
		t.Errorf("after the next probe: %v; want both", got)
	}
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// Hosts that never answer keep every HTTP slot busy and the HTTP queue full. The DNS
// records of a new target must not wait for them.
func TestDNSDoesNotWaitForHTTP(t *testing.T) {
	db := testDB(t)
	p := testProber(t, db, startSilentHost(t, nil))
	mustExec(t, db, fmt.Sprintf(`
		INSERT INTO targets (hostname, root_domain) SELECT 'dead'||i||'.example.com', 'example.com' FROM generate_series(1, %d) i;
		INSERT INTO dns_records (hostname, record_type, record_value) SELECT hostname, 'A', '192.0.2.1' FROM targets`, maxQueued+10))
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { p.run(ctx); close(stopped) }()
	defer func() { cancel(); <-stopped }()
	time.Sleep(300 * time.Millisecond) // until the HTTP probes fill the queue

	mustExec(t, db, "INSERT INTO targets (hostname, root_domain) VALUES ('new.example.com', 'example.com')")
	p.trigger()
	waitFor(t, "the DNS records of the new target", func() bool {
		return countRows(t, db, "new.example.com")["dns_records"] == 1
	})
}

func TestTargetsAPI(t *testing.T) {
	db := testDB(t)
	p := &prober{responseDir: t.TempDir(), dnsQueue: newProbeQueue(), httpQueue: newProbeQueue()}
	s := &server{db: db, prober: p}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /targets", s.listTargets)
	mux.HandleFunc("GET /targets/{hostname}/response", s.targetResponse)
	mux.HandleFunc("DELETE /targets/{hostname}", s.removeTarget)
	send := func(method, target string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, target, nil))
		return w
	}
	list := func(query string) targetPage {
		t.Helper()
		w := send("GET", "/targets?"+query)
		var page targetPage
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != http.StatusOK {
			t.Fatalf("GET /targets?%s = %d %s", query, w.Code, w.Body)
		}
		return page
	}
	hostnames := func(page targetPage) []string {
		names := []string{}
		for _, item := range page.Items {
			names = append(names, item.Hostname)
		}
		return names
	}

	// 120 older targets fill a second page; three have data to search for.
	mustExec(t, db, `
		INSERT INTO targets SELECT 'old'||i||'.example.net', 'example.net', '2026-01-01'::timestamp - i * interval '1 minute'
			FROM generate_series(1, 120) i;
		INSERT INTO targets VALUES ('a.example.com', 'example.com', '2026-03-03'),
			('b.example.com', 'example.com', '2026-03-02'), ('c.example.org', 'example.org', '2026-03-01');
		INSERT INTO dns_records (hostname, record_type, record_value) VALUES
			('a.example.com', 'A', '192.0.2.1'), ('a.example.com', 'MX', '10 mail.example.com'), ('b.example.com', 'A', '192.0.2.2');
		INSERT INTO http_probes (hostname, status_code, content_type, response_size_bytes, title) VALUES
			('a.example.com', 200, 'text/html', 2048, 'Shop 50% off'), ('b.example.com', 404, 'application/json', 10, NULL);
		INSERT INTO technologies (hostname, name, version, category) VALUES
			('a.example.com', 'Nginx', '1.18.0', 'Web servers'), ('a.example.com', 'WordPress', NULL, 'CMS'),
			('b.example.com', 'Nginx', NULL, 'Web servers')`)

	first := list("")
	if len(first.Items) != 100 || !slices.Equal(hostnames(first)[:4], []string{"a.example.com", "b.example.com", "c.example.org", "old1.example.net"}) {
		t.Errorf("first page has %d targets, starting with %v", len(first.Items), hostnames(first)[:4])
	}
	if a := first.Items[0]; len(a.DNSRecords) != 2 || len(a.Technologies) != 2 || a.StatusCode == nil || *a.StatusCode != 200 {
		t.Errorf("details of a.example.com = %+v", a)
	}
	second := list("cursor=" + url.QueryEscape(first.NextCursor))
	seen := append(hostnames(first), hostnames(second)...)
	slices.Sort(seen)
	if len(second.Items) != 23 || second.NextCursor != "" || len(slices.Compact(seen)) != 123 {
		t.Errorf("second page has %d targets, cursor %q", len(second.Items), second.NextCursor)
	}
	if all := list("limit=500"); len(all.Items) != 123 || all.NextCursor != "" {
		t.Errorf("limit=500 returned %d targets, cursor %q", len(all.Items), all.NextCursor)
	}

	for q, want := range map[string]string{
		"a.example.com":          "a.example.com",
		"root:example.org":       "c.example.org",
		"dns:192.0.2.2":          "b.example.com",
		"status:4xx":             "b.example.com",
		"type:html":              "a.example.com",
		"title:50%":              "a.example.com", // % is not a wildcard
		"size:2KB":               "a.example.com",
		"date:2026-03-01":        "c.example.org",
		"tech:nginx":             "a.example.com b.example.com",
		"tech:cms":               "a.example.com",
		"cms":                    "", // categories need the prefix
		"nginx status:404":       "b.example.com",
		"tech:nginx tech:drupal": "",
	} {
		if got := strings.Join(hostnames(list("q="+url.QueryEscape(q))), " "); got != want {
			t.Errorf("search %q = %q; want %q", q, got, want)
		}
	}

	// The list is only compressed for clients that accept it.
	r := httptest.NewRequest("GET", "/targets", nil)
	r.Header.Set("Accept-Encoding", "gzip, br")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	reader, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	unzipped, err := io.ReadAll(reader)
	if plain := send("GET", "/targets"); err != nil || w.Header().Get("Content-Encoding") != "gzip" ||
		plain.Header().Get("Content-Encoding") != "" || string(unzipped) != plain.Body.String() {
		t.Errorf("compressed list: %v, headers %v", err, w.Header())
	}

	// Removing a target removes all its data, and nothing of the others.
	responses := filepath.Join(p.responseDir, "a.example.com")
	if err := os.Mkdir(responses, 0o700); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(responses, "1.http")
	if err := os.WriteFile(saved, []byte("HTTP/1.1 200 OK\r\n\r\nbody"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "UPDATE http_probes SET raw_response_path = '"+saved+"' WHERE hostname = 'a.example.com'")
	for header, want := range map[string]string{
		"":             "200 HTTP/1.1 200 OK\r\n\r\nbody",
		"bytes=0-7":    "206 HTTP/1.1",
		"bytes=0-9999": "206 HTTP/1.1 200 OK\r\n\r\nbody",
	} {
		r := httptest.NewRequest("GET", "/targets/a.example.com/response", nil)
		r.Header.Set("Range", header)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if got := fmt.Sprintf("%d %s", w.Code, w.Body); got != want {
			t.Errorf("response with Range %q = %q; want %q", header, got, want)
		}
	}
	other := countRows(t, db, "b.example.com")
	if w := send("DELETE", "/targets/a.example.com"); w.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d %s", w.Code, w.Body)
	}
	for table, n := range countRows(t, db, "a.example.com") {
		if n != 0 {
			t.Errorf("%s has %d rows of the removed target", table, n)
		}
	}
	if _, err := os.Stat(responses); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("responses of the removed target: %v; want none", err)
	}
	if got := countRows(t, db, "b.example.com"); fmt.Sprint(got) != fmt.Sprint(other) {
		t.Errorf("another target went from %v to %v", other, got)
	}
	if w := send("DELETE", "/targets/a.example.com"); w.Code != http.StatusNotFound {
		t.Errorf("second DELETE = %d; want 404", w.Code)
	}
}

// The hostnames of new URLs become targets, but those of other URLs do not.
func TestSubmitURLsAddsTargets(t *testing.T) {
	db := testDB(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Host, "same.") {
			return // like its random path, so it is filtered
		}
		fmt.Fprint(w, r.URL.Path)
	}))
	t.Cleanup(site.Close)
	p := testProber(t, db, site.Listener.Addr().String())
	s := &server{db: db, prober: p}
	submit := func(urls ...string) {
		t.Helper()
		body, _ := json.Marshal(urls)
		w := httptest.NewRecorder()
		s.submitURLs(w, httptest.NewRequest("POST", "/api/urls", strings.NewReader(string(body))))
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "failed") {
			t.Fatalf("submit = %d %s", w.Code, w.Body)
		}
		p.probes.Wait()
	}
	check := func(want string) {
		t.Helper()
		var got string
		if err := db.QueryRow(t.Context(), `SELECT COALESCE(string_agg(hostname || '/' || root_domain, ' ' ORDER BY hostname), '')
			FROM targets`).Scan(&got); err != nil || got != want {
			t.Errorf("targets = %q, %v; want %q", got, err, want)
		}
	}

	mustExec(t, db, "INSERT INTO targets (hostname, root_domain) VALUES ('old.example.com', 'example.com')")
	submit("http://A.example.com/1", "http://a.example.com:8080/2", "http://b.example.co.uk/1",
		"http://old.example.com/1", "http://same.example.com/1", "http://192.0.2.1/1")
	check("a.example.com/example.com b.example.co.uk/example.co.uk old.example.com/example.com")
	select {
	case <-p.wake:
	default:
		t.Error("the new targets are not probed")
	}

	// A removed target stays removed until there is a new URL.
	mustExec(t, db, "DELETE FROM targets")
	submit("http://a.example.com/1")
	check("")
	submit("http://a.example.com/3")
	check("a.example.com/example.com")

	r := httptest.NewRequest("POST", "/api/targets", strings.NewReader(`{"hostname":"a.example.com"}`))
	w := httptest.NewRecorder()
	if s.createTarget(w, r); w.Code != http.StatusConflict {
		t.Errorf("adding an existing target = %d %s; want 409", w.Code, w.Body)
	}
}
