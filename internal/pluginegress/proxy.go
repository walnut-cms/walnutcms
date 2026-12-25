// Package pluginegress is the forward proxy that gives sidecar plugins
// internet access. Plugins have no direct route out; a plugin approved for
// network:public sends its requests here with its run token, and the proxy
// connects only to public addresses on web ports. Private, loopback, and
// cloud metadata addresses are never reachable through it.
package pluginegress

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/walnut-cms/walnutcms/internal/netguard"
)

// Authorizer decides whether a plugin token may use the internet.
type Authorizer interface {
	// AuthorizeEgress returns the run ID for an allowed token, ErrDenied for
	// a token without network:public, or another error when it cannot tell.
	AuthorizeEgress(ctx context.Context, token string) (string, error)
}

var ErrDenied = errors.New("egress denied")

const (
	allowCacheTTL = 30 * time.Second
	denyCacheTTL  = 5 * time.Second
	// maxTunnelLifetime bounds one CONNECT tunnel; large downloads fit, and
	// a leaked connection cannot outlive a run by much.
	maxTunnelLifetime = time.Hour
	tunnelIdleTimeout = 5 * time.Minute
	dialTimeout       = 10 * time.Second
	resolveTimeout    = 3 * time.Second
	maxCacheEntries   = 4096
)

// Config tunes the proxy. Zero values take safe defaults.
type Config struct {
	// AllowedPorts lists destination ports. Empty means 80 and 443.
	AllowedPorts []int
	// MaxConnsPerRun caps concurrent connections of one run. Zero means 32.
	MaxConnsPerRun int
	// MaxConns caps all concurrent connections. Zero means 512.
	MaxConns int
}

// Proxy is an http.Handler implementing CONNECT and absolute-form HTTP
// proxying with per-run authorization.
type Proxy struct {
	authorizer   Authorizer
	allowedPorts map[string]bool
	maxPerRun    int
	resolver     netguard.Resolver
	dial         netguard.DialFunc
	transport    *http.Transport
	global       chan struct{}

	mu      sync.Mutex
	cache   map[[32]byte]cacheEntry
	perRun  map[string]int
	nowFunc func() time.Time
}

type cacheEntry struct {
	runID   string
	allowed bool
	expires time.Time
}

func New(authorizer Authorizer, cfg Config) *Proxy {
	ports := cfg.AllowedPorts
	if len(ports) == 0 {
		ports = []int{80, 443}
	}
	allowed := make(map[string]bool, len(ports))
	for _, port := range ports {
		allowed[strconv.Itoa(port)] = true
	}
	maxPerRun := cfg.MaxConnsPerRun
	if maxPerRun <= 0 {
		maxPerRun = 32
	}
	maxConns := cfg.MaxConns
	if maxConns <= 0 {
		maxConns = 512
	}
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	p := &Proxy{
		authorizer:   authorizer,
		allowedPorts: allowed,
		maxPerRun:    maxPerRun,
		resolver:     net.DefaultResolver,
		dial:         dialer.DialContext,
		global:       make(chan struct{}, maxConns),
		cache:        make(map[[32]byte]cacheEntry),
		perRun:       make(map[string]int),
		nowFunc:      time.Now,
	}
	p.transport = &http.Transport{
		Proxy:                 nil,
		DialContext:           p.dialPublic,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          64,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 2 * time.Minute,
		TLSHandshakeTimeout:   10 * time.Second,
	}
	return p
}

// SetDialer overrides DNS and dialing (tests).
func (p *Proxy) SetDialer(resolver netguard.Resolver, dial netguard.DialFunc) {
	if resolver != nil {
		p.resolver = resolver
	}
	if dial != nil {
		p.dial = dial
	}
}

func (p *Proxy) dialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	return netguard.DialPublic(ctx, p.resolver, p.dial, resolveTimeout, network, address)
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := proxyToken(r)
	if token == "" {
		w.Header().Set("Proxy-Authenticate", `Basic realm="walnut-plugin-egress"`)
		http.Error(w, "proxy authentication required", http.StatusProxyAuthRequired)
		return
	}
	runID, err := p.authorize(r.Context(), token)
	if err != nil {
		if errors.Is(err, ErrDenied) {
			http.Error(w, "this plugin is not allowed to access the internet", http.StatusForbidden)
			return
		}
		slog.Warn("Plugin egress authorization unavailable", "error", err)
		http.Error(w, "egress authorization unavailable", http.StatusBadGateway)
		return
	}

	host := r.Host
	if r.Method != http.MethodConnect {
		if r.URL == nil || !r.URL.IsAbs() || r.URL.Scheme != "http" {
			http.Error(w, "only absolute http:// URLs or CONNECT are supported", http.StatusBadRequest)
			return
		}
		host = r.URL.Host
	}
	address, ok := p.destination(host, r.Method == http.MethodConnect)
	if !ok {
		http.Error(w, "destination port is not allowed", http.StatusForbidden)
		return
	}

	release, ok := p.acquire(runID)
	if !ok {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "too many connections", http.StatusTooManyRequests)
		return
	}
	defer release()

	if r.Method == http.MethodConnect {
		p.tunnel(w, r, address, runID)
		return
	}
	p.forward(w, r)
}

func (p *Proxy) destination(host string, connect bool) (string, bool) {
	hostname, port, err := net.SplitHostPort(host)
	if err != nil {
		if connect {
			return "", false
		}
		hostname, port = host, "80"
	}
	if hostname == "" || !p.allowedPorts[port] {
		return "", false
	}
	return net.JoinHostPort(hostname, port), true
}

