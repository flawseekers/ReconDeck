package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

const (
	sessionCookie   = "recondeck_session"
	sessionDuration = 7 * 24 * time.Hour

	bcryptCost        = 12
	minPasswordLength = 12
	maxPasswordLength = 72 // bcrypt's limit, in bytes

	maxLoginAttempts = 10 // per client in each window
	loginWindow      = 15 * time.Minute
)

var (
	errNotLoggedIn   = errors.New("not logged in")
	errInvalidAPIKey = errors.New("invalid API key")
	usernamePattern  = regexp.MustCompile(`^[a-z0-9._@-]{1,64}$`)
)

// auth checks logins, sessions and API keys against the users table. A session is a signed
// cookie rather than a stored row, so it survives restarts without a table.
type auth struct {
	db        *pgxpool.Pool
	key       []byte // signs session cookies
	dummyHash []byte // compared when the user does not exist, to take equally long
	limiter   loginLimiter
}

func newAuth(db *pgxpool.Pool, keyFile string) (*auth, error) {
	key, err := loadSessionKey(keyFile)
	if err != nil {
		return nil, err
	}
	dummyHash, err := bcrypt.GenerateFromPassword([]byte(rand.Text()), bcryptCost)
	if err != nil {
		return nil, err
	}
	return &auth{db: db, key: key, dummyHash: dummyHash}, nil
}

// loadSessionKey reads the signing key, creating it on first use.
func loadSessionKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		key = make([]byte, 32)
		rand.Read(key) // never fails
		return key, os.WriteFile(path, key, 0o600)
	}
	if err == nil && len(key) < 32 {
		err = fmt.Errorf("%s is damaged; delete it to create a new one", path)
	}
	return key, err
}

// requireLogin lets only requests with a session or an API key through to next.
func (a *auth) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.authenticate(w, r); ok {
			next.ServeHTTP(w, r)
		}
	})
}

// authenticate returns the username that the API key or session belongs to. If there is
// none, it responds with an error itself.
func (a *auth) authenticate(w http.ResponseWriter, r *http.Request) (username string, ok bool) {
	scheme, key, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	var err error
	if strings.EqualFold(scheme, "Bearer") {
		username, err = a.apiKeyUser(r.Context(), key)
	} else {
		username, err = a.sessionUser(r)
	}
	switch {
	case err == nil:
		return username, true
	case errors.Is(err, errNotLoggedIn), errors.Is(err, errInvalidAPIKey):
		writeError(w, http.StatusUnauthorized, err.Error())
	case r.Context().Err() == nil:
		writeInternalError(w, "check session", err, "could not check the login")
	}
	return "", false
}

func (a *auth) apiKeyUser(ctx context.Context, key string) (username string, err error) {
	key = strings.TrimSpace(key)
	if key == "" || !isText(key) {
		return "", errInvalidAPIKey
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	err = a.db.QueryRow(ctx, `SELECT username FROM users WHERE api_key = $1`, key).Scan(&username)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errInvalidAPIKey
	}
	return username, err
}

func (a *auth) sessionUser(r *http.Request) (string, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return "", errNotLoggedIn
	}
	userID, fingerprint, ok := a.verifySession(cookie.Value, time.Now())
	if !ok {
		return "", errNotLoggedIn
	}

	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	var username, hash string
	err = a.db.QueryRow(ctx, `SELECT username, password_hash FROM users WHERE id = $1`, userID).Scan(&username, &hash)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && fingerprint != hashFingerprint(hash) {
		return "", errNotLoggedIn // the user is gone or has a new password
	}
	return username, err
}

// signSession returns "user ID.expiry.password fingerprint.signature".
func (a *auth) signSession(userID, passwordHash string, expires time.Time) string {
	payload := fmt.Sprintf("%s.%d.%s", userID, expires.Unix(), hashFingerprint(passwordHash))
	return payload + "." + a.signature(payload)
}

func (a *auth) verifySession(value string, now time.Time) (userID, fingerprint string, ok bool) {
	separator := strings.LastIndex(value, ".")
	if separator < 0 || !hmac.Equal([]byte(value[separator+1:]), []byte(a.signature(value[:separator]))) {
		return "", "", false
	}
	parts := strings.Split(value[:separator], ".") // trusted from here on
	if len(parts) != 3 {
		return "", "", false
	}
	expires, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || now.Unix() >= expires {
		return "", "", false
	}
	return parts[0], parts[2], true
}

