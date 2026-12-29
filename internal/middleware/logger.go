package middleware

import (
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"

	"github.com/walnut-cms/walnutcms/internal/observability"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

// polledPaths are called every few seconds by health checks and plugin
// runners. Only their failures are worth a log line.
var polledPaths = map[string]bool{
	"/livez": true, "/readyz": true, "/health": true, runnerproto.SyncPath: true,
}

// Logger logs each request and records its latency metric. Both share one
// response writer wrapper. The metric uses the matched chi route pattern,
// available once routing completes, so raw paths never become label values.
func Logger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}
		next.ServeHTTP(wrapped, r)
		duration := time.Since(start)

		route := ""
		if routeContext := chi.RouteContext(r.Context()); routeContext != nil {
			route = routeContext.RoutePattern()
		}
		observability.Default.ObserveHTTPRequest(r.Method, route, wrapped.statusCode, duration)
		level := slog.LevelInfo
		if polledPaths[r.URL.Path] && wrapped.statusCode < http.StatusBadRequest {
			level = slog.LevelDebug
		}
		slog.Log(r.Context(), level, "HTTP request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", wrapped.statusCode,
			"duration", duration,
			"request_id", chimiddleware.GetReqID(r.Context()),
		)
	})
}

type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// ReadFrom lets io.Copy hand a file to the connection, which sends it without
// copying it through this process where the platform supports that.
func (rw *responseWriter) ReadFrom(source io.Reader) (int64, error) {
	return io.Copy(rw.ResponseWriter, source)
}

// Unwrap exposes the underlying writer to http.ResponseController.
func (rw *responseWriter) Unwrap() http.ResponseWriter {
	return rw.ResponseWriter
}
