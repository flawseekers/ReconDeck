package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInside(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "responses")
	inside := filepath.Join(dir, "example.com", "https.http")
	outside := filepath.Join(base, "secret")
	if err := os.MkdirAll(filepath.Dir(inside), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{inside, outside} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	file, err := openInside(dir, inside)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if file, err := openInside(dir, outside); err == nil {
		file.Close()
		t.Error("openInside opened a file outside the directory")
	}

	if err := removeInside(dir, outside); err == nil {
		t.Error("removeInside accepted a path outside the directory")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("the file outside the directory is gone: %v", err)
	}
	if err := removeInside(dir, inside); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(inside); !os.IsNotExist(err) {
		t.Errorf("the file inside the directory still exists: %v", err)
	}
}

func TestAfterCursor(t *testing.T) {
	for _, tt := range []struct {
		cursor string
		ok     bool
	}{
		{"2026-12-28 06:26:06.254048|a.example.com", true},
		{"-infinity|a.example.com", true},
		{"yesterday|a.example.com", false},
		{"|a.example.com", false},
		{"2026-12-28 06:26:06", false},
		{"2026-12-28 06:26:06|a\x00", false},
	} {
		var args sqlArgs
		condition, err := afterCursor(tt.cursor, &args)
		if (err == nil) != tt.ok {
			t.Errorf("afterCursor(%q) error = %v", tt.cursor, err)
		}
		if err == nil && (args[len(args)-1] != "a.example.com" || strings.Contains(condition, "a.example.com")) {
			t.Errorf("afterCursor(%q) = %q, %q", tt.cursor, condition, args)
		}
	}
}

func TestParseLimit(t *testing.T) {
	for value, want := range map[string]int{"": 100, "100": 100, "500": 500, "1000": 1000} {
		if got, err := parseLimit(value); err != nil || got != want {
			t.Errorf("parseLimit(%q) = %d, %v; want %d", value, got, err, want)
		}
	}
	for _, value := range []string{"0", "-1", "50", "1001", "100; DROP TABLE targets", "all"} {
		if got, err := parseLimit(value); err == nil {
			t.Errorf("parseLimit(%q) = %d; want error", value, got)
		}
	}
}
