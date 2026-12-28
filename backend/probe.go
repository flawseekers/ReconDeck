package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/miekg/dns"
	wappalyzer "github.com/projectdiscovery/wappalyzergo"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
	"golang.org/x/net/publicsuffix"
)

const (
	scanInterval    = time.Minute // also picks up targets inserted outside the API
	retryInterval   = time.Hour   // for targets that did not resolve or respond
	maxProbes       = 10          // at once, for DNS and HTTP each
	maxQueued       = 1000        // likewise; later scans pick up the rest
	maxRedirects    = 10
	maxResponseBody = 10 << 20
	maxTitleSearch  = 1 << 20 // parsed HTML takes about 40 times its size in memory
)

var dnsTypes = []uint16{
	dns.TypeA, dns.TypeAAAA, dns.TypeCNAME, dns.TypeMX,
	dns.TypeNS, dns.TypeTXT, dns.TypeSOA, dns.TypeCAA,
}

// prober fills dns_records and http_probes for targets that have no rows there,
// and technologies from each HTTP response.
type prober struct {
	db          *pgxpool.Pool
	dnsServer   string // host:port
	client      *http.Client
	wappalyzer  *wappalyzer.Wappalyze // safe for concurrent use
	responseDir string                // raw responses are written below this directory
	wake        chan struct{}
	dnsQueue    *probeQueue
	httpQueue   *probeQueue // separate, so that hosts that never answer do not hold up DNS
	probes      sync.WaitGroup
}

// probeQueue limits the probes of one kind and remembers which hostnames to skip.
type probeQueue struct {
	slots chan struct{}

	mu      sync.Mutex
	busy    map[string]bool      // hostnames queued or running
	retryAt map[string]time.Time // set after a failed probe
}

func newProbeQueue() *probeQueue {
	return &probeQueue{
		slots:   make(chan struct{}, maxProbes),
		busy:    map[string]bool{},
		retryAt: map[string]time.Time{},
	}
}

func newProber(db *pgxpool.Pool, responseDir string) (*prober, error) {
	conf, err := dns.ClientConfigFromFile("/etc/resolv.conf")
	if err != nil {
		return nil, err
	}
	if len(conf.Servers) == 0 {
		return nil, errors.New("no nameserver in /etc/resolv.conf")
	}
	detector, err := wappalyzer.New()
	if err != nil {
		return nil, fmt.Errorf("load technology fingerprints: %w", err)
	}
	return &prober{
		db:          db,
		dnsServer:   net.JoinHostPort(conf.Servers[0], conf.Port),
		client:      newProbeClient(),
		wappalyzer:  detector,
		responseDir: responseDir,
		wake:        make(chan struct{}, 1),
		dnsQueue:    newProbeQueue(),
		httpQueue:   newProbeQueue(),
	}, nil
}

func newProbeClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Targets with expired or self-signed certificates still need to be recorded.
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	transport.DisableCompression = true
	transport.DisableKeepAlives = true
	return &http.Client{
		Transport: transport,
		Timeout:   15 * time.Second,
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return http.ErrUseLastResponse // a loop: record the redirect itself
			}
			return nil
		},
	}
}

// trigger requests a scan now. It never blocks.
func (p *prober) trigger() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// run probes until ctx is canceled and returns once every probe has stopped.
func (p *prober) run(ctx context.Context) {
	defer p.probes.Wait()
	ticker := time.NewTicker(scanInterval)
	defer ticker.Stop()
	for {
		p.startMissing(ctx, "dns", p.dnsQueue, `SELECT hostname FROM targets t
			WHERE NOT EXISTS (SELECT 1 FROM dns_records d WHERE d.hostname = t.hostname)`, p.probeDNS)
		p.startMissing(ctx, "http", p.httpQueue, `SELECT hostname FROM targets t
			WHERE NOT EXISTS (SELECT 1 FROM http_probes h WHERE h.hostname = t.hostname)`, p.probeHTTP)
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
		case <-ticker.C:
		}
	}
}

