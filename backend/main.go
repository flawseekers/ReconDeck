package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/term"
)

const (
	queryTimeout   = 5 * time.Second
	maxRequestBody = 4096 // enough for any request but a batch of URLs

	// Relative to backend/, where the server is run.
	frontendDir    = "../frontend/dist"
	responseDir    = "../data/responses"
	sessionKeyFile = "../data/session.key"
)

type server struct {
	db     *pgxpool.Pool
	prober *prober
	auth   *auth
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch {
	case len(os.Args) == 1:
		err = runServer(ctx)
	case len(os.Args) == 3 && os.Args[1] == "set-password":
		err = runSetPassword(ctx, os.Args[2])
	default:
		err = errors.New("usage: recondeck [set-password <username>]")
	}
	if err != nil {
		log.Fatal(err)
	}
}

func openDB(ctx context.Context) (*pgxpool.Pool, error) {
	// The default matches docker-compose.yml.
	dbURL := cmp.Or(os.Getenv("DATABASE_URL"), "postgres://recondeck:recondeck@127.0.0.1:5432/recondeck")
	db, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return nil, fmt.Errorf("database config: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	if err := db.Ping(pingCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("database connection: %w", err)
	}
	return db, nil
}

// runSetPassword reads the password from the terminal, or from piped input.
func runSetPassword(ctx context.Context, username string) error {
	db, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	var password []byte
	if stdin := int(os.Stdin.Fd()); term.IsTerminal(stdin) {
		fmt.Printf("New password for %s (%d to %d characters): ", username, minPasswordLength, maxPasswordLength)
		password, err = term.ReadPassword(stdin)
		fmt.Println()
	} else {
		password, err = io.ReadAll(io.LimitReader(os.Stdin, 1024))
		password = bytes.TrimRight(password, "\r\n")
	}
	if err != nil {
		return err
	}
	if err := setPassword(ctx, db, username, string(password)); err != nil {
		return err
	}
	fmt.Println("Password saved.")
	return nil
}

// runServer serves until ctx is canceled, then finishes open requests and stops probing.
func runServer(ctx context.Context) error {
	addr := cmp.Or(os.Getenv("ADDR"), "0.0.0.0:8080")

	if _, err := os.Stat(frontendDir + "/index.html"); err != nil {
		return fmt.Errorf("frontend build not found, run `npm run build` in frontend/: %w", err)
	}

	db, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	a, err := newAuth(db, sessionKeyFile)
	if err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	setupRequired, err := a.setupRequired(ctx)
	if err != nil {
		return fmt.Errorf("find users: %w", err)
	}
	if setupRequired {
		log.Print("no users yet, open the app to create the first account")
	}

	p, err := newProber(db, responseDir)
	if err != nil {
		return fmt.Errorf("prober: %w", err)
	}

	s := &server{db: db, prober: p, auth: a}
	srv := &http.Server{
		Handler:      s.routes(),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: time.Minute,
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	log.Printf("listening on http://%s", addr)

	probeCtx, stopProbing := context.WithCancel(ctx)
	var background sync.WaitGroup
	background.Go(func() { p.run(probeCtx) })
	defer background.Wait()
	defer stopProbing()

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(listener) }()
	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	log.Print("shutting down")
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	return srv.Shutdown(shutdownCtx)
}

// routes maps the API under /api/, named after its resources, and the frontend's pages.
func (s *server) routes() http.Handler {
	// New API routes go here, behind the login.
	api := http.NewServeMux()
	api.HandleFunc("GET /api/targets", s.listTargets)
	api.HandleFunc("POST /api/targets", s.createTarget)
	api.HandleFunc("DELETE /api/targets/{hostname}", s.removeTarget)
	api.HandleFunc("GET /api/targets/{hostname}/response", s.targetResponse)

	api.HandleFunc("GET /api/urls", s.listURLs)
	api.HandleFunc("POST /api/urls", s.submitURLs)
	api.HandleFunc("GET /api/urls/hostnames", s.listURLHostnames)
	api.HandleFunc("DELETE /api/urls/{id}", s.removeURL)
	api.HandleFunc("GET /api/urls/{id}/response", s.urlResponse)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/auth/setup", s.auth.setupStatus)
	mux.HandleFunc("POST /api/auth/setup", s.auth.setup)
	mux.HandleFunc("POST /api/auth/login", s.auth.login)
	mux.HandleFunc("POST /api/auth/logout", s.auth.logout)
	mux.HandleFunc("GET /api/auth/me", s.auth.me)
	mux.HandleFunc("GET /api/auth/api-key", s.auth.apiKey)
	mux.HandleFunc("POST /api/auth/api-key", s.auth.regenerateAPIKey)
	mux.HandleFunc("POST /api/auth/password", s.auth.changePassword)
	mux.Handle("/api/", s.auth.requireLogin(jsonErrors(api)))
	mux.Handle("/", servePages(frontendDir))

	// Without this, any website open in the browser could post to the API.
	return http.NewCrossOriginProtection().Handler(mux)
}

// jsonErrors makes a mux report unknown routes and methods like every other API error.
func jsonErrors(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		// Keeps the headers, such as Allow, but not the plain text.
		result := &statusRecorder{ResponseWriter: w}
		handler.ServeHTTP(result, r)
		writeError(w, result.status, strings.ToLower(http.StatusText(result.status)))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int)      { s.status = status }
func (s *statusRecorder) Write(b []byte) (int, error) { return len(b), nil }

// servePages serves the files in dir. Any other path is a page of the app, which picks
// the page itself (App.jsx), except for missing assets.
func servePages(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, err := http.Dir(dir).Open(path.Clean("/" + r.URL.Path))
		if err == nil {
			file.Close()
		}
		if err == nil || strings.HasPrefix(r.URL.Path, "/assets/") {
			files.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(dir, "index.html"))
	})
}

// readJSON decodes a request body of up to maxBytes into v. If it cannot, it responds with an
// error itself and returns false.
func readJSON(w http.ResponseWriter, r *http.Request, v any, maxBytes int64) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// writeInternalError logs an error and responds with a message that does not reveal it.
func writeInternalError(w http.ResponseWriter, action string, err error, message string) {
	log.Printf("%s: %v", action, err)
	writeError(w, http.StatusInternalServerError, message)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write response: %v", err)
	}
}
