package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func graphQLRequest(t *testing.T, env *testsupport.TestEnv, body string, apiKey string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/site-1/graphql", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	rr := httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	testsupport.AssertOpenAPIResponse(t, req, rr)
	return rr
}

func TestAPIModeDefaultKeepsRESTAndDisablesGraphQL(t *testing.T) {
	env, fixtures := setupSeed(t)

	rest := env.Request(t, http.MethodGet, "/api/v1/site-1/content/article", nil, nil)
	if rest.Code != http.StatusUnauthorized {
		t.Fatalf("expected REST route to remain enabled and require key, got %d: %s", rest.Code, rest.Body.String())
	}

	graphql := graphQLRequest(t, env, `{"query":"query { publicContent(typeKey:\"article\") { total } }"}`, fixtures.APIKeySecret)
	if graphql.Code != http.StatusNotFound {
		t.Fatalf("expected GraphQL disabled by default, got %d: %s", graphql.Code, graphql.Body.String())
	}
}

func TestGraphQLPublicContentAndAPIKeys(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "api_default_mode", "both")

	query := `{"operationName":"ListContent","query":"query ListContent { publicContent(typeKey:\"article\") { total items { slug displayTitle fields } } }"}`

	missingKey := graphQLRequest(t, env, query, "")
	if missingKey.Code != http.StatusUnauthorized || !strings.Contains(missingKey.Body.String(), "API key required") {
		t.Fatalf("expected missing key GraphQL error, got %d: %s", missingKey.Code, missingKey.Body.String())
	}
	if cacheControl := missingKey.Header().Get("Cache-Control"); cacheControl != "private, no-store" {
		t.Fatalf("expected protected GraphQL denial to disable caching, got %q", cacheControl)
	}

	authorized := graphQLRequest(t, env, query, fixtures.APIKeySecret)
	if authorized.Code != http.StatusOK || !strings.Contains(authorized.Body.String(), `"slug":"hello-world"`) {
		t.Fatalf("expected published content response, got %d: %s", authorized.Code, authorized.Body.String())
	}
	if cacheControl := authorized.Header().Get("Cache-Control"); cacheControl != "private, no-store" {
		t.Fatalf("expected protected GraphQL response to disable shared caching, got %q", cacheControl)
	}
	if vary := strings.Join(authorized.Header().Values("Vary"), ", "); !strings.Contains(vary, "Authorization") || !strings.Contains(vary, "X-API-Key") {
		t.Fatalf("expected protected GraphQL response to vary by credentials, got %q", vary)
	}
}

