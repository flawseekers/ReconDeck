package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestSetup(t *testing.T) {
	db := testDB(t)
	handler := (&server{db: db, auth: &auth{db: db, key: []byte("test key")}}).routes()
	send := func(method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	checkRequired := func(want bool) {
		t.Helper()
		w := send("GET", "/api/auth/setup", "")
		if got := strings.TrimSpace(w.Body.String()); w.Code != 200 || got != fmt.Sprintf(`{"required":%v}`, want) {
			t.Errorf("setup status = %d %s; want required %v", w.Code, got, want)
		}
	}

	checkRequired(true)
	for body, want := range map[string]int{
		`{`: 400,
		`{"username":"","password":"long enough password"}`:    422,
		`{"username":"a b","password":"long enough password"}`: 422,
		`{"username":"admin","password":"short"}`:              422,
	} {
		if w := send("POST", "/api/auth/setup", body); w.Code != want {
			t.Errorf("setup with %s = %d; want %d", body, w.Code, want)
		}
	}
	checkRequired(true)

	// Of several setups at the same time, only one may succeed.
	responses := make([]*httptest.ResponseRecorder, 5)
	var requests sync.WaitGroup
	for i := range responses {
		requests.Go(func() {
			responses[i] = send("POST", "/api/auth/setup", fmt.Sprintf(`{"username":" Admin%d ","password":"long enough password"}`, i))
		})
	}
	requests.Wait()
	var created *httptest.ResponseRecorder
	for _, w := range responses {
		switch {
		case w.Code == http.StatusCreated && created == nil:
			created = w
		case w.Code != http.StatusConflict:
			t.Errorf("another setup = %d %s; want 409", w.Code, w.Body)
		}
	}
	if created == nil {
		t.Fatal("no setup succeeded")
	}
	checkRequired(false)

	var users int
	var username, hash, apiKey string
	if err := db.QueryRow(t.Context(), `SELECT count(*) OVER (), username, password_hash, COALESCE(api_key, '') FROM users`).
		Scan(&users, &username, &hash, &apiKey); err != nil {
		t.Fatal(err)
	}
	if users != 1 || len(apiKey) < 26 || bcrypt.CompareHashAndPassword([]byte(hash), []byte("long enough password")) != nil {
		t.Errorf("saved %d users, an API key of %d characters, hash %q", users, len(apiKey), hash)
	}
	if got, want := strings.TrimSpace(created.Body.String()), fmt.Sprintf(`{"username":%q}`, username); got != want {
		t.Errorf("setup response = %s; want %s", got, want)
	}
	if w := send("GET", "/api/auth/me", "", created.Result().Cookies()...); w.Code != 200 {
		t.Errorf("not logged in after the setup: %d %s", w.Code, w.Body)
	}
}
