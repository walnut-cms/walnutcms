package middleware

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type countingReader struct {
	reader io.Reader
	read   int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	c.read += n
	return n, err
}

func TestRequireRecentReauthenticationReadsRejectedBody(t *testing.T) {
	const size = 2 << 20 // larger than net/http drains on its own
	body := &countingReader{reader: strings.NewReader(strings.Repeat("x", size))}
	request := httptest.NewRequest(http.MethodPost, "/api/plugins/sidecars/install", io.NopCloser(body))
	request = request.WithContext(context.WithValue(request.Context(), UserContextKey, &AuthUser{ID: "admin"}))
	recorder := httptest.NewRecorder()

	called := false
	RequireRecentReauthentication(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		called = true
	})).ServeHTTP(recorder, request)

	if called {
		t.Fatal("handler ran without a recent reauthentication")
	}
	if recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), "reauthentication_required") {
		t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
	}
	if body.read != size {
		t.Fatalf("read %d of %d body bytes before rejecting", body.read, size)
	}
}
