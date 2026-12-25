package middleware

import (
	"net/http"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
)

// MaxPublicBodyBytes caps the size of request bodies on unauthenticated public
// endpoints (GraphQL queries, form submissions) to prevent memory-exhaustion
// DoS from arbitrarily large payloads.
const MaxPublicBodyBytes = 1 << 20 // 1 MiB

// MaxJSONBodyBytes is the default cap for authenticated and authentication JSON
// endpoints. File and batch upload routes opt into their own larger limits.
const MaxJSONBodyBytes = 2 << 20 // 2 MiB

// LimitRequestBody returns middleware that wraps the request body in an
// http.MaxBytesReader, so any handler reading more than max bytes receives an
// error instead of buffering the entire payload.
func LimitRequestBody(max int64) func(http.Handler) http.Handler {
	return LimitRequestBodyUnless(max, nil)
}

// LimitRequestBodyUnless applies a body limit except when exempt reports that a
// route owns a dedicated, larger limit (for example a multipart upload).
func LimitRequestBodyUnless(max int64, exempt func(*http.Request) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if (exempt == nil || !exempt(r)) && !limitBody(w, r, max) {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func limitBody(w http.ResponseWriter, r *http.Request, max int64) bool {
	if r.Body == nil {
		return true
	}
	if r.ContentLength > max {
		response.Error(w, http.StatusRequestEntityTooLarge, "request_too_large", "Request body too large")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, max)
	return true
}
