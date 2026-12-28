package main

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the browser's timezone must resolve on any host
	"unicode/utf8"
)

const (
	maxSearchLength = 200
	maxSearchTerms  = 8

	// Must match the expression in targets_created_at_idx (db/schema.sql).
	createdAtKey = "COALESCE(created_at, '-infinity')"
)

var (
	searchFields = map[string]bool{
		"host": true, "root": true, "dns": true, "status": true,
		"type": true, "title": true, "size": true, "date": true, "tech": true,
	}

	// The table shows "6.8 KB" and "2026-12-28 13:26"; keep each as one term.
	spacedSize = regexp.MustCompile(`(?i)(\d)\s+([km]?b)(\s|$)`)
	spacedDate = regexp.MustCompile(`(\d{4}-\d{2}-\d{2})\s+(\d{2}:\d{2})(\s|$)`)

	statusTerm = regexp.MustCompile(`(?i)^([1-5]\d{0,2})x{0,2}$`)
	sizeTerm   = regexp.MustCompile(`(?i)^(\d{1,12})(\.\d)?([km]?b)?$`)

	likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
)

// sqlArgs collects query arguments and returns their placeholders.
type sqlArgs []any

func (a *sqlArgs) add(value any) string {
	*a = append(*a, value)
	return "$" + strconv.Itoa(len(*a))
}

type searchTerm struct {
	field string // the column named by a prefix, or ""
	text  string
}

// in reports whether the term applies to a column.
func (t searchTerm) in(field string) bool { return t.field == "" || t.field == field }

// parseSearch splits a search into terms. Only prefixes in fields name a column.
func parseSearch(search string, fields map[string]bool) ([]searchTerm, error) {
	if utf8.RuneCountInString(search) > maxSearchLength {
		return nil, fmt.Errorf("search is limited to %d characters", maxSearchLength)
	}
	if !isText(search) {
		return nil, errors.New("search contains invalid characters")
	}
	search = spacedSize.ReplaceAllString(search, "$1$2$3")
	search = spacedDate.ReplaceAllString(search, "${1}T$2$3")
	words := strings.Fields(search)
	if len(words) > maxSearchTerms {
		return nil, fmt.Errorf("search is limited to %d words", maxSearchTerms)
	}

	var terms []searchTerm
	for _, word := range words {
		term := searchTerm{text: word}
		if name, value, ok := strings.Cut(word, ":"); ok && fields[strings.ToLower(name)] {
			if value == "" {
				continue // the user is still typing the value
			}
			term = searchTerm{strings.ToLower(name), value}
		}
		terms = append(terms, term)
	}
	return terms, nil
}

// searchCondition turns a search into an SQL condition on targets t, or "" if it
// is empty. Every term must match some displayed column, or the one named by a
// prefix (status:404).
func searchCondition(search string, loc *time.Location, args *sqlArgs) (string, error) {
	terms, err := parseSearch(search, searchFields)
	if err != nil || len(terms) == 0 {
		return "", err
	}
	var matches []string
	for _, term := range terms {
		matches = append(matches, "("+matchTerm(term, loc, args)+")")
	}
	// One set, not one condition per term: with several, PostgreSQL can pick a
	// plan that repeats a term's whole search for every row.
	return "t.hostname IN (" + strings.Join(matches, " INTERSECT ") + ")", nil
}