// startMissing starts a background probe for each hostname the query returns,
// except those already in progress or waiting for a retry.
func (p *prober) startMissing(ctx context.Context, kind string, queue *probeQueue, query string, probe func(context.Context, string) error) {
	rows, _ := p.db.Query(ctx, query) // CollectRows reports the error
	hostnames, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		log.Printf("find targets without %s data: %v", kind, err)
		return
	}

	for _, hostname := range hostnames {
		if !queue.claim(hostname) {
			continue
		}
		p.probes.Go(func() {
			select {
			case queue.slots <- struct{}{}:
				defer func() { <-queue.slots }()
			case <-ctx.Done():
				return
			}

			err := probe(ctx, hostname)
			if ctx.Err() != nil {
				return // shutting down, not a failed probe
			}
			if err != nil {
				log.Printf("%s probe %s: %v (retry in %s)", kind, hostname, err, retryInterval)
			}
			queue.release(hostname, err != nil)
		})
	}
}

func (q *probeQueue) claim(hostname string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.busy) >= maxQueued || q.busy[hostname] || time.Now().Before(q.retryAt[hostname]) {
		return false
	}
	q.busy[hostname] = true
	return true
}

func (q *probeQueue) release(hostname string, failed bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.busy, hostname)
	delete(q.retryAt, hostname)
	if failed {
		q.retryAt[hostname] = time.Now().Add(retryInterval)
	}
}

// clearRetries drops the retry times of a removed target, so that it is probed at once
// if it is added again.
func (p *prober) clearRetries(hostname string) {
	for _, queue := range []*probeQueue{p.dnsQueue, p.httpQueue} {
		queue.mu.Lock()
		delete(queue.retryAt, hostname)
		queue.mu.Unlock()
	}
}

type dnsRecord struct{ kind, value string }

func (p *prober) probeDNS(ctx context.Context, hostname string) error {
	records, err := p.lookup(ctx, hostname)
	if len(records) == 0 {
		return errors.Join(errors.New("no records found"), err)
	}
	if err != nil {
		log.Printf("dns probe %s: some lookups failed: %v", hostname, err)
	}

	// A batch runs in one transaction, so a target never ends up half saved.
	// Selecting from targets saves nothing if it was removed during the lookup.
	batch := &pgx.Batch{}
	for _, r := range records {
		batch.Queue(`INSERT INTO dns_records (hostname, record_type, record_value)
			SELECT hostname, $2::text, $3::text FROM targets WHERE hostname = $1
			ON CONFLICT DO NOTHING`, hostname, r.kind, r.value)
	}
	return p.db.SendBatch(ctx, batch).Close()
}

// lookup returns the records found, along with the errors of any failed queries.
func (p *prober) lookup(ctx context.Context, hostname string) ([]dnsRecord, error) {
	var records []dnsRecord
	var errs []error
	for _, qtype := range dnsTypes {
		answers, err := p.query(ctx, hostname, qtype)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", dns.TypeToString[qtype], err))
		}
		for _, rr := range answers {
			header := rr.Header()
			if header.Rrtype != qtype {
				continue
			}
			// Behind a CNAME, addresses belong to the alias target but are still
			// what the hostname resolves to. Other types must be the hostname's own.
			isAddress := qtype == dns.TypeA || qtype == dns.TypeAAAA
			if !isAddress && !strings.EqualFold(header.Name, dns.Fqdn(hostname)) {
				continue
			}
			records = append(records, dnsRecord{dns.TypeToString[qtype], recordValue(rr)})
		}
	}
	return records, errors.Join(errs...)
}

func (p *prober) query(ctx context.Context, hostname string, qtype uint16) ([]dns.RR, error) {
	msg := new(dns.Msg)
	msg.SetQuestion(dns.Fqdn(hostname), qtype)
	msg.SetEdns0(1232, false)

	var lastErr error
	for range 2 {
		resp, _, err := (&dns.Client{}).ExchangeContext(ctx, msg, p.dnsServer)
		if err == nil && resp.Truncated {
			resp, _, err = (&dns.Client{Net: "tcp"}).ExchangeContext(ctx, msg, p.dnsServer)
		}
		if err != nil {
			lastErr = err
			continue
		}
		// NXDOMAIN can still carry the CNAME of a dangling alias.
		if resp.Rcode == dns.RcodeSuccess || resp.Rcode == dns.RcodeNameError {
			return resp.Answer, nil
		}
		lastErr = errors.New(dns.RcodeToString[resp.Rcode])
	}
	return nil, lastErr
}

