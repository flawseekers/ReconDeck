package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var urlSearchFields = map[string]bool{
	"host": true, "url": true, "status": true, "type": true, "size": true, "date": true,
}

type urlHostname struct {
	Hostname     string     `json:"hostname"`
	URLCount     int64      `json:"url_count"`
	ContentTypes []string   `json:"content_types"`
	StatusCodes  []int32    `json:"status_codes"`
	LastScanned  *time.Time `json:"last_scanned"`
}

type gatheredURL struct {
	ID                pgtype.UUID `json:"id"`
	Hostname          string      `json:"hostname"`
	URL               string      `json:"url"`
	StatusCode        *int32      `json:"status_code"`
	ContentType       *string     `json:"content_type"`
	ResponseSizeBytes *int64      `json:"response_size_bytes"`
	CreatedAt         *time.Time  `json:"created_at"`
	RawResponsePath   *string     `json:"raw_response_path"`
}

type rowPage[T any] struct {
	Items   []T  `json:"items"`
	HasMore bool `json:"has_more"` // whether there is a next page
}

// listURLHostnames returns one row per hostname with gathered URLs, the most recently
// scanned first. The q parameter limits them to hostnames that contain it.
func (s *server) listURLHostnames(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if !isText(q) {
		writeError(w, http.StatusBadRequest, "invalid search")
		return
	}
	writeRowPage[urlHostname](s, w, r, `
		SELECT hostname, count(*),
		       COALESCE(array_agg(DISTINCT content_type) FILTER (WHERE content_type IS NOT NULL), '{}'),
		       COALESCE(array_agg(DISTINCT status_code) FILTER (WHERE status_code IS NOT NULL), '{}'),
		       max(created_at) AS last_scanned
		FROM discovered_urls
		WHERE hostname ILIKE $1
		GROUP BY hostname
		ORDER BY last_scanned DESC NULLS LAST, hostname`, "%"+likeEscaper.Replace(q)+"%")
}

// listURLs returns gathered URLs. Query parameters: hostname (all if empty), q (search),
// tz (timezone of dates in q), sort (a column) and order (asc or desc); by default the
// newest come first.
func (s *server) listURLs(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	orderBy, err := urlOrder(params.Get("sort"), params.Get("order"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	loc, err := time.LoadLocation(params.Get("tz")) // "" is UTC
	if err != nil {
		writeError(w, http.StatusBadRequest, "unknown timezone")
		return
	}
	var args sqlArgs
	where, err := urlSearchCondition(params.Get("q"), loc, &args)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if hostname := params.Get("hostname"); hostname != "" {
		if !isText(hostname) {
			writeError(w, http.StatusBadRequest, "invalid hostname")
			return
		}
		where += " AND hostname = " + args.add(hostname)
	}
	writeRowPage[gatheredURL](s, w, r, `
		SELECT id, hostname, url, status_code, content_type, response_size_bytes, created_at, raw_response_path
		FROM discovered_urls
		WHERE `+where+`
		ORDER BY `+orderBy, args...)
}

// urlSearchCondition turns a search into an SQL condition on discovered_urls, "true" if
// it is empty. As for targets, every term must match a column. Unlike there, short terms
// also match anywhere, because every URL starts the same.
func urlSearchCondition(search string, loc *time.Location, args *sqlArgs) (string, error) {
	terms, err := parseSearch(search, urlSearchFields)
	if err != nil {
		return "", err
	}
	condition := "true"
	for _, term := range terms {
		matches := []string{"false"} // e.g. status:abc
		pattern := "%" + likeEscaper.Replace(term.text) + "%"
		if term.in("host") {
			matches = append(matches, "hostname ILIKE "+args.add(pattern))
		}
		if term.in("url") {
			matches = append(matches, "url ILIKE "+args.add(pattern))
		}
		matches = append(matches, responseConditions(term, pattern, args)...)
		if from, to, ok := dateRange(term.text, loc); ok && term.in("date") {
			matches = append(matches, fmt.Sprintf("(created_at >= %s AND created_at < %s)", args.add(from), args.add(to)))
		}
		condition += " AND (" + strings.Join(matches, " OR ") + ")"
	}
	return condition, nil
}

// urlOrder returns the ORDER BY expressions for a column and direction. The id makes
// the order of equal values stable, so that pages do not overlap.
func urlOrder(column, order string) (string, error) {
	column, order = cmp.Or(column, "created_at"), cmp.Or(order, "desc")
	switch column {
	case "hostname", "url", "status_code", "content_type", "response_size_bytes", "created_at":
	default:
		return "", errors.New("invalid sort column")
	}
	if order != "asc" && order != "desc" {
		return "", errors.New("order must be asc or desc")
	}
	return column + " " + order + " NULLS LAST, id", nil
}

// writeRowPage runs a query and responds with the page of its rows that the limit (rows
// per page) and page (counted from 0) parameters select.
func writeRowPage[T any](s *server, w http.ResponseWriter, r *http.Request, query string, args ...any) {
	params := r.URL.Query()
	limit, err := parseLimit(params.Get("limit"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	page := 0
	if value := params.Get("page"); value != "" {
		if page, err = strconv.Atoi(value); err != nil || page < 0 || page > 1_000_000 {
			writeError(w, http.StatusBadRequest, "invalid page")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()

	// One extra row tells whether there is a next page.
	query += " LIMIT " + strconv.Itoa(limit+1) + " OFFSET " + strconv.Itoa(page*limit)
	result, _ := s.db.Query(ctx, query, args...) // CollectRows reports the error
	rows, err := pgx.CollectRows(result, pgx.RowToStructByPos[T])
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		writeInternalError(w, "list gathered URLs", err, "could not load URLs")
		return
	}
	hasMore := len(rows) > limit
	writeJSON(w, http.StatusOK, rowPage[T]{Items: rows[:min(len(rows), limit)], HasMore: hasMore})
}

// urlResponse returns the saved response of a gathered URL.
func (s *server) urlResponse(w http.ResponseWriter, r *http.Request) {
	id, ok := urlID(w, r)
	if !ok {
		return
	}
	s.sendSavedResponse(w, r, "URL", `SELECT COALESCE(raw_response_path, '') FROM discovered_urls WHERE id = $1`, id)
}

// removeURL deletes a gathered URL along with its saved response.
func (s *server) removeURL(w http.ResponseWriter, r *http.Request) {
	id, ok := urlID(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()

	var path string
	err := s.db.QueryRow(ctx, `DELETE FROM discovered_urls WHERE id = $1
		RETURNING COALESCE(raw_response_path, '')`, id).Scan(&path)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such URL")
		return
	}
	if err != nil {
		writeInternalError(w, "remove URL", err, "could not remove URL")
		return
	}
	if path != "" {
		if err := removeInside(s.prober.responseDir, path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("remove response of a URL: %v", err) // the URL itself is gone
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// urlID returns the ID in the request path. If it is invalid, it responds with an
// error itself and returns false.
func urlID(w http.ResponseWriter, r *http.Request) (id pgtype.UUID, ok bool) {
	if err := id.Scan(r.PathValue("id")); err != nil {
		writeError(w, http.StatusNotFound, "no such URL")
		return id, false
	}
	return id, true
}
