package pluginegress

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeAuthorizer struct {
	calls  atomic.Int32
	tokens map[string]string
	err    error
}

func (f *fakeAuthorizer) AuthorizeEgress(_ context.Context, token string) (string, error) {
	f.calls.Add(1)
	if f.err != nil {
		return "", f.err
	}
	runID, ok := f.tokens[token]
	if !ok {
		return "", ErrDenied
	}
	return runID, nil
}

// publicResolver answers every name with a documentation-range public
// address; the fake dialer then connects to the local test server instead.
type publicResolver struct{}

func (publicResolver) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
}

type privateResolver struct{}

func (privateResolver) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return []net.IPAddr{{IP: net.ParseIP("10.0.0.5")}}, nil
}

func newTestProxy(t *testing.T, auth Authorizer, cfg Config, target string) *httptest.Server {
	t.Helper()
	proxy := New(auth, cfg)
	proxy.SetDialer(publicResolver{}, func(ctx context.Context, network, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, network, target)
	})
	server := httptest.NewServer(proxy)
	t.Cleanup(server.Close)
	return server
}

func basicAuth(token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("run:"+token))
}

func proxiedClient(t *testing.T, proxyURL, token string) *http.Client {
	t.Helper()
	parsed, err := url.Parse(proxyURL)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		parsed.User = url.UserPassword("run", token)
	}
	return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(parsed)}, Timeout: 5 * time.Second}
}

func TestProxyForwardsApprovedRequestsWithoutCredentials(t *testing.T) {
	var sawProxyAuth atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawProxyAuth.Store(r.Header.Get("Proxy-Authorization") != "")
		_, _ = io.WriteString(w, "hello")
	}))
	defer upstream.Close()
	auth := &fakeAuthorizer{tokens: map[string]string{"cmsp_ok": "run-1"}}
	proxy := newTestProxy(t, auth, Config{}, upstream.Listener.Addr().String())

	resp, err := proxiedClient(t, proxy.URL, "cmsp_ok").Get("http://media.example.com/a.jpg")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "hello" {
		t.Fatalf("got %d %q, want 200 hello", resp.StatusCode, body)
	}
	if sawProxyAuth.Load() {
		t.Fatal("the run token was forwarded to the destination")
	}
}

func TestProxyRequiresAndChecksTheRunToken(t *testing.T) {
	auth := &fakeAuthorizer{tokens: map[string]string{"cmsp_ok": "run-1"}}
	proxy := newTestProxy(t, auth, Config{}, "127.0.0.1:1")

	resp, err := proxiedClient(t, proxy.URL, "").Get("http://media.example.com/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("no token: got %d, want 407", resp.StatusCode)
	}

	for range 2 {
		resp, err = proxiedClient(t, proxy.URL, "cmsp_denied").Get("http://media.example.com/")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("denied token: got %d, want 403", resp.StatusCode)
		}
	}
	if calls := auth.calls.Load(); calls != 1 {
		t.Fatalf("authorizer called %d times, want the denial cached after 1", calls)
	}
}

func TestProxyFailsClosedWhenAuthorizationIsUnavailable(t *testing.T) {
	auth := &fakeAuthorizer{err: errors.New("cms unreachable")}
	proxy := newTestProxy(t, auth, Config{}, "127.0.0.1:1")
	resp, err := proxiedClient(t, proxy.URL, "cmsp_ok").Get("http://media.example.com/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("got %d, want 502", resp.StatusCode)
	}
}

func TestProxyRejectsDisallowedPortsAndPrivateDestinations(t *testing.T) {
	auth := &fakeAuthorizer{tokens: map[string]string{"cmsp_ok": "run-1"}}
	proxy := newTestProxy(t, auth, Config{}, "127.0.0.1:1")

	resp, err := proxiedClient(t, proxy.URL, "cmsp_ok").Get("http://media.example.com:5432/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("port 5432: got %d, want 403", resp.StatusCode)
	}

	private := New(auth, Config{})
	private.SetDialer(privateResolver{}, nil)
	server := httptest.NewServer(private)
	defer server.Close()
	status := connect(t, server.Listener.Addr().String(), "internal.example.com:443", "cmsp_ok")
	if status != http.StatusBadGateway {
		t.Fatalf("private CONNECT: got %d, want 502", status)
	}
}

func TestProxyLimitsConnectionsPerRun(t *testing.T) {
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	go func() {
		for {
			conn, err := upstream.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, conn) }()
		}
	}()
	auth := &fakeAuthorizer{tokens: map[string]string{"cmsp_ok": "run-1"}}
	proxy := newTestProxy(t, auth, Config{MaxConnsPerRun: 1}, upstream.Addr().String())
	address := strings.TrimPrefix(proxy.URL, "http://")

	held, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	fmt.Fprintf(held, "CONNECT media.example.com:443 HTTP/1.1\r\nHost: media.example.com:443\r\nProxy-Authorization: %s\r\n\r\n", basicAuth("cmsp_ok"))
	resp, err := http.ReadResponse(bufio.NewReader(held), nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("first tunnel: %v %v", resp, err)
	}

	if status := connect(t, address, "media.example.com:443", "cmsp_ok"); status != http.StatusTooManyRequests {
		t.Fatalf("second tunnel: got %d, want 429", status)
	}
}

func connect(t *testing.T, proxyAddress, target, token string) int {
	t.Helper()
	conn, err := net.Dial("tcp", proxyAddress)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: %s\r\n\r\n", target, target, basicAuth(token))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestProxyToken(t *testing.T) {
	for _, tc := range []struct {
		header, want string
	}{
		{basicAuth("cmsp_a"), "cmsp_a"},
		{"Bearer cmsp_b", "cmsp_b"},
		{"Basic !!!", ""},
		{"Basic " + base64.StdEncoding.EncodeToString([]byte("nocolon")), ""},
		{"", ""},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
		if tc.header != "" {
			r.Header.Set("Proxy-Authorization", tc.header)
		}
		if got := proxyToken(r); got != tc.want {
			t.Errorf("proxyToken(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}
}

// A download keeps the client silent while data flows to it. The tunnel must
// stay open as long as either direction moves data, and close once both idle.
func TestSpliceIdlesOnlyWhenBothDirectionsAreQuiet(t *testing.T) {
	const idle = 200 * time.Millisecond
	client, clientSide := net.Pipe()
	upstreamSide, upstream := net.Pipe()
	defer client.Close()
	defer upstream.Close()
	go spliceFor(clientSide, upstreamSide, idle, time.Minute)

	const chunks = 12 // 600ms of data, three times the idle timeout
	go func() {
		for range chunks {
			if _, err := upstream.Write([]byte("x")); err != nil {
				return
			}
			time.Sleep(idle / 4)
		}
	}()
	buf := make([]byte, 1)
	for i := range chunks {
		_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := client.Read(buf); err != nil {
			t.Fatalf("tunnel closed during a download after %d chunks: %v", i, err)
		}
	}

	// With nothing moving either way, the tunnel closes after the timeout.
	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := client.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("idle tunnel read = %v, want io.EOF", err)
	}
}
