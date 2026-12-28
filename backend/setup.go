package main

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

var errSetupDone = errors.New("setup is already complete, reload the page to log in")

// setupStatus tells the frontend whether to show the setup page.
func (a *auth) setupStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	required, err := a.setupRequired(ctx)
	if err != nil {
		writeInternalError(w, "find users", err, "could not check the setup")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"required": required})
}

// setupRequired reports whether there are no users yet.
func (a *auth) setupRequired(ctx context.Context) (required bool, err error) {
	err = a.db.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM users)`).Scan(&required)
	return required, err
}

// setup creates the first user and logs them in. It needs no login, so it must refuse
// once there is a user.
func (a *auth) setup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body, maxRequestBody) {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	// createFirstUser checks this too, but only after the slow password hash.
	required, err := a.setupRequired(ctx)
	if err != nil {
		writeInternalError(w, "find users", err, "could not create the account")
		return
	}
	if !required {
		writeError(w, http.StatusConflict, errSetupDone.Error())
		return
	}
	username, hash, err := hashCredentials(body.Username, body.Password)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	userID, err := a.createFirstUser(ctx, username, hash)
	if errors.Is(err, errSetupDone) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeInternalError(w, "create first user", err, "could not create the account")
		return
	}

	a.startSession(w, r, userID, hash)
	writeJSON(w, http.StatusCreated, map[string]string{"username": username})
}

// createFirstUser saves a user with a new API key, or returns errSetupDone if there is
// already a user.
func (a *auth) createFirstUser(ctx context.Context, username, hash string) (userID string, err error) {
	err = pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		// Keeps others from adding a user between the check and the insert.
		if _, err := tx.Exec(ctx, `LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `INSERT INTO users (username, password_hash, api_key)
			SELECT $1, $2, $3 WHERE NOT EXISTS (SELECT 1 FROM users)
			RETURNING id::text`, username, hash, rand.Text()).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errSetupDone
		}
		return err
	})
	return userID, err
}