func recordValue(rr dns.RR) string {
	switch rr := rr.(type) {
	case *dns.TXT:
		return strings.Join(rr.Txt, "") // long values are split into chunks
	case *dns.CNAME:
		return strings.TrimSuffix(rr.Target, ".")
	case *dns.NS:
		return strings.TrimSuffix(rr.Ns, ".")
	case *dns.MX:
		if rr.Mx == "." { // null MX: the domain accepts no mail
			return fmt.Sprintf("%d .", rr.Preference)
		}
		return fmt.Sprintf("%d %s", rr.Preference, strings.TrimSuffix(rr.Mx, "."))
	default:
		return strings.TrimPrefix(rr.String(), rr.Header().String())
	}
}

type httpResult struct {
	status      int
	contentType string
	size        int64
	path        string
	title       string
	header      http.Header // of the final response, like body
	body        []byte
}

func (p *prober) probeHTTP(ctx context.Context, hostname string) error {
	result, err := p.fetch(ctx, "https", hostname)
	var timeout net.Error
	if err != nil && !(errors.As(err, &timeout) && timeout.Timeout()) {
		// One network blip should not record the target as HTTP only. A host that did
		// not answer in time rarely does so right after, and would hold up the queue.
		result, err = p.fetch(ctx, "https", hostname)
	}
	if err != nil {
		var httpErr error
		if result, httpErr = p.fetch(ctx, "http", hostname); httpErr != nil {
			return errors.Join(err, httpErr)
		}
		log.Printf("http probe %s: used http, https failed: %v", hostname, err)
	}
	technologies := p.detectTechnologies(result.header, result.body)

	// As in probeDNS: one transaction, and nothing for a removed target. The HTTP result
	// marks the target as probed, so without its technologies they would stay missing.
	batch := &pgx.Batch{}
	batch.Queue(`INSERT INTO http_probes
		(hostname, status_code, content_type, response_size_bytes, raw_response_path, title)
		SELECT hostname, $2::integer, NULLIF($3::text, ''), $4::bigint, $5::text, NULLIF($6::text, '')
		FROM targets WHERE hostname = $1`,
		hostname, result.status, result.contentType, result.size, result.path, result.title)
	for _, t := range technologies {
		batch.Queue(`INSERT INTO technologies (hostname, name, version, category)
			SELECT hostname, $2::text, NULLIF($3::text, ''), NULLIF($4::text, '') FROM targets WHERE hostname = $1
			ON CONFLICT DO NOTHING`, hostname, t.name, t.version, t.category)
	}
	results := p.db.SendBatch(ctx, batch)
	tag, _ := results.Exec() // Close reports the error
	if err := results.Close(); err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return p.removeResponses(hostname) // the target was removed during the probe
	}
	return nil
}

type technology struct{ name, version, category string }

// detectTechnologies matches a response against the Wappalyzer fingerprints. It sends
// no requests, so technologies that only show up once JavaScript runs are missed.
func (p *prober) detectTechnologies(header http.Header, body []byte) []technology {
	apps := p.wappalyzer.GetCompiledFingerprints().Apps
	var found []technology
	for match := range p.wappalyzer.Fingerprint(header, body) {
		// A match is "name" or "name:version", but some names contain a colon too.
		name, version := match, ""
		if apps[name] == nil {
			if i := strings.LastIndex(match, ":"); i >= 0 {
				name, version = match[:i], match[i+1:]
			}
		}
		t := technology{name: name, version: columnText(version, 100)}
		if app := apps[name]; app != nil {
			if categories := wappalyzer.AppInfoFromFingerprint(app).Categories; len(categories) > 0 {
				t.category = categories[0]
			}
		}
		found = append(found, t)
	}
	return found
}

// columnText makes text from a response fit a VARCHAR(limit) column.
func columnText(s string, limit int) string {
	return cleanText(s[:min(len(s), limit)])
}

