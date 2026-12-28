package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProfile(t *testing.T) {
	db := testDB(t)
	handler := (&server{db: db, auth: &auth{db: db, key: []byte("test key")}}).routes()
	var session []*http.Cookie
	send := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		for _, cookie := range session {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	apiKey := func(method string) string {
		t.Helper()
		w := send(method, "/api/auth/api-key", "")
		var body map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 {
			t.Fatalf("%s API key = %d %s", method, w.Code, w.Body)
		}
		return body["api_key"]
	}

	// Another user, without an API key, must stay as they are.
	if err := setPassword(t.Context(), db, "other", "other long password"); err != nil {
		t.Fatal(err)
	}
	if err := setPassword(t.Context(), db, "admin", "first long password"); err != nil {
		t.Fatal(err)
	}
	login := func(username, password string) *httptest.ResponseRecorder {
		return send("POST", "/api/auth/login", `{"username":"`+username+`","password":"`+password+`"}`)
	}
	session = login("admin", "first long password").Result().Cookies()

	if key := apiKey("GET"); key != "" {
		t.Errorf("API key = %q; want none", key)
	}
	first := apiKey("POST")
	second := apiKey("POST")
	if len(first) < 26 || first == second || apiKey("GET") != second {
		t.Errorf("API keys %q, then %q, now %q", first, second, apiKey("GET"))
	}

	for body, want := range map[string]int{
		`{`: 400,
		`{"current_password":"wrong","new_password":"second long password"}`: 422,
		`{"current_password":"first long password","new_password":"short"}`:  422,
	} {
		if w := send("POST", "/api/auth/password", body); w.Code != want {
			t.Errorf("change with %s = %d; want %d", body, w.Code, want)
		}
	}
	changed := send("POST", "/api/auth/password", `{"current_password":"first long password","new_password":"second long password"}`)
	if changed.Code != http.StatusNoContent {
		t.Fatalf("change = %d %s", changed.Code, changed.Body)
	}
	if w := send("GET", "/api/auth/me", ""); w.Code != 401 {
		t.Errorf("old session = %d; want 401", w.Code)
	}
	session = changed.Result().Cookies()
	if w := send("GET", "/api/auth/me", ""); w.Code != 200 {
		t.Errorf("new session = %d; want 200", w.Code)
	}
	if w := login("admin", "first long password"); w.Code != 401 {
		t.Errorf("login with the old password = %d; want 401", w.Code)
	}
	if w := login("admin", "second long password"); w.Code != 200 {
		t.Errorf("login with the new password = %d; want 200", w.Code)
	}

	session = login("other", "other long password").Result().Cookies()
	if key := apiKey("GET"); key != "" {
		t.Errorf("API key of another user = %q; want none", key)
	}

	// Guessing the current password is limited like logging in.
	for range maxLoginAttempts {
		send("POST", "/api/auth/password", `{"current_password":"wrong"}`)
	}
	if w := send("POST", "/api/auth/password", `{"current_password":"wrong"}`); w.Code != 429 {
		t.Errorf("change after too many attempts = %d; want 429", w.Code)
	}
}
