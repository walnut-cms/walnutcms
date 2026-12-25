package middleware

import (
	"net/http"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// maintenanceGatedPrefixes are the paths that can change data: the API, the
// MCP server, and the OAuth endpoints that issue and revoke AI app tokens. A
// restore waits for requests on them to finish and refuses new ones.
var maintenanceGatedPrefixes = []string{"/api", "/mcp", "/oauth/"}

func maintenanceGated(path string) bool {
	for _, prefix := range maintenanceGatedPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func MaintenanceGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !maintenanceGated(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		leaveRequest, admitted := services.TryEnterAPIRequest()
		if !admitted {
			response.Error(w, http.StatusServiceUnavailable, "instance_restore_in_progress", "A restore is in progress. Try again in a moment.")
			return
		}
		defer leaveRequest()
		next.ServeHTTP(w, r)
	})
}
