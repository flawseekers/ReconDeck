package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxURLs         = 100 // per submission, which is answered once all are processed
	maxURLsBody     = 1 << 20
	maxURLChecks    = 10 // at the same time, per submission
	urlCheckTimeout = 30 * time.Second
	// Enough for a full batch in which every URL times out. The frontend waits as long.
	submitURLsTimeout = 6 * time.Minute
)

type urlResult struct {
	URL    string `json:"url"`    // as submitted
	Status string `json:"status"` // stored, duplicate, filtered or failed
	Error  string `json:"error,omitempty"`
}

// submitURLs processes a JSON array of URLs and returns one result for each, in the
// same order. A URL that fails does not affect the others.
func (s *server) submitURLs(w http.ResponseWriter, r *http.Request) {
	var urls []string
	if !readJSON(w, r, &urls, maxURLsBody) {
		return
	}
	if len(urls) == 0 || len(urls) > maxURLs {
		writeError(w, http.StatusUnprocessableEntity, fmt.Sprintf("submit 1 to %d URLs", maxURLs))
		return
	}

	// The server's timeouts are meant for quick requests. The read deadline matters
	// too: once it passes, net/http cancels the request's context.
	control := http.NewResponseController(w)
	deadline := time.Now().Add(submitURLsTimeout)
	if err := errors.Join(control.SetReadDeadline(deadline), control.SetWriteDeadline(deadline)); err != nil {
		log.Printf("submit URLs: extend deadline: %v", err)
	}

	results := make([]urlResult, len(urls))
	slots := make(chan struct{}, maxURLChecks)
	var checks sync.WaitGroup
	var synced sync.Map // hostnames already passed to syncTarget
	for i, submitted := range urls {
		slots <- struct{}{}
		checks.Go(func() {
			defer func() { <-slots }()
			results[i] = s.processURL(r.Context(), submitted, &synced)
		})
	}
	checks.Wait()
	if r.Context().Err() != nil {
		return // the client is gone
	}
	writeJSON(w, http.StatusOK, results)
}

func (s *server) processURL(ctx context.Context, submitted string, synced *sync.Map) urlResult {
	result := urlResult{URL: submitted, Status: "failed"}
	u, err := parseURL(submitted)
	if err != nil {
		result.Error = err.Error()
		return result
	}

	checkCtx, cancel := context.WithTimeout(ctx, urlCheckTimeout)
	defer cancel()
	response, raw, distinct, err := s.prober.compareURL(checkCtx, u)
	if err != nil {
		result.Error = requestError(err)
		return result
	}
	if !distinct {
		result.Status = "filtered"
		return result
	}

	stored, err := s.storeURL(ctx, u, response, raw)
	switch {
	case err != nil:
		log.Printf("store URL %s: %v", u.Redacted(), err)
		result.Error = "could not save URL"
	case stored:
		result.Status = "stored"
		if _, done := synced.LoadOrStore(u.Hostname(), true); !done {
			s.syncTarget(ctx, u.Hostname())
		}
	default:
		result.Status = "duplicate"
	}
	return result
}

// syncTarget adds the hostname of a new URL to the targets in the background, unless it
// is one already. IP addresses cannot be targets.
func (s *server) syncTarget(ctx context.Context, hostname string) {
	hostname, rootDomain, err := parseHostname(hostname)
	if err != nil {
		return
	}
	// Among the probes, because the server waits for those before it closes the database.
	s.prober.probes.Go(func() {
		// The URL is saved, so its target is added even if the client leaves.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), queryTimeout)
		defer cancel()
		if _, err := s.addTarget(ctx, hostname, rootDomain); err != nil && !errors.Is(err, errTargetExists) {
			log.Printf("add target %s of a new URL: %v", hostname, err)
		}
	})
}

// parseURL validates and normalizes a URL, so that spellings of the same URL are
// stored once.
func parseURL(input string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(input))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("enter a full URL, e.g. https://example.com/page")
	}
	if _, err := netip.ParseAddr(u.Hostname()); err != nil {
		hostname, _, err := parseHostname(u.Hostname())
		if err != nil {
			return nil, err
		}
		if port := u.Port(); port != "" {
			hostname = net.JoinHostPort(hostname, port)
		}
		u.Host = hostname
	}
	if u.Path == "" {
		u.Path = "/"
	}
	u.Fragment, u.RawFragment = "", "" // never sent to the server
	return u, nil
}

// compareURL requests a URL and a random path next to it. The URL is distinct unless
// both get the same status code, Content-Type and body, as with a catch-all page.
func (p *prober) compareURL(ctx context.Context, u *url.URL) (response httpResult, raw []byte, distinct bool, err error) {
	response, raw, err = p.get(ctx, u.String())
	if err != nil {
		return httpResult{}, nil, false, err
	}
	random, _, err := p.get(ctx, randomSibling(u).String())
	if err != nil {
		return httpResult{}, nil, false, err
	}
	same := response.status == random.status &&
		response.header.Get("Content-Type") == random.header.Get("Content-Type") &&
		bytes.Equal(response.body, random.body)
	return response, raw, !same, nil
}

// randomSibling appends a random string to the path: /page?a=1 becomes /page{random}?a=1.
func randomSibling(u *url.URL) *url.URL {
	sibling := *u
	random := strings.ToLower(rand.Text())
	sibling.Path += random
	if sibling.RawPath != "" {
		sibling.RawPath += random
	}
	return &sibling
}

// storeURL saves a URL and its raw response. It returns false if the URL is already stored.
func (s *server) storeURL(ctx context.Context, u *url.URL, response httpResult, raw []byte) (bool, error) {
	// Not in the hostname's own directory, which is deleted along with the target.
	// No target can be called "urls": target hostnames contain a dot.
	dir := filepath.Join("urls", u.Hostname())
	path, err := s.prober.saveResponse(dir, rand.Text()+".http", raw)
	if err != nil {
		return false, fmt.Errorf("save response: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	tag, err := s.db.Exec(ctx, `INSERT INTO discovered_urls
		(url, hostname, status_code, content_type, response_size_bytes, raw_response_path)
		VALUES ($1, $2, $3, NULLIF($4::text, ''), $5, $6)
		ON CONFLICT (url) DO NOTHING`,
		u.String(), u.Hostname(), response.status, response.contentType, response.size, path)
	if err != nil || tag.RowsAffected() == 0 {
		return false, errors.Join(err, os.Remove(path))
	}
	return true, nil
}

// requestError describes a failed request without repeating the URL.
func requestError(err error) string {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timed out"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err.Error()
	}
	return err.Error()
}
