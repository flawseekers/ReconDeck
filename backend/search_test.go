package main

import (
	"strings"
	"testing"
	"time"
)

func TestSearchCondition(t *testing.T) {
	tests := []struct{ search, contains string }{
		{"  api   login ", ") INTERSECT ("},
		{"status:4xx", "status_code BETWEEN $1 AND $2"},
		{"status:abc", "WHERE false"},
		{"2606:4700::1", "hostname ILIKE"}, // not a field prefix
		{"6.8 KB", "response_size_bytes"},
		{"nginx", "FROM technologies WHERE name ILIKE"},
		{"tech:cms", "category ILIKE $3"},
		{"2026-12-28 13:26", "'-infinity') >= $3 AND COALESCE(created_at, '-infinity') < $4)"},
	}
	for _, tt := range tests {
		got, err := searchCondition(tt.search, time.UTC, &sqlArgs{})
		if err != nil || !strings.Contains(got, tt.contains) {
			t.Errorf("searchCondition(%q) = %q, %v", tt.search, got, err)
		}
	}
	for _, search := range []string{"", "  ", "status:"} {
		if got, err := searchCondition(search, time.UTC, &sqlArgs{}); got != "" || err != nil {
			t.Errorf("searchCondition(%q) = %q, %v; want none", search, got, err)
		}
	}
	for _, search := range []string{strings.Repeat("a", 201), "1 2 3 4 5 6 7 8 9", "a\x00b", "a\xff"} {
		if _, err := searchCondition(search, time.UTC, &sqlArgs{}); err == nil {
			t.Errorf("searchCondition(%q) succeeded; want error", search)
		}
	}

	if got, _ := searchCondition("cdn", time.UTC, &sqlArgs{}); strings.Contains(got, "category") {
		t.Errorf("a search without tech: matches categories: %q", got)
	}

	var args sqlArgs
	searchCondition(`title:50%_\ ab`, time.UTC, &args)
	if args[0] != `%50\%\_\\%` || args[1] != "ab%" {
		t.Errorf("patterns = %q", args)
	}
}

func TestStatusRange(t *testing.T) {
	for term, want := range map[string][2]int{"404": {404, 404}, "40": {400, 409}, "4": {400, 499}, "5XX": {500, 599}} {
		if from, to, ok := statusRange(term); !ok || from != want[0] || to != want[1] {
			t.Errorf("statusRange(%q) = %d, %d, %v", term, from, to, ok)
		}
	}
	for _, term := range []string{"", "x", "4040", "404x", "999", "4x4"} {
		if _, _, ok := statusRange(term); ok {
			t.Errorf("statusRange(%q) succeeded", term)
		}
	}
}

func TestSizeRange(t *testing.T) {
	for term, want := range map[string][2]int64{
		"577": {577, 578}, "577b": {577, 578},
		"6.8KB": {6912, 7015}, "6kb": {6093, 7117}, "5.0MB": {5190452, 5295309},
	} {
		if from, to, ok := sizeRange(term); !ok || from != want[0] || to != want[1] {
			t.Errorf("sizeRange(%q) = %d, %d, %v; want %v", term, from, to, ok, want)
		}
	}
	if _, _, ok := sizeRange("1.5"); ok {
		t.Error("sizeRange accepted a fraction of a byte")
	}
}

func TestDateRange(t *testing.T) {
	jakarta, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Fatal(err)
	}
	for term, want := range map[string][2]string{
		"2026":             {"2025-12-31T17:00:00Z", "2026-12-31T17:00:00Z"},
		"2026-12":          {"2026-11-30T17:00:00Z", "2026-12-31T17:00:00Z"},
		"2026-12-28":       {"2026-12-27T17:00:00Z", "2026-12-28T17:00:00Z"},
		"2026-12-28T13:26": {"2026-12-28T06:26:00Z", "2026-12-28T06:27:00Z"},
	} {
		from, to, ok := dateRange(term, jakarta)
		if !ok || from.Format(time.RFC3339) != want[0] || to.Format(time.RFC3339) != want[1] {
			t.Errorf("dateRange(%q) = %s, %s, %v", term, from, to, ok)
		}
	}
}
