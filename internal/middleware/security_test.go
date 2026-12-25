package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClassifyGraphQLOperationDetectsMutations(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		query         string
		operationName string
		wantMutation  bool
	}{
		{name: "query", query: `query Posts { posts { id } }`},
		{name: "mutation", query: `mutation Update { updatePost { id } }`, wantMutation: true},
		{name: "fragment before mutation", query: `fragment Fields on Post { id } mutation Update { updatePost { ...Fields } }`, operationName: "Update", wantMutation: true},
		{name: "named query among operations", query: `query Posts { posts { id } } mutation Update { updatePost { id } }`, operationName: "Posts"},
		{name: "named mutation among operations", query: `query Posts { posts { id } } mutation Update { updatePost { id } }`, operationName: "Update", wantMutation: true},
		{name: "ambiguous operations", query: `query Posts { posts { id } } query Pages { pages { id } }`, wantMutation: true},
		{name: "invalid document", query: `query {`, wantMutation: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got, _ := classifyGraphQLOperation(test.query, test.operationName); got != test.wantMutation {
				t.Fatalf("classifyGraphQLOperation() mutation = %v, want %v", got, test.wantMutation)
			}
		})
	}
}

func TestLimitRequestBodyRejectsKnownOversizeRequest(t *testing.T) {
	t.Parallel()
	called := false
	handler := LimitRequestBody(4)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	}))
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("12345"))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, req)

	if called {
		t.Fatal("oversize request reached the handler")
	}
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusRequestEntityTooLarge)
	}
}

func TestLimitRequestBodyCapsChunkedRequest(t *testing.T) {
	t.Parallel()
	handler := LimitRequestBody(4)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		if err == nil {
			t.Error("expected body read to fail at the limit")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("12345"))
	req.ContentLength = -1
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, req)
}

func TestSecurityHeaders(t *testing.T) {
	t.Parallel()
	handler := SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))

	for _, header := range []string{
		"Content-Security-Policy",
		"Permissions-Policy",
		"Referrer-Policy",
		"X-Content-Type-Options",
		"X-Frame-Options",
	} {
		if response.Header().Get(header) == "" {
			t.Errorf("missing %s header", header)
		}
	}
}