// matchTerm returns a query for the hostnames that match one term.
func matchTerm(term searchTerm, loc *time.Location, args *sqlArgs) string {
	// The trigram indexes need three characters to find text in the middle of a
	// value, so shorter terms match from the start.
	pattern := likeEscaper.Replace(term.text) + "%"
	if utf8.RuneCountInString(term.text) >= 3 {
		pattern = "%" + pattern
	}

	var targets, records, technologies, probes []string
	if term.in("host") {
		targets = append(targets, "hostname ILIKE "+args.add(pattern))
	}
	if term.in("root") {
		targets = append(targets, "root_domain ILIKE "+args.add(pattern))
	}
	if from, to, ok := dateRange(term.text, loc); ok && term.in("date") {
		targets = append(targets, fmt.Sprintf("(%[1]s >= %[2]s AND %[1]s < %[3]s)", createdAtKey, args.add(from), args.add(to)))
	}
	if term.in("dns") {
		records = append(records,
			"record_type = "+args.add(strings.ToUpper(term.text)),
			"record_value ILIKE "+args.add(pattern))
	}
	if term.in("tech") {
		technologies = append(technologies,
			"name ILIKE "+args.add(pattern),
			"version ILIKE "+args.add(pattern))
	}
	if term.field == "tech" {
		// Only on request: a plain "cdn" should not find every target behind a CDN.
		technologies = append(technologies, "category ILIKE "+args.add(pattern))
	}
	if term.in("title") {
		probes = append(probes, "title ILIKE "+args.add(pattern))
	}
	probes = append(probes, responseConditions(term, pattern, args)...)

	var matches []string
	if len(targets) > 0 {
		matches = append(matches, "SELECT hostname FROM targets WHERE "+strings.Join(targets, " OR "))
	}
	if len(records) > 0 {
		matches = append(matches, "SELECT hostname FROM dns_records WHERE "+strings.Join(records, " OR "))
	}
	if len(technologies) > 0 {
		matches = append(matches, "SELECT hostname FROM technologies WHERE "+strings.Join(technologies, " OR "))
	}
	if len(probes) > 0 {
		// Only the latest probe is displayed, so only that one may match.
		matches = append(matches, "SELECT hostname FROM http_probes p WHERE ("+strings.Join(probes, " OR ")+`)
			AND NOT EXISTS (SELECT 1 FROM http_probes n WHERE n.hostname = p.hostname AND n.created_at > p.created_at)`)
	}
	if len(matches) == 0 {
		return "SELECT hostname FROM targets WHERE false" // e.g. status:abc
	}
	return strings.Join(matches, " UNION ALL ")
}

// responseConditions returns the conditions for the columns that http_probes and
// discovered_urls share.
func responseConditions(term searchTerm, pattern string, args *sqlArgs) []string {
	var conditions []string
	if term.in("type") {
		conditions = append(conditions, "content_type ILIKE "+args.add(pattern))
	}
	if from, to, ok := statusRange(term.text); ok && term.in("status") {
		conditions = append(conditions, fmt.Sprintf("status_code BETWEEN %s AND %s", args.add(from), args.add(to)))
	}
	if from, to, ok := sizeRange(term.text); ok && term.in("size") {
		conditions = append(conditions, fmt.Sprintf("(response_size_bytes >= %s AND response_size_bytes < %s)", args.add(from), args.add(to)))
	}
	return conditions
}

// isText reports whether PostgreSQL accepts the string as text.
func isText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// statusRange parses "404", "40" or "4xx" into an inclusive range.
func statusRange(term string) (from, to int, ok bool) {
	match := statusTerm.FindStringSubmatch(term)
	if match == nil || len(term) > 3 {
		return 0, 0, false
	}
	from, _ = strconv.Atoi(match[1])
	to = from
	for range 3 - len(match[1]) {
		from, to = from*10, to*10+9
	}
	return from, to, true
}

// sizeRange parses "6947", "6.8KB" or "6KB" into the byte sizes the table
// displays that way. The upper bound is exclusive.
func sizeRange(term string) (from, to int64, ok bool) {
	match := sizeTerm.FindStringSubmatch(term)
	if match == nil {
		return 0, 0, false
	}
	value, _ := strconv.ParseFloat(match[1]+match[2], 64)
	unit := 1.0
	switch strings.ToUpper(match[3]) {
	case "KB":
		unit = 1 << 10
	case "MB":
		unit = 1 << 20
	default:
		return int64(value), int64(value) + 1, match[2] == ""
	}
	// Displayed sizes are rounded to one decimal.
	step := 1.0
	if match[2] != "" {
		step = 0.1
	}
	lower := math.Ceil((value - 0.05) * unit)
	upper := math.Ceil((value + step - 0.05) * unit)
	return int64(lower), int64(upper), true
}

// dateRange parses a year, month, day or minute in loc into a UTC range.
func dateRange(term string, loc *time.Location) (from, to time.Time, ok bool) {
	for _, format := range []struct {
		layout string
		end    func(time.Time) time.Time
	}{
		{"2006", func(t time.Time) time.Time { return t.AddDate(1, 0, 0) }},
		{"2006-01", func(t time.Time) time.Time { return t.AddDate(0, 1, 0) }},
		{"2006-01-02", func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }},
		{"2006-01-02T15:04", func(t time.Time) time.Time { return t.Add(time.Minute) }},
	} {
		if t, err := time.ParseInLocation(format.layout, term, loc); err == nil {
			return t.UTC(), format.end(t).UTC(), true
		}
	}
	return time.Time{}, time.Time{}, false
}
