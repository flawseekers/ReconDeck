package main

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type target struct {
	Hostname   string    `json:"hostname"`
	RootDomain string    `json:"root_domain"`
	CreatedAt  time.Time `json:"created_at"`
}

type targetDetails struct {
	Hostname   string     `json:"hostname"`
	RootDomain string     `json:"root_domain"`
	CreatedAt  *time.Time `json:"created_at"`
	DNSRecords []struct {
		Type  string `json:"type"`
		Value string `json:"value"`
	} `json:"dns_records"`
	Technologies []struct {
		Name     string  `json:"name"`
		Version  *string `json:"version"`
		Category *string `json:"category"`
	} `json:"technologies"`
	StatusCode        *int    `json:"status_code"`
	ContentType       *string `json:"content_type"`
	Title             *string `json:"title"`
	ResponseSizeBytes *int64  `json:"response_size_bytes"`
	HasResponse       bool    `json:"has_response"`
	CreatedAtKey      string  `json:"-"` // createdAtKey, for the cursor
}

// rowLimits are the page sizes a client can choose from; the first is the default.
var rowLimits = []int{100, 500, 1000}

func parseLimit(value string) (int, error) {
	if value == "" {
		return rowLimits[0], nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || !slices.Contains(rowLimits, limit) {
		return 0, fmt.Errorf("limit must be one of %v", rowLimits)
	}
	return limit, nil
}

type targetPage struct {
	Items      []targetDetails `json:"items"`
	NextCursor string          `json:"next_cursor,omitempty"` // absent on the last page
}

// Pages always run from the newest target to the oldest; the table sorts the
// rows of a page itself. The page is cut first, so DNS records, technologies and
// the latest HTTP probe are looked up only for the targets on it, and each target is
// exactly one row.
const listTargetsQuery = `
SELECT t.hostname, t.root_domain, t.created_at, COALESCE(d.records, '[]'), COALESCE(x.technologies, '[]'),
       h.status_code, h.content_type, h.title, h.response_size_bytes,
       h.raw_response_path IS NOT NULL, t.created_at_key::text
FROM (
    SELECT t.*, %[1]s AS created_at_key
    FROM targets t
    WHERE %[2]s
    ORDER BY %[1]s DESC, t.hostname DESC
    LIMIT %[3]d
) t
LEFT JOIN LATERAL (
    SELECT json_agg(json_build_object('type', record_type, 'value', record_value)
                    ORDER BY record_type, record_value) AS records
    FROM dns_records
    WHERE hostname = t.hostname
) d ON true
LEFT JOIN LATERAL (
    SELECT json_agg(json_build_object('name', name, 'version', version, 'category', category)
                    ORDER BY lower(name), version) AS technologies
    FROM technologies
    WHERE hostname = t.hostname
) x ON true
LEFT JOIN LATERAL (
    SELECT * FROM http_probes
    WHERE hostname = t.hostname
    ORDER BY created_at DESC
    LIMIT 1
) h ON true
ORDER BY t.created_at_key DESC, t.hostname DESC`

// afterCursor returns the condition for targets that follow the cursor, which
// is the last target's "created_at|hostname".
func afterCursor(cursor string, args *sqlArgs) (string, error) {
	invalid := errors.New("invalid cursor")
	key, hostname, ok := strings.Cut(cursor, "|")
	if !ok || !isText(hostname) {
		return "", invalid
	}
	if key != "-infinity" {
		if _, err := time.Parse("2006-01-02 15:04:05", key); err != nil { // also accepts fractions
			return "", invalid
		}
	}
	return fmt.Sprintf("(%s, t.hostname) < (%s::text::timestamp, %s)",
		createdAtKey, args.add(key), args.add(hostname)), nil
}

// listTargets returns one page of targets. Query parameters: q (search), tz
// (timezone of dates in q), limit (rows per page), and cursor (next_cursor of a page).
func (s *server) listTargets(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	loc, err := time.LoadLocation(params.Get("tz")) // "" is UTC
	if err != nil {
		writeError(w, http.StatusBadRequest, "unknown timezone")
		return
	}
	limit, err := parseLimit(params.Get("limit"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var args sqlArgs
	conditions := []string{"true"}
	search, err := searchCondition(params.Get("q"), loc, &args)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if search != "" {
		conditions = append(conditions, search)
	}
	if cursor := params.Get("cursor"); cursor != "" {
		condition, err := afterCursor(cursor, &args)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		conditions = append(conditions, condition)
	}
	where := strings.Join(conditions, " AND ")

	// Cancels the query in PostgreSQL if it is slow or the browser gave up on it.
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()

	// One extra row tells whether there is a next page. CacheDescribe makes
	// PostgreSQL plan for the actual search terms rather than reuse a generic plan.
	query := fmt.Sprintf(listTargetsQuery, createdAtKey, where, limit+1)
	rows, _ := s.db.Query(ctx, query, append([]any{pgx.QueryExecModeCacheDescribe}, args...)...)
	targets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[targetDetails])
	if r.Context().Err() != nil {
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		writeError(w, http.StatusServiceUnavailable, "search took too long, try a more specific one")
		return
	}
	if err != nil {
		writeInternalError(w, "list targets", err, "could not load targets")
		return
	}

	page := targetPage{Items: targets}
	if len(targets) > limit {
		page.Items = targets[:limit]
		last := page.Items[limit-1]
		page.NextCursor = last.CreatedAtKey + "|" + last.Hostname
	}
	// Compressed, a page is about a sixth of the size, which matters for remote access.
	w.Header().Set("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		compressed := gzip.NewWriter(w)
		defer compressed.Close()
		w = gzipResponse{w, compressed}
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *server) createTarget(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Hostname string `json:"hostname"`
	}
	if !readJSON(w, r, &body, maxRequestBody) {
		return
	}

	hostname, rootDomain, err := parseHostname(body.Hostname)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()

	t, err := s.addTarget(ctx, hostname, rootDomain)
	if errors.Is(err, errTargetExists) {
		writeError(w, http.StatusConflict, hostname+" is already a target")
		return
	}
	if err != nil {
		writeInternalError(w, "insert target", err, "could not save target")
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

var errTargetExists = errors.New("already a target")

// addTarget saves a target, whose names come from parseHostname, and has it probed. It
// returns errTargetExists if there is one already.
func (s *server) addTarget(ctx context.Context, hostname, rootDomain string) (target, error) {
	t := target{Hostname: hostname, RootDomain: rootDomain}
	err := s.db.QueryRow(ctx, `INSERT INTO targets (hostname, root_domain) VALUES ($1, $2)
		ON CONFLICT (hostname) DO NOTHING RETURNING created_at`, hostname, rootDomain).Scan(&t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, errTargetExists
	}
	if err != nil {
		return t, err
	}
	s.prober.clearRetries(hostname) // it may have been a target before
	s.prober.trigger()
	return t, nil
}

// removeTarget deletes a target along with its DNS records, HTTP probes,
// technologies and saved responses.
func (s *server) removeTarget(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()

	hostname := r.PathValue("hostname")
	var removed bool
	err := s.db.QueryRow(ctx, `
		WITH removed AS (DELETE FROM targets WHERE hostname = $1 RETURNING hostname),
		     records AS (DELETE FROM dns_records WHERE hostname IN (SELECT hostname FROM removed)),
		     probes AS (DELETE FROM http_probes WHERE hostname IN (SELECT hostname FROM removed)),
		     techs AS (DELETE FROM technologies WHERE hostname IN (SELECT hostname FROM removed))
		SELECT EXISTS (SELECT 1 FROM removed)`, hostname).Scan(&removed)
	if err != nil {
		writeInternalError(w, "remove target", err, "could not remove target")
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, hostname+" is not a target")
		return
	}
	s.prober.clearRetries(hostname)
	if err := s.prober.removeResponses(hostname); err != nil {
		log.Printf("remove responses of %s: %v", hostname, err) // the target itself is gone
	}
	w.WriteHeader(http.StatusNoContent)
}

// targetResponse returns the saved response of the target's latest HTTP probe.
func (s *server) targetResponse(w http.ResponseWriter, r *http.Request) {
	s.sendSavedResponse(w, r, "target", `SELECT COALESCE(raw_response_path, '') FROM http_probes
		WHERE hostname = $1 ORDER BY created_at DESC LIMIT 1`, r.PathValue("hostname"))
}

// gzipResponse compresses the body of a response.
type gzipResponse struct {
	http.ResponseWriter
	body io.Writer
}

func (g gzipResponse) Write(b []byte) (int, error) { return g.body.Write(b) }

// sendSavedResponse sends the response file whose path the query returns. The subject
// says in an error what the response belongs to.
func (s *server) sendSavedResponse(w http.ResponseWriter, r *http.Request, subject, query string, arg any) {
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()

	var path string
	err := s.db.QueryRow(ctx, query, arg).Scan(&path)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && path == "" {
		writeError(w, http.StatusNotFound, "no saved response for this "+subject)
		return
	}
	if err != nil {
		writeInternalError(w, "find raw response", err, "could not load response")
		return
	}

	file, err := openInside(s.prober.responseDir, path)
	if err != nil {
		log.Printf("open raw response: %v", err)
		writeError(w, http.StatusNotFound, "the saved response file is missing")
		return
	}
	defer file.Close()

	// The content comes from the target, so it must never render as a page here.
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	// Also answers Range requests: the page shows only the start of a large response.
	http.ServeContent(w, r, "", time.Time{}, file)
}

// openInside opens path only if it lies within dir.
func openInside(dir, path string) (*os.File, error) {
	dir, name, err := splitInside(dir, path)
	if err != nil {
		return nil, err
	}
	return os.OpenInRoot(dir, name)
}

// removeInside deletes the file at path only if it lies within dir.
func removeInside(dir, path string) error {
	dir, name, err := splitInside(dir, path)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Remove(name)
}

// splitInside returns dir as an absolute path, and path relative to it.
func splitInside(dir, path string) (absDir, name string, err error) {
	absDir, err = filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	name, err = filepath.Rel(absDir, path)
	return absDir, name, err
}
