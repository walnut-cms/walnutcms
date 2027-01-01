package middleware

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRateLimitAllowsThenBlocks(t *testing.T) {
	SetRateLimitingForTests(true)
	t.Cleanup(func() { SetRateLimitingForTests(true) })

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := start
	limiter := newRateLimiter(2, time.Minute)
	limiter.now = func() time.Time { return now }

	for i := 0; i < 2; i++ {
		result := limiter.allow("203.0.113.1", now)
		if !result.Allowed {
			t.Fatalf("request %d was unexpectedly rejected", i+1)
		}
	}
	blocked := limiter.allow("203.0.113.1", now)
	if blocked.Allowed || blocked.RetryAfter != time.Minute {
		t.Fatalf("expected one-minute rejection, got %+v", blocked)
	}

	now = start.Add(time.Minute)
	if result := limiter.allow("203.0.113.1", now); !result.Allowed || result.Remaining != 1 {
		t.Fatalf("expected fresh window, got %+v", result)
	}
}

func TestRateLimiterCountsSeveralEventsOnlyWhenAllFit(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := newRateLimiter(5, time.Minute)
	for _, step := range []struct {
		events    int
		allowed   bool
		remaining int
	}{{6, false, 5}, {3, true, 2}, {3, false, 2}, {2, true, 0}, {1, false, 0}} {
		result := limiter.allowN("key", step.events, now)
		if result.Allowed != step.allowed || result.Remaining != step.remaining {
			t.Fatalf("%d events: %+v, want allowed %v with %d remaining", step.events, result, step.allowed, step.remaining)
		}
		if !result.Allowed && result.RetryAfter != time.Minute {
			t.Fatalf("%d events: retry after %s", step.events, result.RetryAfter)
		}
	}
}

func TestRateLimiterUsesExactWindowEndAndCeilingSeconds(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := newRateLimiter(1, 15*time.Minute)
	if result := limiter.allow("setup", start); !result.Allowed {
		t.Fatal("first setup request should be allowed")
	}
	result := limiter.allow("setup", start.Add(100*time.Millisecond))
	if result.Allowed {
		t.Fatal("second setup request should be rejected")
	}
	if result.Reset != start.Add(15*time.Minute) {
		t.Fatalf("wrong reset time: %s", result.Reset)
	}
	if result.RetryAfter != 15*time.Minute {
		t.Fatalf("expected ceiling to 900 seconds, got %s", result.RetryAfter)
	}

	result = limiter.allow("setup", start.Add(time.Second))
	if result.RetryAfter != 899*time.Second {
		t.Fatalf("expected 899 seconds remaining, got %s", result.RetryAfter)
	}
}

func TestRateLimiterCapacityCleanupAndOverflow(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := newRateLimiter(2, time.Minute)
	limiter.maxKeys = 2
	limiter.sweepEvery = 30 * time.Second

	if !limiter.allow("198.51.100.1", start).Allowed || !limiter.allow("2001:db8::1", start).Allowed {
		t.Fatal("expected IPv4 and IPv6 keys to fit")
	}
	overflow := limiter.allow("198.51.100.2", start)
	if overflow.Allowed || len(limiter.counters) != 2 {
		t.Fatalf("new key must fail closed without allocation: %+v keys=%d", overflow, len(limiter.counters))
	}

	afterExpiry := start.Add(time.Minute)
	if result := limiter.allow("198.51.100.2", afterExpiry); !result.Allowed {
		t.Fatalf("expired keys should be swept before capacity check: %+v", result)
	}
	if len(limiter.counters) != 1 {
		t.Fatalf("expected expired-key cleanup, got %d keys", len(limiter.counters))
	}
}

func TestRateLimitPublicMiddleware(t *testing.T) {
	SetRateLimitingForTests(true)
	t.Cleanup(func() { SetRateLimitingForTests(true) })

	handler := RateLimit(1, time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "198.51.100.2:80"
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", rr.Code)
	}
	if rr.Header().Get("RateLimit-Limit") != "1" || rr.Header().Get("RateLimit-Remaining") != "0" {
		t.Fatalf("missing standard rate limit headers: %v", rr.Header())
	}
	if rr.Header().Get("RateLimit-Reset") == "" || rr.Header().Get("Retry-After") == "" {
		t.Fatalf("missing reset/retry headers: %v", rr.Header())
	}
}

