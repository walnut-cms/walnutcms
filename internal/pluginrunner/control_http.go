package pluginrunner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

// HTTPControl talks to the CMS runner API with the shared runner secret.
type HTTPControl struct {
	baseURL string
	secret  string
	client  *http.Client
}

// NewHTTPControl builds a control channel for the CMS at baseURL. The client
// never uses environment proxies: the runner reaches the CMS directly.
func NewHTTPControl(baseURL, secret string) *HTTPControl {
	return &HTTPControl{
		baseURL: strings.TrimRight(baseURL, "/"),
		secret:  secret,
		client: &http.Client{
			Transport: &http.Transport{
				Proxy:                 nil,
				MaxIdleConnsPerHost:   4,
				IdleConnTimeout:       60 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
			},
		},
	}
}

func (c *HTTPControl) newRequest(ctx context.Context, method, path, runnerID string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.secret)
	req.Header.Set(runnerproto.HeaderRunnerID, runnerID)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (c *HTTPControl) Sync(ctx context.Context, runnerID string, request runnerproto.SyncRequest) (runnerproto.SyncResponse, error) {
	var out runnerproto.SyncResponse
	payload, err := json.Marshal(request)
	if err != nil {
		return out, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, runnerproto.SyncPath, runnerID, bytes.NewReader(payload))
	if err != nil {
		return out, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out, responseError(resp)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&out); err != nil {
		return out, fmt.Errorf("decode sync response: %w", err)
	}
	return out, nil
}

func (c *HTTPControl) DownloadPackage(ctx context.Context, runnerID, runID string, dst io.Writer) error {
	req, err := c.newRequest(ctx, http.MethodGet, runnerproto.PackagePath(runID), runnerID, nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return responseError(resp)
	}
	_, err = io.Copy(dst, resp.Body)
	return err
}

func (c *HTTPControl) ReportPackageMismatch(ctx context.Context, runnerID, runID, detail string) error {
	payload, err := json.Marshal(map[string]string{"detail": detail})
	if err != nil {
		return err
	}
	req, err := c.newRequest(ctx, http.MethodPost, runnerproto.PackageMismatchPath(runID), runnerID, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return responseError(resp)
	}
	return nil
}

func responseError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	return fmt.Errorf("CMS answered %s: %s", resp.Status, strings.TrimSpace(string(body)))
}
