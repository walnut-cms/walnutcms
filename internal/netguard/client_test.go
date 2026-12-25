package netguard

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// A proxied client must send every request to the proxy in absolute form and
// never dial the destination itself.
func TestProxiedClientSendsRequestsThroughProxy(t *testing.T) {
	var seen string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.URL.String()
		_, _ = io.WriteString(w, "ok")
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}

	client := NewProxiedClient(DefaultImporterPolicy(), proxyURL).HTTPClient()
	resp, err := client.Get("http://media.example.com/image.jpg")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if seen != "http://media.example.com/image.jpg" {
		t.Fatalf("proxy saw %q, want the absolute destination URL", seen)
	}
}

func TestProxiedClientRejectsUnsafeRedirects(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1/secret", http.StatusTemporaryRedirect)
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}

	client := NewProxiedClient(DefaultImporterPolicy(), proxyURL).HTTPClient()
	if resp, err := client.Get("http://media.example.com/image.jpg"); err == nil {
		_ = resp.Body.Close()
		t.Fatal("redirect to a private address was followed")
	}
}

func TestCheckRedirectAllowsMethodChangingRedirectsOnlyForReads(t *testing.T) {
	redirectFrom := func(method string, status int) error {
		original := httptest.NewRequest(method, "https://media.example.com/a.jpg", nil)
		next := httptest.NewRequest(http.MethodGet, "https://cdn.example.com/a.jpg", nil)
		next.Response = &http.Response{StatusCode: status}
		return checkRedirect(next, []*http.Request{original}, DefaultImporterPolicy())
	}
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect} {
		if err := redirectFrom(http.MethodGet, status); err != nil {
			t.Errorf("GET redirect %d rejected: %v", status, err)
		}
	}
	if err := redirectFrom(http.MethodPost, http.StatusFound); err == nil {
		t.Error("302 after POST was followed; it would drop the request body")
	}
	if err := redirectFrom(http.MethodPost, http.StatusTemporaryRedirect); err != nil {
		t.Errorf("307 after POST rejected: %v", err)
	}
}
