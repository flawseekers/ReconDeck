package main

import (
	"strings"
	"testing"
)

func TestParseHostname(t *testing.T) {
	valid := []struct{ input, hostname, root string }{
		{"example.com", "example.com", "example.com"},
		{"  API.Dev.Example.COM. ", "api.dev.example.com", "example.com"},
		{"www.example.co.uk", "www.example.co.uk", "example.co.uk"},
		{"user.github.io", "user.github.io", "user.github.io"},
		{"github.io", "github.io", "github.io"},
		{"www.bücher.de", "www.xn--bcher-kva.de", "xn--bcher-kva.de"},
		{"r3---sn.example.com", "r3---sn.example.com", "example.com"},
	}
	for _, tt := range valid {
		hostname, root, err := parseHostname(tt.input)
		if err != nil || hostname != tt.hostname || root != tt.root {
			t.Errorf("parseHostname(%q) = %q, %q, %v; want %q, %q", tt.input, hostname, root, err, tt.hostname, tt.root)
		}
	}

	invalid := []string{
		"", " ", ".", "localhost", "com", "co.uk", "192.168.1.1", "::1",
		"https://example.com", "example.com/path", "example.com:443",
		"exa mple.com", "a..example.com", ".example.com", "example.com..",
		"-a.example.com", "a-.example.com", "*.example.com", "a\x00.example.com",
		strings.Repeat("a", 64) + ".com",
		strings.Repeat("a.", 130) + "com",
	}
	for _, input := range invalid {
		if hostname, _, err := parseHostname(input); err == nil {
			t.Errorf("parseHostname(%q) = %q; want error", input, hostname)
		}
	}
}
