package clientip

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseTrustConfigMutualExclusion(t *testing.T) {
	t.Parallel()
	if _, err := ParseTrustConfig("10.0.0.0/8", 1); err == nil {
		t.Fatal("expected mutual exclusion error")
	}
	if _, err := ParseTrustConfig("", -1); err == nil {
		t.Fatal("expected negative hops error")
	}
	if _, err := ParseTrustConfig("not-a-cidr", 0); err == nil {
		t.Fatal("expected invalid cidr error")
	}
	cfg, err := ParseTrustConfig("127.0.0.1, 10.0.0.0/8", 0)
	if err != nil {
		t.Fatalf("ParseTrustConfig: %v", err)
	}
	if len(cfg.TrustedProxyCIDRs) != 2 {
		t.Fatalf("expected 2 cidrs, got %d", len(cfg.TrustedProxyCIDRs))
	}
	cfg, err = ParseTrustConfig("", 2)
	if err != nil {
		t.Fatalf("ParseTrustConfig hops: %v", err)
	}
	if cfg.TrustedProxyHops != 2 {
		t.Fatalf("expected hops=2, got %d", cfg.TrustedProxyHops)
	}
}

func TestResolveIgnoresHeadersWithoutTrust(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.10:1234"
	req.Header.Set("X-Forwarded-For", "198.51.100.1")
	if got := Resolve(req, TrustConfig{}); got != "203.0.113.10" {
		t.Fatalf("got %q", got)
	}
}

func TestResolveTrustedCIDR(t *testing.T) {
	t.Parallel()
	cfg, err := ParseTrustConfig("10.0.0.0/8", 0)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.1.2.3:443"
	req.Header.Set("X-Forwarded-For", "198.51.100.7, 10.1.2.3")
	if got := Resolve(req, cfg); got != "198.51.100.7" {
		t.Fatalf("got %q", got)
	}

	req.RemoteAddr = "203.0.113.9:443"
	if got := Resolve(req, cfg); got != "203.0.113.9" {
		t.Fatalf("untrusted peer should ignore headers, got %q", got)
	}
}

func TestResolveTrustedCIDRRejectsSpoofedLeftmostAddress(t *testing.T) {
	t.Parallel()
	cfg, err := ParseTrustConfig("10.0.0.0/8", 0)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.2:443"
	// The trusted proxy appended the real peer to an attacker-supplied XFF.
	req.Header.Set("X-Forwarded-For", "192.0.2.99, 198.51.100.25")
	if got := Resolve(req, cfg); got != "198.51.100.25" {
		t.Fatalf("expected first untrusted address from right, got %q", got)
	}
}

func TestResolveTrustedCIDRChain(t *testing.T) {
	t.Parallel()
	cfg, err := ParseTrustConfig("10.0.0.0/8, 2001:db8:1::/48", 0)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "[2001:db8:1::2]:443"
	req.Header.Set("X-Forwarded-For", "2001:db8:ffff::42, 10.1.0.3")
	if got := Resolve(req, cfg); got != "2001:db8:ffff::42" {
		t.Fatalf("expected IPv6 client, got %q", got)
	}
}

func TestResolveTrustedHops(t *testing.T) {
	t.Parallel()
	cfg := TrustConfig{TrustedProxyHops: 1}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.1:443"
	req.Header.Set("X-Forwarded-For", "198.51.100.9")
	if got := Resolve(req, cfg); got != "198.51.100.9" {
		t.Fatalf("got %q", got)
	}
}

func TestResolveTrustedHopsCountsDirectPeer(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.2:443"
	req.Header.Set("X-Forwarded-For", "198.51.100.9, 10.0.0.1")

	if got := Resolve(req, TrustConfig{TrustedProxyHops: 1}); got != "10.0.0.1" {
		t.Fatalf("one hop should return the next untrusted peer, got %q", got)
	}
	if got := Resolve(req, TrustConfig{TrustedProxyHops: 2}); got != "198.51.100.9" {
		t.Fatalf("two hops should return the client, got %q", got)
	}
}

func TestMiddlewareStoresIP(t *testing.T) {
	t.Parallel()
	handler := Middleware(TrustConfig{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := FromRequest(r); got != "203.0.113.50" {
			t.Errorf("FromRequest=%q", got)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.50:9999"
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
}
