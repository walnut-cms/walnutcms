package middleware

import (
	"net/http"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func RequirePublicAPIProtocol(protocol string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			site := GetPublicSite(r.Context())
			if site == nil {
				response.NotFound(w, "Site")
				return
			}

			mode := services.EffectiveAPIMode(site)
			if !services.ProtocolAllowed(mode, protocol) {
				response.NotFound(w, "API")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
