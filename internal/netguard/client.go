package netguard

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Resolver looks up host addresses. Tests inject fakes; production uses the
// default system resolver.
type Resolver interface {
	LookupIPAddr(context.Context, string) ([]net.IPAddr, error)
}

type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Client is an HTTP client that revalidates DNS at dial time, blocks private
// destinations, ignores environment proxies, and revalidates redirects.
type Client struct {
	policy      Policy
	resolver    Resolver
	dialAddress DialFunc
	httpClient  *http.Client
}

func NewClient(policy Policy) *Client {
	dialer := &net.Dialer{Timeout: policy.dialTimeout(), KeepAlive: 30 * time.Second}
	client := &Client{
		policy:      policy,
		resolver:    net.DefaultResolver,
		dialAddress: dialer.DialContext,
	}
	transport := newTransport(policy)
	transport.Proxy = nil // never honor HTTP(S)_PROXY
	transport.DialContext = client.dialContext
	client.httpClient = &http.Client{
		Transport: transport,
		Timeout:   policy.requestTimeout(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if err := checkRedirect(req, via, policy); err != nil {
				return err
			}
			return ValidateResolvedURL(req.Context(), client.resolver, req.URL, policy)
		},
	}
	return client
}

// NewProxiedClient builds a client that reaches every destination through a
// trusted egress proxy, such as the one the plugin runner gives sidecar
// plugins. The proxy resolves names and refuses private addresses, so this
// client only applies the static URL policy and never dials anything but the
// proxy. That also works where the caller has no DNS of its own.
func NewProxiedClient(policy Policy, proxy *url.URL) *Client {
	dialer := &net.Dialer{Timeout: policy.dialTimeout(), KeepAlive: 30 * time.Second}
	client := &Client{policy: policy, resolver: net.DefaultResolver, dialAddress: dialer.DialContext}
	transport := newTransport(policy)
	transport.Proxy = http.ProxyURL(proxy)
	transport.DialContext = dialer.DialContext
	client.httpClient = &http.Client{
		Transport: transport,
		Timeout:   policy.requestTimeout(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if err := checkRedirect(req, via, policy); err != nil {
				return err
			}
			return ValidateURL(req.URL.String(), policy)
		},
	}
	return client
}

// checkRedirect follows 307 and 308, which keep the method and body. A
// 301, 302, or 303 turns the request into a GET, which would silently drop
// the body of a POST such as a webhook, so those are followed only when the
// original request was already a GET or HEAD (media downloads). Every hop's
// destination is validated by the caller.
func checkRedirect(req *http.Request, via []*http.Request, policy Policy) error {
	if len(via) >= policy.maxRedirects() {
		return fmt.Errorf("too many redirects")
	}
	if req.Response == nil {
		return fmt.Errorf("unsafe redirect status")
	}
	switch req.Response.StatusCode {
	case http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return nil
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther:
		if len(via) > 0 && (via[0].Method == http.MethodGet || via[0].Method == http.MethodHead) {
			return nil
		}
	}
	return fmt.Errorf("unsafe redirect status")
}

func newTransport(policy Policy) *http.Transport {
	return &http.Transport{
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  policy.responseHeaderTimeout(),
		ExpectContinueTimeout:  time.Second,
		IdleConnTimeout:        30 * time.Second,
		MaxIdleConns:           20,
		MaxIdleConnsPerHost:    2,
		MaxResponseHeaderBytes: policy.maxResponseHeaderBytes(),
		ForceAttemptHTTP2:      true,
	}
}

func (c *Client) HTTPClient() *http.Client {
	return c.httpClient
}

// SetResolver overrides DNS resolution (tests).
func (c *Client) SetResolver(resolver Resolver) {
	if resolver == nil {
		c.resolver = net.DefaultResolver
		return
	}
	c.resolver = resolver
}

// SetDialAddress overrides the low-level dialer (tests).
func (c *Client) SetDialAddress(dial DialFunc) {
	if dial == nil {
		return
	}
	c.dialAddress = dial
}

func (c *Client) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return DialPublic(ctx, c.resolver, c.dialAddress, c.policy.resolveTimeout(), network, address)
}

// DialPublic resolves address and dials it only when every resolved address
// is public. Checking all answers, not just the one dialed, stops DNS
// rebinding tricks that mix a public and a private record. Every caller that
// connects to untrusted destinations goes through here.
func DialPublic(ctx context.Context, resolver Resolver, dial DialFunc, resolveTimeout time.Duration, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	resolveCtx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	addresses, err := resolver.LookupIPAddr(resolveCtx, host)
	if err != nil || len(addresses) == 0 {
		return nil, fmt.Errorf("destination DNS resolution failed")
	}
	for _, candidate := range addresses {
		if !IsPublicIP(candidate.IP) {
			return nil, fmt.Errorf("destination DNS includes a non-public address")
		}
	}
	var lastErr error
	for _, candidate := range addresses {
		connection, dialErr := dial(ctx, network, net.JoinHostPort(candidate.IP.String(), port))
		if dialErr == nil {
			return connection, nil
		}
		lastErr = dialErr
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, fmt.Errorf("all destination addresses failed: %w", lastErr)
}
