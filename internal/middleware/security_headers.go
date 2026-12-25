package middleware

import (
	"net/http"

	"github.com/walnut-cms/walnutcms/internal/services"
)

// contentSecurityPolicy allows WebAssembly compilation ('wasm-unsafe-eval',
// which does not enable JavaScript eval) and same-origin workers: the
// dashboard renders image variants in a worker with WASM codecs, so the server
// never decodes pixels.
const contentSecurityPolicy = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https: http:; font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'"

// SecurityHeaders applies browser hardening to both the embedded frontend and
// API responses. HSTS is emitted only for production deployments.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		if cfg := services.GetConfig(); cfg != nil && cfg.IsProduction() {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}
