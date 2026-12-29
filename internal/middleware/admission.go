package middleware

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
)

const (
	// Public requests leave this many database connections to the dashboard.
	dashboardConnections = 2
	waitingPerTurn       = 32
	maxTurnWait          = time.Second
	busyRetryAfter       = "2"
)

// PublicAdmission bounds how many public requests are worked on at once.
// Requests that arrive faster than they are answered would otherwise pile up
// in front of the database, each holding memory, until the server has none
// left. A request beyond the limit waits briefly for a turn and is then asked
// to try again, which costs almost nothing.
//
// A turn covers database work only. Responses served from memory need none,
// and a request gives its turn up before it waits for its client or for
// another request.
type PublicAdmission struct {
	turns      chan struct{}
	waiting    atomic.Int64
	maxWaiting int64
	maxWait    time.Duration
}

// NewPublicAdmission sizes the limit for a pool of dbConnections.
func NewPublicAdmission(dbConnections int) *PublicAdmission {
	turns := max(1, dbConnections-dashboardConnections)
	return &PublicAdmission{
		turns:      make(chan struct{}, turns),
		maxWaiting: int64(turns * waitingPerTurn),
		maxWait:    maxTurnWait,
	}
}

func (a *PublicAdmission) acquire(ctx context.Context) bool {
	select {
	case a.turns <- struct{}{}:
		return true
	default:
	}
	defer a.waiting.Add(-1)
	if a.waiting.Add(1) > a.maxWaiting {
		return false
	}
	timer := time.NewTimer(a.maxWait)
	defer timer.Stop()
	select {
	case a.turns <- struct{}{}:
		return true
	case <-timer.C:
	case <-ctx.Done():
	}
	return false
}

type publicTurnKey struct{}

// publicTurn is used by the request's own goroutine only.
type publicTurn struct {
	admission *PublicAdmission
	held      bool
}

func (t *publicTurn) end() {
	if t.held {
		t.held = false
		<-t.admission.turns
	}
}

// Handler lets the middleware and handlers behind it take a turn.
func (a *PublicAdmission) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn := &publicTurn{admission: a}
		defer turn.end()
		next.ServeHTTP(&turnWriter{w, turn}, r.WithContext(context.WithValue(r.Context(), publicTurnKey{}, turn)))
	})
}

// takeTurn waits until the request may use the database. When the server is
// too busy it answers the request itself and returns false.
func takeTurn(w http.ResponseWriter, r *http.Request) bool {
	turn, ok := r.Context().Value(publicTurnKey{}).(*publicTurn)
	if !ok || turn.held {
		return true
	}
	if turn.admission.acquire(r.Context()) {
		turn.held = true
		return true
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", busyRetryAfter)
	response.Error(w, http.StatusServiceUnavailable, "server_busy", "The server is busy. Try again in a moment.")
	return false
}

// yieldTurn gives up the request's turn, if it holds one, before it waits for
// its client or for another request.
func yieldTurn(r *http.Request) {
	if turn, ok := r.Context().Value(publicTurnKey{}).(*publicTurn); ok {
		turn.end()
	}
}

// TakeTurnAfterBody reads the request body before taking a turn. The body must
// already be limited.
func TakeTurnAfterBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			yieldTurn(r)
			body, err := io.ReadAll(r.Body)
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					response.Error(w, http.StatusRequestEntityTooLarge, "request_too_large", "Request body too large")
					return
				}
				response.BadRequest(w, "Could not read the request body")
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		if takeTurn(w, r) {
			next.ServeHTTP(w, r)
		}
	})
}

// turnWriter ends the turn when the response starts: the work is done, and a
// slow client must not hold up others while it reads.
type turnWriter struct {
	http.ResponseWriter
	turn *publicTurn
}

func (w *turnWriter) WriteHeader(statusCode int) {
	w.turn.end()
	w.ResponseWriter.WriteHeader(statusCode)
}

func (w *turnWriter) Write(p []byte) (int, error) {
	w.turn.end()
	return w.ResponseWriter.Write(p)
}

func (w *turnWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
