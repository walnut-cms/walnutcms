package pluginegress

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPAuthorizerMapsCMSAnswers(t *testing.T) {
	for _, tc := range []struct {
		status  int
		body    string
		wantRun string
		denied  bool
	}{
		{http.StatusOK, `{"data":{"run_id":"run-1","plugin_id":"sidecar.x"}}`, "run-1", false},
		{http.StatusUnauthorized, `{}`, "", true},
		{http.StatusForbidden, `{}`, "", true},
		{http.StatusInternalServerError, `{}`, "", false},
		{http.StatusOK, `{"data":{}}`, "", false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != AuthorizePath || r.Header.Get("Authorization") != "Bearer cmsp_t" {
				t.Errorf("unexpected request %s %q", r.URL.Path, r.Header.Get("Authorization"))
			}
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}))
		runID, err := NewHTTPAuthorizer(server.URL).AuthorizeEgress(context.Background(), "cmsp_t")
		server.Close()
		if runID != tc.wantRun {
			t.Errorf("status %d: run %q, want %q", tc.status, runID, tc.wantRun)
		}
		if tc.denied != errors.Is(err, ErrDenied) {
			t.Errorf("status %d: error %v, denied want %t", tc.status, err, tc.denied)
		}
		if tc.wantRun == "" && err == nil {
			t.Errorf("status %d: expected an error", tc.status)
		}
	}
}
