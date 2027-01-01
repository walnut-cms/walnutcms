package middleware

import (
	"net/http"
	"strings"

	"github.com/go-chi/cors"

	"github.com/walnut-cms/walnutcms/internal/services"
)

// developmentOrigins are allowed when no origins are configured and the
// server runs in development, so the Vite dev server works out of the box.
var developmentOrigins = []string{
	"http://localhost:5173",
	"http://127.0.0.1:5173",
	"http://localhost:8080",
	"http://127.0.0.1:8080",
}

// sanitizeOrigins drops empty entries and the "*" wildcard. A wildcard origin
// combined with AllowCredentials would let any site make authenticated
// cross-origin requests, so it is rejected rather than honored.
func sanitizeOrigins(origins []string) []string {
	cleaned := make([]string, 0, len(origins))
	for _, origin := range origins {
		origin = strings.TrimSpace(origin)
		if origin == "" || origin == "*" {
			continue
		}
		cleaned = append(cleaned, origin)
	}
	return cleaned
}

// configuredOriginAllowed checks an Origin header against the allowed_origins
// setting on every request, so an admin's change applies without a restart.
// The settings service serves this from its in-memory cache.
func configuredOriginAllowed(_ *http.Request, origin string) bool {
	allowedOrigins := sanitizeOrigins(services.GetSettings().GetAllowedOrigins())
	if len(allowedOrigins) == 0 {
		cfg := services.GetConfig()
		if cfg == nil || !cfg.IsDevelopment() {
			return false
		}
		allowedOrigins = developmentOrigins
	}
	for _, allowed := range allowedOrigins {
		if strings.EqualFold(allowed, origin) {
			return true
		}
	}
	return false
}

func CORS() cors.Options {
	return cors.Options{
		AllowOriginFunc: configuredOriginAllowed,
		AllowedMethods:  []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		// Browser-based MCP clients send the Mcp-* headers and read
		// WWW-Authenticate to find the OAuth server.
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-API-Key", "X-CSRF-Token", "Mcp-Protocol-Version", "Mcp-Method", "Mcp-Name"},
		ExposedHeaders:   []string{"Link", "WWW-Authenticate"},
		AllowCredentials: true,
		MaxAge:           300,
	}
}
