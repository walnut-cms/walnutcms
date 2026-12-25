package systemupdate

import (
	"net/http/httptest"
	"testing"
)

func TestProbeIdentityIsOnlyForDirectLoopbackRequests(t *testing.T) {
	for _, example := range []struct {
		name, remote, forwarded string
		visible                 bool
	}{
		{"controller probe", "127.0.0.1:41000", "", true},
		{"IPv6 controller probe", "[::1]:41000", "", true},
		{"reverse proxy on the same host", "127.0.0.1:41000", "203.0.113.9", false},
		{"remote client", "203.0.113.9:41000", "", false},
	} {
		request := httptest.NewRequest("GET", "/livez", nil)
		request.RemoteAddr = example.remote
		if example.forwarded != "" {
			request.Header.Set("X-Forwarded-For", example.forwarded)
		}
		response := httptest.NewRecorder()
		WriteProbeIdentity(response, request, "api")
		if visible := response.Header().Get("X-WalnutCMS-Version") != ""; visible != example.visible {
			t.Errorf("%s: identity visible = %t, want %t", example.name, visible, example.visible)
		}
	}
}