func TestGraphQLPublicContentReportsTheAppliedPaging(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "api_default_mode", "both")

	query := `{"query":"query { publicContent(typeKey:\"article\", limit: 1000, offset: -5) { total limit offset hasMore items { slug } } }"}`
	response := graphQLRequest(t, env, query, fixtures.APIKeySecret)
	if response.Code != http.StatusOK {
		t.Fatalf("expected public content, got %d: %s", response.Code, response.Body.String())
	}
	var body struct {
		Data struct {
			PublicContent struct {
				Total   int  `json:"total"`
				Limit   int  `json:"limit"`
				Offset  int  `json:"offset"`
				HasMore bool `json:"hasMore"`
				Items   []struct {
					Slug string `json:"slug"`
				} `json:"items"`
			} `json:"publicContent"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, response, &body)
	page := body.Data.PublicContent
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("expected the one published article, got %+v", page)
	}
	// A limit above the maximum falls back to the default page size of 10.
	if page.Limit != 10 || page.Offset != 0 || page.HasMore {
		t.Fatalf("expected the applied paging (limit 10, offset 0, no more pages), got %+v", page)
	}
}

func TestCORSDeniesByDefaultOutsideDevelopment(t *testing.T) {
	setupSeed(t)
	cfg := services.GetConfig()
	if cfg == nil {
		t.Fatalf("expected test config")
	}
	originalEnv := cfg.Env
	cfg.Env = "prod"
	defer func() {
		cfg.Env = originalEnv
	}()

	options := middleware.CORS()
	if len(options.AllowedOrigins) != 0 {
		t.Fatalf("expected no static allowed origins, got %#v", options.AllowedOrigins)
	}
	if options.AllowOriginFunc == nil {
		t.Fatalf("expected explicit deny origin function")
	}
	if options.AllowOriginFunc(httptest.NewRequest(http.MethodGet, "/", nil), "https://evil.example") {
		t.Fatalf("expected unknown origin to be denied")
	}
}

// A busy server admits public requests by the connections they use, so a request
// must not run its listings side by side.
func TestGraphQLRequestUsesOneConnection(t *testing.T) {
	env, fixtures := setupSeed(t)
	if err := env.DB.Model(&models.Site{}).Where("id = ?", "site-1").Update("api_mode_override", models.APIModeGraphQL).Error; err != nil {
		t.Fatal(err)
	}
	middleware.InvalidatePublicSiteCache("site-1")

	const callback = "test:queries_at_once"
	var running, most atomic.Int64
	queries := env.DB.Callback().Query()
	if err := queries.Before("gorm:query").Register(callback+"_start", func(*gorm.DB) {
		if now := running.Add(1); now > most.Load() {
			most.Store(now)
		}
		time.Sleep(5 * time.Millisecond)
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = env.DB.Callback().Query().Remove(callback + "_start") })
	if err := queries.After("gorm:query").Register(callback+"_end", func(*gorm.DB) { running.Add(-1) }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = env.DB.Callback().Query().Remove(callback + "_end") })

	graphql := graphQLRequest(t, env, `{"query":"query { a: publicContent(typeKey:\"article\") { total } b: publicContent(typeKey:\"article\") { total } locales { code } c: publicContent(typeKey:\"article\") { total } }"}`, fixtures.APIKeySecret)
	if graphql.Code != http.StatusOK || strings.Count(graphql.Body.String(), `"total":1`) != 3 {
		t.Fatalf("listings = %d: %s", graphql.Code, graphql.Body.String())
	}
	if most.Load() != 1 {
		t.Fatalf("one request ran %d queries at once", most.Load())
	}
}

func TestSiteAPIOverrideBeatsGlobalDefault(t *testing.T) {
	env, fixtures := setupSeed(t)

	updated := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1/api-behavior", map[string]interface{}{
		"api_mode_override": "both",
	}, &fixtures.SuperAdmin)
	if updated.Code != http.StatusOK {
		t.Fatalf("expected site override update, got %d: %s", updated.Code, updated.Body.String())
	}

	graphql := graphQLRequest(t, env, `{"query":"query { publicContent(typeKey:\"article\") { total } }"}`, fixtures.APIKeySecret)
	if graphql.Code != http.StatusOK || !strings.Contains(graphql.Body.String(), `"total":1`) {
		t.Fatalf("expected site override to enable GraphQL, got %d: %s", graphql.Code, graphql.Body.String())
	}
}

func TestDisabledModeReturnsNotFound(t *testing.T) {
	env, fixtures := setupSeed(t)

	updated := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1/api-behavior", map[string]interface{}{
		"api_mode_override": "disabled",
	}, &fixtures.SuperAdmin)
	if updated.Code != http.StatusOK {
		t.Fatalf("expected site override update, got %d: %s", updated.Code, updated.Body.String())
	}

	rest := env.Request(t, http.MethodGet, "/api/v1/site-1/content/article", nil, nil)
	if rest.Code != http.StatusNotFound {
		t.Fatalf("expected REST not found, got %d: %s", rest.Code, rest.Body.String())
	}

	graphql := graphQLRequest(t, env, `{"query":"query { publicContent(typeKey:\"article\") { total } }"}`, fixtures.APIKeySecret)
	if graphql.Code != http.StatusNotFound {
		t.Fatalf("expected GraphQL not found, got %d: %s", graphql.Code, graphql.Body.String())
	}
}

func TestGraphQLSubmitFormHonorsProtectedSiteAccess(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "api_default_mode", "both")
	fields := fixtures.Form.Schema["fields"].([]interface{})
	fixtures.Form.Schema["fields"] = append(fields, map[string]interface{}{
		"key": "guests", "label": "Guests", "type": "number",
	})
	if err := env.DB.Model(&fixtures.Form).Update("schema", fixtures.Form.Schema).Error; err != nil {
		t.Fatalf("add number field to form schema: %v", err)
	}

	mutation := `{"query":"mutation { submitForm(formId:\"contact\", payload:{name:\"Ada\", email:\"ada@example.com\", guests:2}) { id submittedAt } }"}`
	missing := graphQLRequest(t, env, mutation, "")
	if missing.Code != http.StatusUnauthorized {
		t.Fatalf("expected protected GraphQL mutation to require a key, got %d: %s", missing.Code, missing.Body.String())
	}
	result := graphQLRequest(t, env, mutation, fixtures.APIKeySecret)
	if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), `"submitForm"`) {
		t.Fatalf("expected public GraphQL form submission, got %d: %s", result.Code, result.Body.String())
	}
}

func TestGraphQLSubmitFormIsRateLimited(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "api_default_mode", "both")
	middleware.SetRateLimitingForTests(true)
	defer middleware.SetRateLimitingForTests(false)

	mutation := `{"query":"mutation { submitForm(formId:\"contact\", payload:{name:\"Ada\", email:\"ada@example.com\"}) { id submittedAt } }"}`
	for i := 0; i < 20; i++ {
		result := graphQLRequest(t, env, mutation, fixtures.APIKeySecret)
		if result.Code != http.StatusOK {
			t.Fatalf("expected request %d before rate limit to succeed, got %d: %s", i+1, result.Code, result.Body.String())
		}
	}

	limited := graphQLRequest(t, env, mutation, fixtures.APIKeySecret)
	if limited.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after GraphQL form submissions exceed rate limit, got %d: %s", limited.Code, limited.Body.String())
	}
}

// A static build may send a site API key to a public site to lift the
// anonymous GraphQL query limit. The key is identified even though the site
// does not require one; an invalid key is treated as anonymous.
func TestGraphQLQueriesWithAPIKeySkipAnonymousLimitOnPublicSite(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "api_default_mode", "both")
	if err := env.DB.Model(&models.Site{}).Where("id = ?", fixtures.Site.ID).
		Update("api_access_mode", string(models.APIAccessPublic)).Error; err != nil {
		t.Fatalf("make fixture site public: %v", err)
	}
	middleware.SetRateLimitingForTests(true)
	defer middleware.SetRateLimitingForTests(false)

	limit := 120
	if cfg := services.GetConfig(); cfg != nil && cfg.GraphQLRateLimitPerMinute > 0 {
		limit = cfg.GraphQLRateLimitPerMinute
	}
	query := func(index int, apiKey string) int {
		t.Helper()
		// Distinct aliases keep each query out of the response cache, whose
		// hits are never counted.
		body := fmt.Sprintf(`{"query":"query { q%d: publicContent(typeKey:\"article\") { total } }"}`, index)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/site-1/graphql", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100.77:1234"
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
		rr := httptest.NewRecorder()
		env.Router.ServeHTTP(rr, req)
		return rr.Code
	}

	for index := 0; index < limit; index++ {
		if code := query(index, ""); code != http.StatusOK {
			t.Fatalf("anonymous query %d within the limit: got %d", index+1, code)
		}
	}
	if code := query(limit, ""); code != http.StatusTooManyRequests {
		t.Fatalf("expected anonymous query beyond the limit to be rejected, got %d", code)
	}
	if code := query(limit+1, "cmsk_invalid"); code != http.StatusTooManyRequests {
		t.Fatalf("expected a query with an invalid key to count as anonymous, got %d", code)
	}
	if code := query(limit+2, fixtures.APIKeySecret); code != http.StatusOK {
		t.Fatalf("expected a query with a valid key to skip the anonymous limit, got %d", code)
	}
}

func TestCachePoliciesControlHeaders(t *testing.T) {
	env, fixtures := setupSeed(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/site-1/content/article", nil)
	req.Header.Set("Authorization", "Bearer "+fixtures.APIKeySecret)
	rr := httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	testsupport.AssertOpenAPIResponse(t, req, rr)
	if rr.Code != http.StatusOK || rr.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("expected protected response to disable shared caching, got %d: %s", rr.Code, rr.Header().Get("Cache-Control"))
	}
	if vary := strings.Join(rr.Header().Values("Vary"), ", "); !strings.Contains(vary, "Authorization") || !strings.Contains(vary, "X-API-Key") {
		t.Fatalf("expected protected response to vary by credentials, got %q", vary)
	}

	created := env.Request(t, http.MethodPost, "/api/admin/api-cache-policies", map[string]interface{}{
		"site_id":                        "site-1",
		"name":                           "No cache content",
		"method":                         "GET",
		"path_pattern":                   "/api/v1/site-1/content/*",
		"cache_enabled":                  false,
		"browser_max_age_seconds":        0,
		"shared_max_age_seconds":         0,
		"stale_while_revalidate_seconds": 0,
		"server_ttl_seconds":             0,
		"priority":                       10,
	}, &fixtures.SuperAdmin)
	if created.Code != http.StatusCreated {
		t.Fatalf("expected policy creation, got %d: %s", created.Code, created.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/site-1/content/article", nil)
	req.Header.Set("Authorization", "Bearer "+fixtures.APIKeySecret)
	rr = httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	testsupport.AssertOpenAPIResponse(t, req, rr)
	if rr.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected no-store policy, got %s", rr.Header().Get("Cache-Control"))
	}
}

func TestRevokingLastAPIKeyKeepsSiteClosed(t *testing.T) {
	env, fixtures := setupSeed(t)

	revoked := env.Request(
		t,
		http.MethodPost,
		"/api/admin/sites-management/site-1/api-keys/"+fixtures.APIKey.ID+"/revoke",
		map[string]interface{}{},
		&fixtures.SuperAdmin,
	)
	if revoked.Code != http.StatusOK {
		t.Fatalf("expected key revocation, got %d: %s", revoked.Code, revoked.Body.String())
	}

	withoutKey := env.Request(t, http.MethodGet, "/api/v1/site-1/content/article", nil, nil)
	if withoutKey.Code != http.StatusUnauthorized {
		t.Fatalf("expected protected site with no active keys to stay closed, got %d: %s", withoutKey.Code, withoutKey.Body.String())
	}

	var site struct {
		APIAccessMode string `json:"api_access_mode"`
	}
	detail := env.Request(t, http.MethodGet, "/api/admin/sites-management/site-1", nil, &fixtures.SuperAdmin)
	testsupport.DecodeJSON(t, detail, &site)
	if site.APIAccessMode != "api_key_required" {
		t.Fatalf("expected explicit protected mode to remain, got %q", site.APIAccessMode)
	}
}

func TestPublicAccessRequiresExplicitModeChange(t *testing.T) {
	env, fixtures := setupSeed(t)

	updated := env.Request(t, http.MethodPut, "/api/admin/sites-management/site-1", map[string]string{
		"api_access_mode": "public",
	}, &fixtures.SuperAdmin)
	if updated.Code != http.StatusOK {
		t.Fatalf("expected explicit public mode update, got %d: %s", updated.Code, updated.Body.String())
	}

	public := env.Request(t, http.MethodGet, "/api/v1/site-1/content/article", nil, nil)
	if public.Code != http.StatusOK {
		t.Fatalf("expected public request after explicit mode change, got %d: %s", public.Code, public.Body.String())
	}
	if cacheControl := public.Header().Get("Cache-Control"); !strings.HasPrefix(cacheControl, "public,") {
		t.Fatalf("expected public cache policy for public site, got %q", cacheControl)
	}
}

func TestGraphQLRejectsExcessiveComplexity(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "api_default_mode", "both")

	var query strings.Builder
	query.WriteString(`{"query":"query {`)
	for i := 0; i < 110; i++ {
		query.WriteString("a")
		query.WriteString(strconv.Itoa(i))
		query.WriteString(`: publicContent(typeKey:\"article\") { total } `)
	}
	query.WriteString(`}"}`)

	result := graphQLRequest(t, env, query.String(), fixtures.APIKeySecret)
	if result.Code != http.StatusUnprocessableEntity && result.Code != http.StatusOK {
		t.Fatalf("expected GraphQL complexity rejection, got %d: %s", result.Code, result.Body.String())
	}
	if !strings.Contains(strings.ToLower(result.Body.String()), "complexity") {
		t.Fatalf("expected complexity error, got %s", result.Body.String())
	}
}
