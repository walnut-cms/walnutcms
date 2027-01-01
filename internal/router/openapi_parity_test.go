package router_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"

	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/router"
)

// Routes intentionally omitted from openapi.yaml. Do not broaden this list to
// whole path prefixes — allowlist exact method+path pairs only.
var openAPIRouteAllowlist = map[string]struct{}{
	"GET /livez":  {},
	"GET /readyz": {},
	// chi.Handle registers every HTTP method for GraphQL; only POST is contracted.
	"GET /api/v1/{site}/graphql":     {},
	"HEAD /api/v1/{site}/graphql":    {},
	"PUT /api/v1/{site}/graphql":     {},
	"PATCH /api/v1/{site}/graphql":   {},
	"DELETE /api/v1/{site}/graphql":  {},
	"OPTIONS /api/v1/{site}/graphql": {},
	"TRACE /api/v1/{site}/graphql":   {},
	"CONNECT /api/v1/{site}/graphql": {},
	"QUERY /api/v1/{site}/graphql":   {},
	// The MCP endpoint answers every method so the dashboard's catch-all route
	// does not; only POST is contracted, the others get 405.
	"GET /mcp":     {},
	"HEAD /mcp":    {},
	"PUT /mcp":     {},
	"PATCH /mcp":   {},
	"DELETE /mcp":  {},
	"OPTIONS /mcp": {},
	"TRACE /mcp":   {},
	"CONNECT /mcp": {},
	"QUERY /mcp":   {},
	// Local-storage asset files. This is a file server, not an API operation:
	// it returns the stored bytes, and OpenAPI path templates cannot express
	// the multi-segment object key.
	"GET /api/media/{site}/*":  {},
	"HEAD /api/media/{site}/*": {},
}

func TestOpenAPIRouteParity(t *testing.T) {
	t.Parallel()

	specPath := openAPISpecPath(t)
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true
	doc, err := loader.LoadFromFile(specPath)
	if err != nil {
		t.Fatalf("load openapi.yaml: %v", err)
	}
	if err := doc.Validate(loader.Context); err != nil {
		t.Fatalf("validate openapi.yaml: %v", err)
	}

	mux := router.New(nil, middleware.NewCacheMiddleware()) // Route walking never touches the database.
	routerRoutes := map[string]struct{}{}
	if err := chi.Walk(mux, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		key := method + " " + normalizeRoutePath(route)
		routerRoutes[key] = struct{}{}
		return nil
	}); err != nil {
		t.Fatalf("chi.Walk: %v", err)
	}

	specRoutes := map[string]struct{}{}
	operationIDs := map[string]string{}
	var duplicateIDs []string
	for path, item := range doc.Paths.Map() {
		if item == nil {
			continue
		}
		for method, op := range item.Operations() {
			if op == nil {
				continue
			}
			key := strings.ToUpper(method) + " " + normalizeRoutePath(path)
			specRoutes[key] = struct{}{}
			id := strings.TrimSpace(op.OperationID)
			if id == "" {
				t.Errorf("missing operationId for %s", key)
				continue
			}
			if prev, exists := operationIDs[id]; exists {
				duplicateIDs = append(duplicateIDs, fmt.Sprintf("%s (%s and %s)", id, prev, key))
				continue
			}
			operationIDs[id] = key
		}
	}
	if len(duplicateIDs) > 0 {
		sort.Strings(duplicateIDs)
		t.Fatalf("duplicate operationId values:\n  %s", strings.Join(duplicateIDs, "\n  "))
	}

	var missing []string
	for key := range routerRoutes {
		if _, ok := openAPIRouteAllowlist[key]; ok {
			continue
		}
		if _, ok := specRoutes[key]; !ok {
			missing = append(missing, key)
		}
	}
	var stale []string
	for key := range specRoutes {
		if _, ok := routerRoutes[key]; !ok {
			stale = append(stale, key)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)

	if len(missing) > 0 || len(stale) > 0 {
		var b strings.Builder
		if len(missing) > 0 {
			b.WriteString("router routes missing from openapi.yaml:\n")
			for _, key := range missing {
				b.WriteString("  - ")
				b.WriteString(key)
				b.WriteByte('\n')
			}
		}
		if len(stale) > 0 {
			b.WriteString("openapi.yaml operations with no router route:\n")
			for _, key := range stale {
				b.WriteString("  - ")
				b.WriteString(key)
				b.WriteByte('\n')
			}
		}
		t.Fatal(b.String())
	}
}

