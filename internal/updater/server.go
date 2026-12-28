// Package updater is the updater: a small server beside The Ark in Docker Compose that holds
// the Docker socket, and that replaces the containers when the API asks it to, with a token.
//
// An update runs in a container of its own that sees the Compose files and the env file at the
// paths they have on the machine. It is Apply, and Docker is what starts it.
package updater

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/semver"
	"github.com/lein3000zzz/the-ark/internal/updater/protocol"
)

const (
	// MinTokenLength is the length of the shortest token that the updater takes.
	MinTokenLength = 32

	maxRequest = 1024

	// launchTimeout is under what the API waits for.
	launchTimeout = 20 * time.Second
	lookTimeout   = 5 * time.Second
)

var errRunning = errors.New("an update is running already")

// Launcher starts updates that run by themselves.
type Launcher interface {
	Launch(ctx context.Context, version string) error
	// Running says whether one is at work.
	Running(ctx context.Context) (bool, error)
}

// ServerOptions is what a Server needs.
type ServerOptions struct {
	Token    string
	Launcher Launcher
	State    State
	Log      logging.Logger
}

// Server takes the API's requests, one update at a time.
type Server struct {
	token    [sha256.Size]byte
	launcher Launcher
	state    State
	log      logging.Logger

	// mu is held for as long as it takes to start an update, so that there is never a second.
	mu sync.Mutex
}

// NewServer returns a Server, unless the token is too short.
func NewServer(opts ServerOptions) (*Server, error) {
	if len(opts.Token) < MinTokenLength {
		return nil, fmt.Errorf("must be at least %d characters, make one with: openssl rand -hex 32", MinTokenLength)
	}

	return &Server{
		token: sha256.Sum256([]byte(opts.Token)), launcher: opts.Launcher, state: opts.State, log: opts.Log,
	}, nil
}

// Handler serves the paths of the protocol.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET "+protocol.PathHealth, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("GET "+protocol.PathStatus, s.authorized(s.serveStatus))
	mux.HandleFunc("POST "+protocol.PathApply, s.authorized(s.serveApply))

	return mux
}

func (s *Server) authorized(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		// Hashes have the same length, so the comparison does not tell how long the token is.
		given := sha256.Sum256([]byte(token))

		if subtle.ConstantTimeCompare(given[:], s.token[:]) != 1 || !ok {
			s.log.Warn(r.Context(), "refused a request without the right token", "path", r.URL.Path, "remote", r.RemoteAddr)
			answer(w, http.StatusUnauthorized, protocol.Failure{Error: "this is not the updater's token"})

			return
		}

		next(w, r)
	}
}

func (s *Server) serveStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	status, err := s.current(r.Context())
	if err != nil {
		s.log.Error(r.Context(), "cannot say how the update is going", logging.Err(err))
		answer(w, http.StatusInternalServerError, protocol.Failure{Error: err.Error()})

		return
	}

	answer(w, http.StatusOK, status)
}

func (s *Server) serveApply(w http.ResponseWriter, r *http.Request) {
	var request protocol.ApplyRequest

	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequest))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&request); err != nil || decoder.More() {
		answer(w, http.StatusBadRequest, protocol.Failure{Error: `the body must be like {"version": "1.2.3"}`})

		return
	}

	if _, ok := semver.Parse(request.Version); !ok {
		answer(w, http.StatusBadRequest, protocol.Failure{Error: "this is not a version, such as 1.2.3"})

		return
	}

	// An API that does not wait for the answer has asked all the same.
	status, err := s.start(context.WithoutCancel(r.Context()), request.Version)

	switch {
	case errors.Is(err, errRunning):
		answer(w, http.StatusConflict, protocol.Failure{Error: err.Error()})
	case err != nil:
		s.log.Error(r.Context(), "cannot start the update", "version", request.Version, logging.Err(err))
		answer(w, http.StatusInternalServerError, protocol.Failure{Error: err.Error()})
	default:
		s.log.Info(r.Context(), "started an update", "version", request.Version)
		answer(w, http.StatusAccepted, status)
	}
}

// current returns the latest update. One that is over without having said how it ended has
// failed. The caller holds the lock.
func (s *Server) current(ctx context.Context) (protocol.Status, error) {
	status, err := s.state.Load()
	if err != nil || status.State != protocol.StateRunning {
		return status, err
	}

	ctx, cancel := context.WithTimeout(ctx, lookTimeout)
	defer cancel()

	running, err := s.launcher.Running(ctx)
	if err != nil {
		return protocol.Status{}, err
	}

	if running {
		return status, nil
	}

	// It may have ended just before the look.
	status, err = s.state.Load()
	if err != nil || status.State != protocol.StateRunning {
		return status, err
	}

	status.State, status.FinishedAt = protocol.StateFailed, time.Now().UTC()
	status.Message = "The update was cut off, so nobody knows how far it got. Look at the containers on the machine"

	return status, s.state.Save(status)
}

func (s *Server) start(ctx context.Context, version string) (protocol.Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, launchTimeout)
	defer cancel()

	before, err := s.current(ctx)
	if err != nil {
		return protocol.Status{}, err
	}

	if before.State == protocol.StateRunning {
		return protocol.Status{}, errRunning
	}

	status := protocol.Status{
		State: protocol.StateRunning, TargetVersion: version, StartedAt: time.Now().UTC(), Message: "Starting the update",
	}
	if err := s.state.Save(status); err != nil {
		return protocol.Status{}, err
	}

	if err := s.launcher.Launch(ctx, version); err != nil {
		// Nothing has happened, so what is known is still the update before.
		return protocol.Status{}, errors.Join(err, s.state.Save(before))
	}

	return status, nil
}

func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
