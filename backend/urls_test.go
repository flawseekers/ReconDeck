package main

import (
	"testing"
	"time"
)

func TestURLOrder(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"", ""}:       "created_at desc NULLS LAST, id",
		{"url", "asc"}: "url asc NULLS LAST, id",
	} {
		if got, err := urlOrder(in[0], in[1]); err != nil || got != want {
			t.Errorf("urlOrder(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range [][2]string{{"hostname; DROP TABLE users", "asc"}, {"url", "asc, id"}, {"URL", "asc"}} {
		if got, err := urlOrder(in[0], in[1]); err == nil {
			t.Errorf("urlOrder(%q) = %q; want error", in, got)
		}
	}
}

func TestURLSearchCondition(t *testing.T) {
	for search, want := range map[string]string{
		"":             "true",
		"status:":      "true",
		"status:4xx":   "true AND (false OR status_code BETWEEN $1 AND $2)",
		"status:abc":   "true AND (false)",
		"url:a type:b": "true AND (false OR url ILIKE $1) AND (false OR content_type ILIKE $2)",
		"dns:mx":       "true AND (false OR hostname ILIKE $1 OR url ILIKE $2 OR content_type ILIKE $3)", // only for targets
	} {
		if got, err := urlSearchCondition(search, time.UTC, &sqlArgs{}); err != nil || got != want {
			t.Errorf("urlSearchCondition(%q) = %q, %v; want %q", search, got, err, want)
		}
	}
	if _, err := urlSearchCondition("a\x00", time.UTC, &sqlArgs{}); err == nil {
		t.Error("urlSearchCondition accepted a NUL byte")
	}
}