func TestOpenAPICriticalContracts(t *testing.T) {
	t.Parallel()
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile(openAPISpecPath(t))
	if err != nil {
		t.Fatalf("load openapi.yaml: %v", err)
	}

	contentUpdate := doc.Paths.Find("/api/admin/{site}/content/{typeKey}/{entryId}").Put
	if contentUpdate.RequestBody == nil || contentUpdate.RequestBody.Ref != "#/components/requestBodies/ContentEntryUpdate" {
		t.Fatal("content update must require the versioned request contract")
	}
	if response := contentUpdate.Responses.Value("409"); response == nil || response.Ref != "#/components/responses/ContentConflict" {
		t.Fatal("content update 409 must use ContentConflict")
	}

	siteDelete := doc.Paths.Find("/api/admin/sites-management/{id}").Delete
	if response := siteDelete.Responses.Value("409"); response == nil || response.Ref != "#/components/responses/SiteNotEmpty" {
		t.Fatal("site delete 409 must use SiteNotEmpty")
	}

	registration := doc.Paths.Find("/api/auth/register").Post
	if registration.RequestBody == nil || registration.RequestBody.Ref != "#/components/requestBodies/Register" {
		t.Fatal("registration must use the documented password request")
	}
	if response := registration.Responses.Value("202"); response == nil || response.Ref != "#/components/responses/RegistrationAccepted" {
		t.Fatal("registration 202 must use the anti-enumeration response")
	}

	validExamples := map[string]any{
		"RegistrationAccepted": map[string]any{
			"data": map[string]any{"message": "If registration can be completed for this address, further instructions will be sent."},
		},
		"ContentConflictError": map[string]any{
			"error": map[string]any{
				"code":    "content_version_conflict",
				"message": "This content was changed after you opened it.",
				"details": map[string]any{"current_draft_version_id": "819d053f-28d1-4e6c-b201-d45aabac9369", "current_version_number": 12},
			},
		},
		"SiteNotEmptyError": map[string]any{
			"error": map[string]any{
				"code":    "site_not_empty",
				"message": "This site contains data and cannot be deleted.",
				"details": map[string]any{
					"blockers":         []any{map[string]any{"kind": "assets", "count": 4}},
					"suggested_action": "deactivate_site",
				},
			},
		},
		"PluginLimits": map[string]any{"data": map[string]any{"asset_upload_max_bytes": 52428800}},
	}
	for name, example := range validExamples {
		schema := doc.Components.Schemas[name]
		if schema == nil || schema.Value == nil {
			t.Fatalf("missing schema %s", name)
		}
		if err := schema.Value.VisitJSON(example, openapi3.EnableJSONSchema2020()); err != nil {
			t.Errorf("%s rejected representative response: %v", name, err)
		}
	}

	invalidSiteBlockers := map[string]any{
		"error": map[string]any{
			"code":    "site_not_empty",
			"message": "blocked",
			"details": map[string]any{"blockers": map[string]any{"assets": 4}},
		},
	}
	if err := doc.Components.Schemas["SiteNotEmptyError"].Value.VisitJSON(invalidSiteBlockers, openapi3.EnableJSONSchema2020()); err == nil {
		t.Fatal("site blocker map unexpectedly satisfies the array contract")
	}
}

func TestOpenAPIDeviceSessionSecurity(t *testing.T) {
	t.Parallel()
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile(openAPISpecPath(t))
	if err != nil {
		t.Fatalf("load openapi.yaml: %v", err)
	}

	for path, item := range doc.Paths.Map() {
		for method, operation := range item.Operations() {
			if operation.Security == nil {
				if strings.HasPrefix(path, "/api/admin/") {
					t.Errorf("%s %s: admin operations require device-session security", method, path)
				}
				continue
			}
			var cookie, bearer bool
			for _, requirement := range *operation.Security {
				_, hasCookie := requirement["cookieJWT"]
				_, hasBearer := requirement["bearerJWT"]
				_, hasProof := requirement["deviceProof"]
				cookie = cookie || hasCookie
				bearer = bearer || hasBearer
				if (hasCookie || hasBearer) != hasProof {
					t.Errorf("%s %s: session JWT and device proof must be required together", method, path)
				}
			}
			if cookie != bearer {
				t.Errorf("%s %s: document both cookie and bearer session modes", method, path)
			}
			if strings.HasPrefix(path, "/api/admin/") && !cookie {
				t.Errorf("%s %s: admin operations require device-session security", method, path)
			}
			if cookie || bearer {
				for _, requirement := range *operation.Security {
					if _, ok := requirement["deviceProof"]; !ok {
						t.Errorf("%s %s: an alternative must not bypass device proof", method, path)
					}
				}
			}
		}
	}
	proof := doc.Components.SecuritySchemes["deviceProof"]
	if proof == nil || proof.Value == nil || proof.Value.In != "header" || proof.Value.Name != "X-CMS-Device-Proof" {
		t.Fatal("deviceProof must describe the X-CMS-Device-Proof header")
	}
}

func normalizeRoutePath(path string) string {
	if path == "" {
		return "/"
	}
	trimmed := strings.TrimRight(path, "/")
	if trimmed == "" {
		return "/"
	}
	return trimmed
}

func openAPISpecPath(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	path := filepath.Join(root, "openapi.yaml")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("openapi.yaml not found at %s: %v", path, err)
	}
	return path
}
