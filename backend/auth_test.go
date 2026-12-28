package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSession(t *testing.T) {
	a := &auth{key: []byte("test key")}
	now := time.Now()
	value := a.signSession("user-id", "hash", now.Add(time.Hour))

	userID, fingerprint, ok := a.verifySession(value, now)
	if !ok || userID != "user-id" || fingerprint != hashFingerprint("hash") {
		t.Errorf("verifySession = %q, %q, %v", userID, fingerprint, ok)
	}
	if _, _, ok := a.verifySession(value, now.Add(2*time.Hour)); ok {
		t.Error("accepted an expired session")
	}
	if _, _, ok := (&auth{key: []byte("other key")}).verifySession(value, now); ok {
		t.Error("accepted a session signed with another key")
	}
	for _, bad := range []string{"", ".", "a.b.c.d", strings.Replace(value, "user-id", "admin", 1), value + "x", value[:len(value)-1]} {
		if _, _, ok := a.verifySession(bad, now); ok {
			t.Errorf("accepted session %q", bad)
		}
	}
}

func TestLoadSessionKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "session.key")
	created, err := loadSessionKey(path)
	if err != nil || len(created) != 32 {
		t.Fatalf("created key of %d bytes, %v", len(created), err)
	}
	if loaded, err := loadSessionKey(path); err != nil || string(loaded) != string(created) {
		t.Errorf("the key changed when loaded again, %v", err)
	}
}

func TestLoginLimiter(t *testing.T) {
	var l loginLimiter
	now := time.Now()
	a, b := clientNetwork("192.0.2.1:1000"), clientNetwork("192.0.2.2:1000")
	for range maxLoginAttempts {
		if !l.allow(a, now) {
			t.Fatal("blocked too early")
		}
	}
	if l.allow(a, now) {
		t.Error("allowed too many attempts")
	}
	if !l.allow(b, now) {
		t.Error("blocked another client")
	}
	if !l.allow(a, now.Add(loginWindow+time.Second)) {
		t.Error("still blocked after the window")
	}
}

func TestClientNetwork(t *testing.T) {
	for addr, want := range map[string]string{
		"192.0.2.1:1000":          "192.0.2.1/32",
		"[::ffff:192.0.2.1]:1000": "192.0.2.1/32",
		"[2001:db8::1:2]:1000":    "2001:db8::/64",
		"[fe80::1%eth0]:1000":     "fe80::/64",
	} {
		if got := clientNetwork(addr).String(); got != want {
			t.Errorf("clientNetwork(%q) = %s; want %s", addr, got, want)
		}
	}
}

// Every API route except setup, login and logout must refuse anonymous requests, and
// so must unknown ones.
func TestRoutesRequireLogin(t *testing.T) {
	handler := (&server{auth: &auth{key: []byte("test key")}}).routes()
	for _, route := range []string{
		"GET /api/auth/me", "GET /api/auth/api-key", "POST /api/auth/api-key", "POST /api/auth/password",
		"GET /api/targets", "POST /api/targets",
		"GET /api/targets/example.com/response", "GET /api/unknown", "DELETE /api/targets", "DELETE /api/urls/x",
	} {
		method, path, _ := strings.Cut(route, " ")
		for _, cookie := range []string{"", "forged.9999999999.x.y"} {
			r := httptest.NewRequest(method, path, strings.NewReader("{}"))
			if cookie != "" {
				r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s with cookie %q = %d; want 401", route, cookie, w.Code)
			}
		}
	}
}
