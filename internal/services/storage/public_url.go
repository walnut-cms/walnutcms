package storage

import (
	"fmt"
	"net/url"
	"strings"
)

// NormalizePublicURL returns a canonical HTTP(S) base URL for publicly served
// objects. Bare hosts are treated as HTTPS so a value such as cdn.example.com
// can never be emitted as a browser-relative asset URL.
func NormalizePublicURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", fmt.Errorf("public URL is required")
	}
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}

	parsed, err := url.Parse(value)
	if err != nil {
		return "", fmt.Errorf("invalid public URL: %w", err)
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("public URL must use http or https")
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", fmt.Errorf("public URL must include a host")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("public URL must not include credentials")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("public URL must not include a query or fragment")
	}

	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawPath = ""
	return parsed.String(), nil
}

// PublicURLForKey joins an object key to a public base URL. It also normalizes
// legacy bare-host configuration defensively when constructing asset URLs.
func PublicURLForKey(baseURL, key string) string {
	base := strings.TrimSpace(baseURL)
	if normalized, err := NormalizePublicURL(base); err == nil {
		base = normalized
	} else {
		base = strings.TrimRight(base, "/")
	}
	return base + "/" + strings.TrimLeft(key, "/")
}