// cleanText drops what PostgreSQL rejects in text: NUL bytes and invalid UTF-8.
func cleanText(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
}

// fetch requests the root page, follows redirects, and saves the raw response to disk.
func (p *prober) fetch(ctx context.Context, scheme, hostname string) (httpResult, error) {
	result, raw, err := p.get(ctx, scheme+"://"+hostname+"/")
	if err != nil {
		return httpResult{}, err
	}
	name := scheme + "-" + time.Now().UTC().Format("20060102T150405.000Z") + ".http"
	result.path, err = p.saveResponse(hostname, name, raw)
	if err != nil {
		return httpResult{}, fmt.Errorf("save response: %w", err)
	}
	result.title = pageTitle(result.body, result.header.Get("Content-Type"))
	return result, nil
}

// get requests a URL and follows redirects. It returns the final response, without
// path and title, and the raw text of all responses.
func (p *prober) get(ctx context.Context, url string) (result httpResult, rawResponse []byte, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return httpResult{}, nil, err
	}
	resp, err := p.follow(req)
	if err != nil {
		return httpResult{}, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if err != nil {
		return httpResult{}, nil, err
	}

	// Like curl -iL: the headers of each redirect, then the final response.
	chain := []*http.Response{resp}
	for r := resp.Request.Response; r != nil; r = r.Request.Response {
		chain = append(chain, r)
	}
	slices.Reverse(chain)
	var raw bytes.Buffer
	for _, r := range chain {
		fmt.Fprintf(&raw, "%s %s\r\n", r.Proto, r.Status)
		r.Header.Write(&raw)
		raw.WriteString("\r\n")
	}
	raw.Write(body)

	return httpResult{
		status:      resp.StatusCode,
		contentType: columnText(resp.Header.Get("Content-Type"), 255),
		size:        max(int64(len(body)), resp.ContentLength), // the saved body may be capped
		header:      resp.Header,
		body:        body,
	}, raw.Bytes(), nil
}

// follow sends the request and follows redirects. If a later hop fails, it
// returns the target's own redirect instead of losing the result.
func (p *prober) follow(req *http.Request) (*http.Response, error) {
	client := *p.client
	// Some sites redirect to themselves until their cookie is sent back.
	jar, err := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	if err != nil {
		return nil, err
	}
	client.Jar = jar

	resp, err := client.Do(req)
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.URL != req.URL.String() {
		log.Printf("http probe %s: redirect failed: %v", req.URL.Host, err)
		client.Jar = nil
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return client.Do(req)
	}
	return resp, err
}

// pageTitle returns the title of an HTML page, or "" if there is none.
func pageTitle(body []byte, contentType string) string {
	if contentType == "" {
		contentType = http.DetectContentType(body)
	}
	if !strings.Contains(strings.ToLower(contentType), "html") {
		return ""
	}
	reader, err := charset.NewReader(bytes.NewReader(body[:min(len(body), maxTitleSearch)]), contentType)
	if err != nil {
		return ""
	}
	doc, err := html.Parse(reader)
	if err != nil {
		return ""
	}
	for n := range doc.Descendants() {
		// The namespace check skips <title> inside inline SVG.
		if n.DataAtom == atom.Title && n.Namespace == "" && n.FirstChild != nil {
			return cleanText(strings.Join(strings.Fields(n.FirstChild.Data), " "))
		}
	}
	return ""
}

func (p *prober) saveResponse(hostname, name string, data []byte) (string, error) {
	if err := os.MkdirAll(p.responseDir, 0o700); err != nil {
		return "", err
	}
	// Root keeps a malformed hostname from writing outside responseDir.
	root, err := os.OpenRoot(p.responseDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := root.MkdirAll(hostname, 0o700); err != nil {
		return "", err
	}
	file := filepath.Join(hostname, name)
	if err := root.WriteFile(file, data, 0o600); err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(p.responseDir, file))
}

// removeResponses deletes all saved responses of a hostname, if there are any.
func (p *prober) removeResponses(hostname string) error {
	root, err := os.OpenRoot(p.responseDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(hostname)
}
