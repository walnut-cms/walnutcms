package middleware

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

const runnerIDContextKey contextKey = "plugin_runner_id"

// RunnerAuth authenticates plugin runners with the shared runner secret.
// With no secret configured the runner API is closed: external runners are
// not set up, and an embedded runner talks to the CMS in process.
func RunnerAuth(secret string) func(http.Handler) http.Handler {
	expected := sha256.Sum256([]byte(secret))
	enabled := len(secret) >= runnerproto.MinSecretLength
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !enabled {
				response.Error(w, http.StatusServiceUnavailable, "runner_api_disabled", "PLUGIN_RUNNER_SECRET is not configured")
				return
			}
			header := r.Header.Get("Authorization")
			if !strings.HasPrefix(header, "Bearer ") {
				response.Unauthorized(w, "Runner secret required")
				return
			}
			// Compare digests so the comparison time does not depend on the
			// presented secret's length.
			presented := sha256.Sum256([]byte(strings.TrimPrefix(header, "Bearer ")))
			if subtle.ConstantTimeCompare(presented[:], expected[:]) != 1 {
				response.Unauthorized(w, "Invalid runner secret")
				return
			}
			runnerID := strings.TrimSpace(r.Header.Get(runnerproto.HeaderRunnerID))
			if runnerID == "" || len(runnerID) > 64 {
				response.BadRequest(w, runnerproto.HeaderRunnerID+" header is required")
				return
			}
			ctx := context.WithValue(r.Context(), runnerIDContextKey, runnerID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func GetRunnerID(ctx context.Context) string {
	id, _ := ctx.Value(runnerIDContextKey).(string)
	return id
}
