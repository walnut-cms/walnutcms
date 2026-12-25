package pluginegress

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// AuthorizePath is the plugin API route the proxy asks.
const AuthorizePath = "/api/plugin/v1/egress/authorize"

// HTTPAuthorizer asks the CMS whether a token carries network:public. The
// proxy holds no secret of its own: the plugin's token is the credential.
type HTTPAuthorizer struct {
	BaseURL string
	Client  *http.Client
}

func NewHTTPAuthorizer(baseURL string) *HTTPAuthorizer {
	return &HTTPAuthorizer{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Client: &http.Client{
			Timeout:   10 * time.Second,
			Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 8, IdleConnTimeout: 30 * time.Second},
		},
	}
}

func (a *HTTPAuthorizer) AuthorizeEgress(ctx context.Context, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.BaseURL+AuthorizePath, strings.NewReader("{}"))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		var body struct {
			Data struct {
				RunID string `json:"run_id"`
			} `json:"data"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
			return "", fmt.Errorf("decode egress authorization: %w", err)
		}
		if body.Data.RunID == "" {
			return "", fmt.Errorf("egress authorization returned no run")
		}
		return body.Data.RunID, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", ErrDenied
	default:
		return "", fmt.Errorf("egress authorization returned %s", resp.Status)
	}
}
