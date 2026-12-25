package netguard

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var dnsLabelPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

type Policy struct {
	// AllowedSchemes lists permitted URL schemes (lowercase). Empty means https only.
	AllowedSchemes []string
	// AllowedPorts maps scheme -> permitted ports. Empty uses scheme defaults
	// (80 for http, 443 for https).
	AllowedPorts map[string][]int
	// AllowUserInfo permits userinfo in URLs. Importers and webhooks reject it.
	AllowUserInfo bool
	// AllowFragment permits URL fragments. Webhooks reject fragments.
	AllowFragment bool
	// MaxURLLength caps the raw URL string length. Zero means 2048.
	MaxURLLength int
	// MaxRedirects caps followed redirects. Zero means 3.
	MaxRedirects int
	// DialTimeout bounds TCP connect attempts. Zero means 5s.
	DialTimeout time.Duration
	// RequestTimeout bounds the full HTTP round trip. Zero means 60s.
	RequestTimeout time.Duration
	// ResponseHeaderTimeout bounds waiting for response headers. Zero uses RequestTimeout.
	ResponseHeaderTimeout time.Duration
	// MaxResponseHeaderBytes caps response headers. Zero means 64 KiB.
	MaxResponseHeaderBytes int64
	// ResolveTimeout bounds DNS lookups. Zero means 2s.
	ResolveTimeout time.Duration
}

// DefaultImporterPolicy is the SSRF policy for migration media downloads:
// http/https on ports 80/443, no credentials, no env proxy, public IPs only.
func DefaultImporterPolicy() Policy {
	return Policy{
		AllowedSchemes:         []string{"http", "https"},
		AllowedPorts:           map[string][]int{"http": {80}, "https": {443}},
		AllowUserInfo:          false,
		AllowFragment:          true,
		MaxURLLength:           2048,
		MaxRedirects:           3,
		DialTimeout:            5 * time.Second,
		RequestTimeout:         60 * time.Second,
		ResponseHeaderTimeout:  60 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		ResolveTimeout:         2 * time.Second,
	}
}

// DefaultWebhookPolicy allows HTTPS to public destinations, with short timeouts.
func DefaultWebhookPolicy() Policy {
	return Policy{
		AllowedSchemes:         []string{"https"},
		AllowedPorts:           map[string][]int{"https": {443}},
		AllowUserInfo:          false,
		AllowFragment:          false,
		MaxURLLength:           2048,
		MaxRedirects:           3,
		DialTimeout:            5 * time.Second,
		RequestTimeout:         10 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		ResolveTimeout:         2 * time.Second,
	}
}

func (p Policy) schemes() []string {
	if len(p.AllowedSchemes) == 0 {
		return []string{"https"}
	}
	out := make([]string, 0, len(p.AllowedSchemes))
	for _, scheme := range p.AllowedSchemes {
		scheme = strings.ToLower(strings.TrimSpace(scheme))
		if scheme != "" {
			out = append(out, scheme)
		}
	}
	if len(out) == 0 {
		return []string{"https"}
	}
	return out
}

func (p Policy) maxURLLength() int {
	if p.MaxURLLength <= 0 {
		return 2048
	}
	return p.MaxURLLength
}

func (p Policy) maxRedirects() int {
	if p.MaxRedirects <= 0 {
		return 3
	}
	return p.MaxRedirects
}

func (p Policy) dialTimeout() time.Duration {
	if p.DialTimeout <= 0 {
		return 5 * time.Second
	}
	return p.DialTimeout
}

func (p Policy) requestTimeout() time.Duration {
	if p.RequestTimeout <= 0 {
		return 60 * time.Second
	}
	return p.RequestTimeout
}

func (p Policy) responseHeaderTimeout() time.Duration {
	if p.ResponseHeaderTimeout <= 0 {
		return p.requestTimeout()
	}
	return p.ResponseHeaderTimeout
}

func (p Policy) maxResponseHeaderBytes() int64 {
	if p.MaxResponseHeaderBytes <= 0 {
		return 64 << 10
	}
	return p.MaxResponseHeaderBytes
}

func (p Policy) resolveTimeout() time.Duration {
	if p.ResolveTimeout <= 0 {
		return 2 * time.Second
	}
	return p.ResolveTimeout
}

func (p Policy) allowedPortsFor(scheme string) []int {
	if ports, ok := p.AllowedPorts[scheme]; ok && len(ports) > 0 {
		return ports
	}
	switch scheme {
	case "http":
		return []int{80}
	default:
		return []int{443}
	}
}

// ValidateURL checks static URL shape against policy without DNS resolution.
func ValidateURL(raw string, policy Policy) error {
	if len(raw) == 0 || len(raw) > policy.maxURLLength() {
		return fmt.Errorf("URL is required and must be at most %d characters", policy.maxURLLength())
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		return fmt.Errorf("URL must be a valid absolute URL")
	}
	scheme := strings.ToLower(parsed.Scheme)
	allowed := false
	for _, candidate := range policy.schemes() {
		if scheme == candidate {
			allowed = true
			break
		}
	}
	if !allowed {
		return fmt.Errorf("URL scheme must be one of: %s", strings.Join(policy.schemes(), ", "))
	}
	if !policy.AllowUserInfo && parsed.User != nil {
		return fmt.Errorf("URL cannot contain credentials")
	}
	if !policy.AllowFragment && parsed.Fragment != "" {
		return fmt.Errorf("URL cannot contain a fragment")
	}
	port := parsed.Port()
	if port == "" {
		switch scheme {
		case "http":
			port = "80"
		default:
			port = "443"
		}
	}
	portNum, err := strconv.Atoi(port)
	if err != nil {
		return fmt.Errorf("URL port is invalid")
	}
	portOK := false
	for _, allowedPort := range policy.allowedPortsFor(scheme) {
		if portNum == allowedPort {
			portOK = true
			break
		}
	}
	if !portOK {
		return fmt.Errorf("URL port is not permitted for %s", scheme)
	}
	host := parsed.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if !IsPublicIP(ip) {
			return fmt.Errorf("URL must use a public IP address")
		}
	} else if !isDNSName(host) {
		return fmt.Errorf("URL host must be a valid DNS name or public IP")
	}
	return nil
}

// ValidateResolvedURL validates static shape then re-checks every DNS answer.
func ValidateResolvedURL(ctx context.Context, resolver Resolver, target *url.URL, policy Policy) error {
	if target == nil {
		return fmt.Errorf("destination is missing")
	}
	if err := ValidateURL(target.String(), policy); err != nil {
		return err
	}
	host := target.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if !IsPublicIP(ip) {
			return fmt.Errorf("destination resolves to a non-public address")
		}
		return nil
	}
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	resolveCtx, cancel := context.WithTimeout(ctx, policy.resolveTimeout())
	defer cancel()
	addresses, err := resolver.LookupIPAddr(resolveCtx, host)
	if err != nil || len(addresses) == 0 {
		return fmt.Errorf("destination DNS resolution failed")
	}
	for _, address := range addresses {
		if !IsPublicIP(address.IP) {
			return fmt.Errorf("destination DNS includes a non-public address")
		}
	}
	return nil
}

func isDNSName(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !dnsLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}
