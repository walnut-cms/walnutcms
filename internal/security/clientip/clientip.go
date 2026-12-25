package clientip

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
)

type contextKey struct{}

// TrustConfig controls how forwarded client IP headers are interpreted.
// CIDR mode and hop mode are mutually exclusive; both empty/zero means
// ignore forwarding headers and use the direct peer address.
type TrustConfig struct {
	TrustedProxyCIDRs []*net.IPNet
	TrustedProxyHops  int
}

func ParseTrustConfig(cidrsCSV string, hops int) (TrustConfig, error) {
	cidrsCSV = strings.TrimSpace(cidrsCSV)
	if hops < 0 {
		return TrustConfig{}, fmt.Errorf("TRUSTED_PROXY_HOPS cannot be negative")
	}
	if cidrsCSV != "" && hops > 0 {
		return TrustConfig{}, fmt.Errorf("TRUSTED_PROXY_CIDRS and TRUSTED_PROXY_HOPS are mutually exclusive")
	}

	cfg := TrustConfig{TrustedProxyHops: hops}
	if cidrsCSV == "" {
		return cfg, nil
	}
	for _, part := range strings.Split(cidrsCSV, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			if strings.Contains(part, ":") {
				part += "/128"
			} else {
				part += "/32"
			}
		}
		_, network, err := net.ParseCIDR(part)
		if err != nil {
			return TrustConfig{}, fmt.Errorf("invalid TRUSTED_PROXY_CIDRS entry %q: %w", part, err)
		}
		cfg.TrustedProxyCIDRs = append(cfg.TrustedProxyCIDRs, network)
	}
	return cfg, nil
}

// Middleware resolves the canonical client IP once per request and stores it
// in the request context for audit logs, rate limiting, and related controls.
func Middleware(cfg TrustConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := Resolve(r, cfg)
			ctx := context.WithValue(r.Context(), contextKey{}, ip)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// FromContext returns the canonical client IP placed by Middleware.
// If middleware was not installed, it falls back to the direct peer address.
func FromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if ip, ok := ctx.Value(contextKey{}).(string); ok && ip != "" {
		return ip
	}
	return ""
}

// FromRequest returns the context IP when present, otherwise resolves from the
// request using an empty trust config (direct peer only).
func FromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	if ip := FromContext(r.Context()); ip != "" {
		return ip
	}
	return directPeerIP(r)
}

// Resolve computes the client IP according to cfg without requiring middleware.
func Resolve(r *http.Request, cfg TrustConfig) string {
	peer := directPeerIP(r)
	if len(cfg.TrustedProxyCIDRs) == 0 && cfg.TrustedProxyHops == 0 {
		return peer
	}

	forwarded := forwardedChain(r)
	if len(forwarded) == 0 {
		return peer
	}

	if len(cfg.TrustedProxyCIDRs) > 0 {
		if !ipInNetworks(peer, cfg.TrustedProxyCIDRs) {
			return peer
		}
		// Walk from the trusted direct peer toward the client. The first address
		// outside the trusted proxy networks is canonical. This prevents a
		// client-supplied leftmost value from winning when a proxy appends XFF.
		for i := len(forwarded) - 1; i >= 0; i-- {
			if !ipInNetworks(forwarded[i], cfg.TrustedProxyCIDRs) {
				return forwarded[i]
			}
		}
		return forwarded[0]
	}

	// Hop mode counts the direct peer as the first rightmost proxy hop. XFF
	// does not include that peer, so move left by N-1 entries.
	hops := cfg.TrustedProxyHops
	idx := len(forwarded) - hops
	if idx <= 0 {
		return forwarded[0]
	}
	return forwarded[idx]
}

func directPeerIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	if ip := net.ParseIP(r.RemoteAddr); ip != nil {
		return ip.String()
	}
	return r.RemoteAddr
}

func forwardedChain(r *http.Request) []string {
	var out []string
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		for _, part := range strings.Split(xff, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if ip := net.ParseIP(part); ip != nil {
				out = append(out, ip.String())
			}
		}
	}
	if len(out) == 0 {
		if xri := strings.TrimSpace(r.Header.Get("X-Real-Ip")); xri != "" {
			if ip := net.ParseIP(xri); ip != nil {
				out = append(out, ip.String())
			}
		}
	}
	return out
}

func ipInNetworks(ipStr string, networks []*net.IPNet) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	for _, network := range networks {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}
