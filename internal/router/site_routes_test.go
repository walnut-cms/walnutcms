package router_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/router"
)

// A static route beside a {site} parameter, such as /api/admin/users next
// to /api/admin/{site}, makes a site with that ID unreachable. Every such
// name must be a reserved site ID so a site cannot be created with it.
func TestRouteNamesBesideSiteIDsAreReserved(t *testing.T) {
	t.Parallel()

	mux := router.New(nil, middleware.NewCacheMiddleware()) // Route walking never touches the database.
	var routes []string
	if err := chi.Walk(mux, func(_ string, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes = append(routes, route)
		return nil
	}); err != nil {
		t.Fatalf("chi.Walk: %v", err)
	}
	for _, route := range routes {
		index := strings.Index(route, "/{site}")
		if index < 0 {
			continue
		}
		prefix := route[:index+1]
		for _, other := range routes {
			if !strings.HasPrefix(other, prefix) {
				continue
			}
			segment := strings.SplitN(strings.TrimPrefix(other, prefix), "/", 2)[0]
			if segment == "" || strings.HasPrefix(segment, "{") || segment == "*" {
				continue
			}
			if !models.IsReservedSiteID(segment) {
				t.Errorf("%s%s sits beside %s{site}; add %q to the reserved site IDs in internal/models/site.go", prefix, segment, prefix, segment)
			}
		}
	}
}
