package agentauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/walnut-cms/walnutcms/internal/netguard"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

// A Client ID Metadata Document (CIMD) identifies an app by an HTTPS URL that
// serves its metadata. The CMS fetches it when the app starts an
// authorization, so no app has to be registered ahead of time.

const (
	maxClientMetadataBytes = 64 << 10
	clientMetadataTTL      = 5 * time.Minute
	maxCachedClients       = 512
	maxClientNameLength    = 120
)

var ErrInvalidClient = errors.New("invalid client")

type ClientMetadata struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	ClientURI               string   `json:"client_uri"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	ClientSecret            string   `json:"client_secret"`
}

// DisplayName is the name shown to people: the document's client_name, or
// the client_id host when the document has none.
func (m *ClientMetadata) DisplayName() string {
	if name := strings.TrimSpace(valueconv.StorableText(m.ClientName)); name != "" {
		if len(name) > maxClientNameLength {
			// Drops the character the limit cuts through.
			name = strings.ToValidUTF8(name[:maxClientNameLength], "")
		}
		return name
	}
	if parsed, err := url.Parse(m.ClientID); err == nil {
		return parsed.Host
	}
	return m.ClientID
}

// AllowsRedirect reports whether redirectURI exactly matches one of the
// document's redirect URIs. Loopback redirect URIs match on any port, as
// RFC 8252 requires for native apps that bind an ephemeral port.
func (m *ClientMetadata) AllowsRedirect(redirectURI string) bool {
	for _, registered := range m.RedirectURIs {
		if registered == redirectURI {
			return true
		}
		if loopbackMatches(registered, redirectURI) {
			return true
		}
	}
	return false
}

type ClientMetadataFetcher interface {
	Fetch(ctx context.Context, clientID string) (*ClientMetadata, error)
}

// ValidateClientID checks the client_id URL rules from the CIMD
// specification: HTTPS, a path, and no credentials, fragment, or dot
// segments.
func ValidateClientID(clientID string) (*url.URL, error) {
	if clientID == "" || len(clientID) > 2048 {
		return nil, fmt.Errorf("%w: client_id must be an HTTPS URL", ErrInvalidClient)
	}
	parsed, err := url.Parse(clientID)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.Opaque != "" {
		return nil, fmt.Errorf("%w: client_id must be an HTTPS URL", ErrInvalidClient)
	}
	if parsed.User != nil || parsed.Fragment != "" || strings.Contains(clientID, "#") {
		return nil, fmt.Errorf("%w: client_id must not contain credentials or a fragment", ErrInvalidClient)
	}
	if parsed.Path == "" || parsed.Path == "/" {
		return nil, fmt.Errorf("%w: client_id must include a path", ErrInvalidClient)
	}
	for _, segment := range strings.Split(parsed.Path, "/") {
		if segment == "." || segment == ".." {
			return nil, fmt.Errorf("%w: client_id must not contain dot segments", ErrInvalidClient)
		}
	}
	if cleaned := path.Clean(parsed.Path); cleaned != parsed.Path && cleaned+"/" != parsed.Path {
		return nil, fmt.Errorf("%w: client_id path is not canonical", ErrInvalidClient)
	}
	return parsed, nil
}

// ValidateRedirectURI enforces the MCP rule that redirect URIs are HTTPS or
// loopback HTTP.
func ValidateRedirectURI(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.Fragment != "" || parsed.User != nil {
		return errors.New("redirect_uri is invalid")
	}
	switch parsed.Scheme {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(parsed.Hostname()) {
			return nil
		}
	}
	return errors.New("redirect_uri must use https or a loopback http address")
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func loopbackMatches(registered, requested string) bool {
	a, errA := url.Parse(registered)
	b, errB := url.Parse(requested)
	if errA != nil || errB != nil {
		return false
	}
	if a.Scheme != "http" || b.Scheme != "http" || !isLoopbackHost(a.Hostname()) {
		return false
	}
	return a.Hostname() == b.Hostname() && a.EscapedPath() == b.EscapedPath() && a.RawQuery == b.RawQuery
}

type cachedClient struct {
	metadata  *ClientMetadata
	expiresAt time.Time
}

// HTTPClientMetadataFetcher fetches documents through the SSRF-guarded
// client: HTTPS on port 443, public addresses only, no redirects, a short
// timeout, and a size cap. Results are cached briefly.
type HTTPClientMetadataFetcher struct {
	client *http.Client

	mu    sync.Mutex
	cache map[string]cachedClient
}

func NewHTTPClientMetadataFetcher() *HTTPClientMetadataFetcher {
	policy := netguard.DefaultWebhookPolicy()
	policy.RequestTimeout = 5 * time.Second
	policy.ResponseHeaderTimeout = 5 * time.Second
	guarded := *netguard.NewClient(policy).HTTPClient()
	guarded.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &HTTPClientMetadataFetcher{client: &guarded, cache: map[string]cachedClient{}}
}

func (f *HTTPClientMetadataFetcher) Fetch(ctx context.Context, clientID string) (*ClientMetadata, error) {
	if _, err := ValidateClientID(clientID); err != nil {
		return nil, err
	}
	now := time.Now()
	f.mu.Lock()
	if cached, ok := f.cache[clientID]; ok && now.Before(cached.expiresAt) {
		f.mu.Unlock()
		return cached.metadata, nil
	}
	f.mu.Unlock()

	metadata, err := f.fetch(ctx, clientID)
	if err != nil {
		return nil, err
	}

	f.mu.Lock()
	if len(f.cache) >= maxCachedClients {
		for key, cached := range f.cache {
			if !now.Before(cached.expiresAt) {
				delete(f.cache, key)
			}
		}
		if len(f.cache) >= maxCachedClients {
			f.cache = map[string]cachedClient{}
		}
	}
	f.cache[clientID] = cachedClient{metadata: metadata, expiresAt: now.Add(clientMetadataTTL)}
	f.mu.Unlock()
	return metadata, nil
}

func (f *HTTPClientMetadataFetcher) fetch(ctx context.Context, clientID string) (*ClientMetadata, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, clientID, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: client_id cannot be fetched", ErrInvalidClient)
	}
	request.Header.Set("Accept", "application/json")
	response, err := f.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: client metadata could not be fetched", ErrInvalidClient)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: client metadata returned status %d", ErrInvalidClient, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxClientMetadataBytes+1))
	if err != nil || len(body) > maxClientMetadataBytes {
		return nil, fmt.Errorf("%w: client metadata is too large or unreadable", ErrInvalidClient)
	}
	return ParseClientMetadata(clientID, body)
}

func ParseClientMetadata(clientID string, body []byte) (*ClientMetadata, error) {
	var metadata ClientMetadata
	if err := json.Unmarshal(body, &metadata); err != nil {
		return nil, fmt.Errorf("%w: client metadata is not valid JSON", ErrInvalidClient)
	}
	if metadata.ClientID != clientID {
		return nil, fmt.Errorf("%w: client metadata client_id does not match its URL", ErrInvalidClient)
	}
	if metadata.ClientSecret != "" {
		return nil, fmt.Errorf("%w: client metadata must not contain a client_secret", ErrInvalidClient)
	}
	if method := metadata.TokenEndpointAuthMethod; method != "" && method != "none" {
		return nil, fmt.Errorf("%w: only public clients (token_endpoint_auth_method none) are supported", ErrInvalidClient)
	}
	if len(metadata.RedirectURIs) == 0 {
		return nil, fmt.Errorf("%w: client metadata has no redirect_uris", ErrInvalidClient)
	}
	for _, redirectURI := range metadata.RedirectURIs {
		if err := ValidateRedirectURI(redirectURI); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidClient, err)
		}
	}
	if metadata.ClientURI != "" {
		if parsed, err := url.Parse(metadata.ClientURI); err != nil || parsed.Scheme != "https" {
			metadata.ClientURI = ""
		}
	}
	return &metadata, nil
}
