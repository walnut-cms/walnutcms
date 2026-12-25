package middleware

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/plugintokens"
)

const PluginTokenContextKey contextKey = "plugin_token"

// PluginTokenAuth authenticates sidecar plugin requests with a cmsp_ run
// token (Bearer or X-API-Key). The token must carry at least one of the
// given scopes, and when the route has a {site} parameter it must match the
// token's site. Scopes are the permissions a super admin approved, so a
// plugin can only reach routes it was granted.
func PluginTokenAuth(anyOf ...string) func(http.Handler) http.Handler {
	if len(anyOf) == 0 {
		panic("PluginTokenAuth requires at least one scope")
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := ExtractAPIKey(r)
			if token == "" {
				response.Unauthorized(w, "Plugin token required")
				return
			}

			info, err := plugintokens.Validate(token)
			if err != nil {
				response.Unauthorized(w, "Invalid or expired plugin token")
				return
			}

			allowed := false
			for _, scope := range anyOf {
				if info.HasScope(scope) {
					allowed = true
					break
				}
			}
			if !allowed {
				response.Forbidden(w, "The plugin was not granted permission for this action")
				return
			}

			if siteID := chi.URLParam(r, "site"); siteID != "" && siteID != info.SiteID {
				response.Forbidden(w, "Token is not valid for this site")
				return
			}

			ctx := context.WithValue(r.Context(), PluginTokenContextKey, info)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// PluginRunRateLimit bounds requests per plugin run. It runs after
// PluginTokenAuth and answers 429 with Retry-After, which the plugin SDK
// honors, so a runaway importer slows down instead of starving the CMS.
func PluginRunRateLimit(max int, window time.Duration) func(http.Handler) http.Handler {
	return rateLimitBy(max, window, func(r *http.Request) string {
		info := GetPluginToken(r.Context())
		if info == nil {
			return ""
		}
		return info.RunID
	})
}

func GetPluginToken(ctx context.Context) *plugintokens.Info {
	info, ok := ctx.Value(PluginTokenContextKey).(*plugintokens.Info)
	if !ok {
		return nil
	}
	return info
}
