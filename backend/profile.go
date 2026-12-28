package main

import (
	"context"
	"crypto/rand"
	"log"
	"net/http"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// apiKey returns the user's API key, which is empty if they have none, such as after
// `set-password` created the account.
func (a *auth) apiKey(w http.ResponseWriter, r *http.Request) {
	username, ok := a.authenticate(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	var key string
	err := a.db.QueryRow(ctx, `SELECT COALESCE(api_key, '') FROM users WHERE username = $1`, username).Scan(&key)
	if err != nil {
		writeInternalError(w, "find API key", err, "could not load the API key")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"api_key": key})
}

// regenerateAPIKey replaces the user's API key.
func (a *auth) regenerateAPIKey(w http.ResponseWriter, r *http.Request) {
	username, ok := a.authenticate(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	var key string
	err := a.db.QueryRow(ctx, `UPDATE users SET api_key = $2, updated_at = CURRENT_TIMESTAMP
		WHERE username = $1 RETURNING api_key`, username, rand.Text()).Scan(&key)
	if err != nil {
		writeInternalError(w, "save API key", err, "could not regenerate the API key")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"api_key": key})
}

// changePassword ends all sessions of the user and starts a new one for this client.
func (a *auth) changePassword(w http.ResponseWriter, r *http.Request) {
	username, ok := a.authenticate(w, r)
	if !ok {
		return
	}
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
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
	var userID, hash string
	err := a.db.QueryRow(ctx, `SELECT id::text, password_hash FROM users WHERE username = $1`, username).Scan(&userID, &hash)
	if err != nil {
		writeInternalError(w, "find user", err, "could not change the password")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(body.CurrentPassword)) != nil {
		log.Printf("failed password change from %s", client)
		// Not 401, which means that the session is over.
		writeError(w, http.StatusUnprocessableEntity, "wrong current password")
		return
	}
	a.limiter.reset(client)

	_, newHash, err := hashCredentials(username, body.NewPassword)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	_, err = a.db.Exec(ctx, `UPDATE users SET password_hash = $2, updated_at = CURRENT_TIMESTAMP WHERE id = $1`, userID, newHash)
	if err != nil {
		writeInternalError(w, "save password", err, "could not change the password")
		return
	}
	a.startSession(w, r, userID, newHash)
	w.WriteHeader(http.StatusNoContent)
}