func TestRateLimitingCanBeDisabledForTests(t *testing.T) {
	SetRateLimitingForTests(false)
	t.Cleanup(func() { SetRateLimitingForTests(true) })

	handler := RateLimit(1, time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "198.51.100.3:80"
	for i := 0; i < 3; i++ {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusNoContent {
			t.Fatalf("disabled limiter should allow, got %d", rr.Code)
		}
	}
}

func TestGraphQLRateLimitIsolatesQueriesAndFormSubmissions(t *testing.T) {
	SetRateLimitingForTests(true)
	t.Cleanup(func() { SetRateLimitingForTests(true) })

	handler := GraphQLRateLimit(1, 1, time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || len(body) == 0 {
			t.Errorf("downstream did not receive restored GraphQL body: %v", err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	request := func(body string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/site/graphql", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100.44:1234"
		return req
	}
	queryBody := `{"query":"query Content { content(type: \"posts\") { total } }"}`
	formBody := `{"query":"mutation Submit { submitForm(formKey: \"contact\", data: {}) { id } }"}`

	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{name: "first query", body: queryBody, want: http.StatusNoContent},
		{name: "second query", body: queryBody, want: http.StatusTooManyRequests},
		{name: "first form submission", body: formBody, want: http.StatusNoContent},
		{name: "second form submission", body: formBody, want: http.StatusTooManyRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, request(tc.body))
			if rr.Code != tc.want {
				t.Fatalf("expected %d, got %d: %s", tc.want, rr.Code, rr.Body.String())
			}
		})
	}
}

func TestGraphQLSubmitFormDetectionIncludesFragments(t *testing.T) {
	t.Parallel()
	queries := []string{
		`mutation Submit { ... on Mutation { submitForm(formKey: "contact", data: {}) { id } } }`,
		`mutation Submit { ...FormMutation } fragment FormMutation on Mutation { submitForm(formKey: "contact", data: {}) { id } }`,
	}
	for _, query := range queries {
		if _, submitForms := classifyGraphQLOperation(query, "Submit"); submitForms != 1 {
			t.Fatalf("fragment form mutation was not assigned to the form bucket: %s", query)
		}
	}
	if _, submitForms := classifyGraphQLOperation(`query Content { content(type: "posts") { total } }`, "Content"); submitForms != 0 {
		t.Fatal("ordinary query was assigned to the form bucket")
	}
}

func TestGraphQLSubmitFormCountsAliasedExecutions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		query string
		want  int
	}{
		{`mutation Submit { a: submitForm(formId: "c", payload: {}) { id } b: submitForm(formId: "c", payload: {}) { id } }`, 2},
		{`mutation Submit { a: submitForm(formId: "c", payload: {}) { id } ...F } fragment F on Mutation { b: submitForm(formId: "c", payload: {}) { id } }`, 2},
		{`mutation Submit { ... on Mutation { a: submitForm(formId: "c", payload: {}) { id } } b: submitForm(formId: "c", payload: {}) { id } }`, 2},
		// Fields sharing a response key merge into one execution.
		{`mutation Submit { submitForm(formId: "c", payload: {}) { id } submitForm(formId: "c", payload: {}) { submittedAt } }`, 1},
		{`mutation Submit { ...F ...F } fragment F on Mutation { submitForm(formId: "c", payload: {}) { id } }`, 1},
	} {
		if _, got := classifyGraphQLOperation(tc.query, "Submit"); got != tc.want {
			t.Fatalf("expected %d submitForm executions, got %d: %s", tc.want, got, tc.query)
		}
	}
}

func TestGraphQLRateLimitRejectsMultipleFormSubmissions(t *testing.T) {
	SetRateLimitingForTests(true)
	t.Cleanup(func() { SetRateLimitingForTests(true) })

	calls := 0
	handler := GraphQLRateLimit(5, 5, time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/site/graphql", strings.NewReader(
		`{"query":"mutation Submit { a: submitForm(formId: \"c\", payload: {}) { id } b: submitForm(formId: \"c\", payload: {}) { id } }"}`,
	))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.45:1234"
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for aliased form submissions, got %d: %s", rr.Code, rr.Body.String())
	}
	if calls != 0 {
		t.Fatal("aliased form submissions reached the GraphQL handler")
	}
}

func TestGraphQLRateLimitExemptsAPIKeyQueriesButNotFormSubmissions(t *testing.T) {
	SetRateLimitingForTests(true)
	t.Cleanup(func() { SetRateLimitingForTests(true) })

	handler := GraphQLRateLimit(1, 1, time.Minute)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	request := func(body string, withKey bool) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/site/graphql", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100.46:1234"
		if withKey {
			req = req.WithContext(context.WithValue(req.Context(), APIKeyContextKey, &APIKeyInfo{ID: "key", SiteID: "site"}))
		}
		return req
	}
	queryBody := `{"query":"query Content { content(type: \"posts\") { total } }"}`
	formBody := `{"query":"mutation Submit { submitForm(formKey: \"contact\", data: {}) { id } }"}`

	for _, tc := range []struct {
		name    string
		body    string
		withKey bool
		want    int
	}{
		{name: "keyed query", body: queryBody, withKey: true, want: http.StatusNoContent},
		{name: "keyed query beyond the limit", body: queryBody, withKey: true, want: http.StatusNoContent},
		{name: "anonymous query", body: queryBody, want: http.StatusNoContent},
		{name: "anonymous query beyond the limit", body: queryBody, want: http.StatusTooManyRequests},
		{name: "keyed form submission", body: formBody, withKey: true, want: http.StatusNoContent},
		{name: "keyed form submission beyond the limit", body: formBody, withKey: true, want: http.StatusTooManyRequests},
	} {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, request(tc.body, tc.withKey))
		if rr.Code != tc.want {
			t.Fatalf("%s: expected %d, got %d: %s", tc.name, tc.want, rr.Code, rr.Body.String())
		}
	}
}

// Peek reports a key's budget without spending it, so limits that count
// only failures can refuse a caller before doing the work that might fail.
func TestRateLimiterPeekDoesNotCount(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := newRateLimiter(2, time.Minute)

	for i := 0; i < 5; i++ {
		if result := limiter.peek("203.0.113.9", start); !result.Allowed || result.Remaining != 2 {
			t.Fatalf("peek %d spent budget: %+v", i+1, result)
		}
	}
	limiter.allow("203.0.113.9", start)
	limiter.allow("203.0.113.9", start)
	blocked := limiter.peek("203.0.113.9", start.Add(15*time.Second))
	if blocked.Allowed || blocked.RetryAfter != 45*time.Second {
		t.Fatalf("expected exhausted key with 45s left, got %+v", blocked)
	}
	if result := limiter.peek("203.0.113.9", start.Add(time.Minute)); !result.Allowed {
		t.Fatalf("expected a fresh window, got %+v", result)
	}
}