func (p *Proxy) tunnel(w http.ResponseWriter, r *http.Request, address, runID string) {
	ctx, cancel := context.WithTimeout(r.Context(), dialTimeout+resolveTimeout)
	upstream, err := p.dialPublic(ctx, "tcp", address)
	cancel()
	if err != nil {
		slog.Info("Plugin egress connection refused", "run_id", runID, "destination", address, "error", err)
		http.Error(w, "destination is not reachable or not public", http.StatusBadGateway)
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "tunneling unsupported", http.StatusInternalServerError)
		return
	}
	client, buffered, err := hijacker.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		_ = client.Close()
		_ = upstream.Close()
		return
	}
	if buffered != nil && buffered.Reader.Buffered() > 0 {
		pending := make([]byte, buffered.Reader.Buffered())
		if _, err := io.ReadFull(buffered.Reader, pending); err == nil {
			_, _ = upstream.Write(pending)
		}
	}
	splice(client, upstream)
}

// splice copies both ways until either side closes, the tunnel idles, or it
// reaches its lifetime.
func splice(a, b net.Conn) {
	spliceFor(a, b, tunnelIdleTimeout, maxTunnelLifetime)
}

// spliceFor is splice with explicit limits. Idleness is judged across the
// whole tunnel, not per direction: during a download the client sends
// nothing while data flows to it, and that must not end the tunnel.
func spliceFor(a, b net.Conn, idleTimeout, lifetime time.Duration) {
	start := time.Now()
	deadline := start.Add(lifetime)
	// Offset from start of the last data moved in either direction. Offsets
	// from start keep the monotonic clock, so a wall clock jump cannot end or
	// extend a tunnel.
	var lastActive atomic.Int64
	idleAt := func() time.Time {
		idle := start.Add(time.Duration(lastActive.Load()) + idleTimeout)
		if idle.After(deadline) {
			idle = deadline
		}
		return idle
	}
	var once sync.Once
	closeBoth := func() {
		_ = a.Close()
		_ = b.Close()
	}
	copyHalf := func(dst, src net.Conn, done chan<- struct{}) {
		buf := make([]byte, 32<<10)
		for {
			_ = src.SetReadDeadline(idleAt())
			n, err := src.Read(buf)
			if n > 0 {
				lastActive.Store(int64(time.Since(start)))
				_ = dst.SetWriteDeadline(idleAt())
				if _, writeErr := dst.Write(buf[:n]); writeErr != nil {
					break
				}
			}
			if err != nil {
				// This side timed out, but the other direction may have moved
				// data meanwhile: wait on until the tunnel as a whole idles.
				if errors.Is(err, os.ErrDeadlineExceeded) && time.Now().Before(idleAt()) {
					continue
				}
				break
			}
		}
		once.Do(closeBoth)
		done <- struct{}{}
	}
	done := make(chan struct{}, 2)
	go copyHalf(a, b, done)
	go copyHalf(b, a, done)
	<-done
	<-done
}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request) {
	outbound := r.Clone(r.Context())
	outbound.RequestURI = ""
	outbound.Header.Del("Proxy-Authorization")
	outbound.Header.Del("Proxy-Connection")
	resp, err := p.transport.RoundTrip(outbound)
	if err != nil {
		http.Error(w, "destination is not reachable or not public", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for key, values := range resp.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (p *Proxy) authorize(ctx context.Context, token string) (string, error) {
	key := sha256.Sum256([]byte(token))
	now := p.nowFunc()
	p.mu.Lock()
	entry, ok := p.cache[key]
	p.mu.Unlock()
	if ok && now.Before(entry.expires) {
		if !entry.allowed {
			return "", ErrDenied
		}
		return entry.runID, nil
	}
	authCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	runID, err := p.authorizer.AuthorizeEgress(authCtx, token)
	if err != nil && !errors.Is(err, ErrDenied) {
		return "", err
	}
	entry = cacheEntry{runID: runID, allowed: err == nil, expires: now.Add(allowCacheTTL)}
	if !entry.allowed {
		entry.expires = now.Add(denyCacheTTL)
	}
	p.mu.Lock()
	if len(p.cache) >= maxCacheEntries {
		for k, v := range p.cache {
			if !now.Before(v.expires) {
				delete(p.cache, k)
			}
		}
		if len(p.cache) >= maxCacheEntries {
			p.cache = make(map[[32]byte]cacheEntry)
		}
	}
	p.cache[key] = entry
	p.mu.Unlock()
	if !entry.allowed {
		return "", ErrDenied
	}
	return runID, nil
}

func (p *Proxy) acquire(runID string) (func(), bool) {
	select {
	case p.global <- struct{}{}:
	default:
		return nil, false
	}
	p.mu.Lock()
	if p.perRun[runID] >= p.maxPerRun {
		p.mu.Unlock()
		<-p.global
		return nil, false
	}
	p.perRun[runID]++
	p.mu.Unlock()
	return func() {
		p.mu.Lock()
		p.perRun[runID]--
		if p.perRun[runID] <= 0 {
			delete(p.perRun, runID)
		}
		p.mu.Unlock()
		<-p.global
	}, true
}

// proxyToken reads the run token from Proxy-Authorization. Basic auth
// carries it as the password (so a proxy URL like http://run:TOKEN@host
// works with standard HTTP clients); Bearer is accepted too.
func proxyToken(r *http.Request) string {
	header := strings.TrimSpace(r.Header.Get("Proxy-Authorization"))
	switch {
	case strings.HasPrefix(header, "Bearer "):
		return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	case strings.HasPrefix(header, "Basic "):
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(strings.TrimPrefix(header, "Basic ")))
		if err != nil {
			return ""
		}
		_, password, ok := strings.Cut(string(decoded), ":")
		if !ok {
			return ""
		}
		return password
	}
	return ""
}

func Server(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
}