func (a *auth) signature(payload string) string {
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// hashFingerprint ties a session to a password, so changing it ends the session.
func hashFingerprint(passwordHash string) string {
	sum := sha256.Sum256([]byte(passwordHash))
	return hex.EncodeToString(sum[:8])
}

func (a *auth) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body, maxRequestBody) {
		return
	}
	client := clientNetwork(r.RemoteAddr)
	if !a.limiter.allow(client, time.Now()) {
		writeError(w, http.StatusTooManyRequests, "too many attempts, try again in 15 minutes")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	username := normalizeUsername(body.Username)
	userID, hash := "", string(a.dummyHash)
	if usernamePattern.MatchString(username) {
		err := a.db.QueryRow(ctx, `SELECT id::text, password_hash FROM users WHERE username = $1`, username).Scan(&userID, &hash)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			writeInternalError(w, "find user", err, "could not log in")
			return
		}
	}
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(body.Password))
	if err != nil || userID == "" {
		log.Printf("failed login from %s", client)
		writeError(w, http.StatusUnauthorized, "wrong username or password")
		return
	}

	a.limiter.reset(client)
	a.startSession(w, r, userID, hash)
	writeJSON(w, http.StatusOK, map[string]string{"username": username})
}

func (a *auth) logout(w http.ResponseWriter, r *http.Request) {
	setSessionCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

// me tells the frontend who is logged in.
func (a *auth) me(w http.ResponseWriter, r *http.Request) {
	if username, ok := a.authenticate(w, r); ok {
		writeJSON(w, http.StatusOK, map[string]string{"username": username})
	}
}

// startSession logs the user in for sessionDuration.
func (a *auth) startSession(w http.ResponseWriter, r *http.Request, userID, passwordHash string) {
	value := a.signSession(userID, passwordHash, time.Now().Add(sessionDuration))
	setSessionCookie(w, r, value, int(sessionDuration.Seconds()))
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		// Browsers drop Secure cookies on plain HTTP, which is the default setup.
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

func normalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

// hashCredentials checks a new username and password, and returns the username as it is
// saved and the hash of the password.
func hashCredentials(username, password string) (normalized, hash string, err error) {
	username = normalizeUsername(username)
	if !usernamePattern.MatchString(username) {
		return "", "", errors.New("username must be 1 to 64 letters, digits or . _ @ -")
	}
	if len(password) < minPasswordLength || len(password) > maxPasswordLength {
		return "", "", fmt.Errorf("password must be %d to %d characters", minPasswordLength, maxPasswordLength)
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	return username, string(hashed), err
}

// setPassword creates the user, or changes the password of an existing one.
func setPassword(ctx context.Context, db *pgxpool.Pool, username, password string) error {
	username, hash, err := hashCredentials(username, password)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `INSERT INTO users (username, password_hash) VALUES ($1, $2)
		ON CONFLICT (username) DO UPDATE
		SET password_hash = EXCLUDED.password_hash, updated_at = CURRENT_TIMESTAMP`, username, hash)
	return err
}

// loginLimiter counts login attempts per client. All counts start over at the
// end of a window, which also keeps the map small.
type loginLimiter struct {
	mu       sync.Mutex
	attempts map[netip.Prefix]int
	resetAt  time.Time
}

func (l *loginLimiter) allow(client netip.Prefix, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.After(l.resetAt) {
		l.attempts = map[netip.Prefix]int{}
		l.resetAt = now.Add(loginWindow)
	}
	if l.attempts[client] >= maxLoginAttempts {
		return false
	}
	l.attempts[client]++ // before the password check, so parallel guesses count too
	return true
}

func (l *loginLimiter) reset(client netip.Prefix) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, client)
}

// clientNetwork returns the client's address, or its /64 network for IPv6, where
// one device can use any number of addresses.
func clientNetwork(remoteAddr string) netip.Prefix {
	addrPort, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return netip.Prefix{} // unknown clients share one limit
	}
	addr := addrPort.Addr().Unmap().WithZone("")
	bits := 32
	if addr.Is6() {
		bits = 64
	}
	prefix, _ := addr.Prefix(bits)
	return prefix
}
