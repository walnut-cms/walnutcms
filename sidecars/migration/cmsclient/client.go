// Package cmsclient is a typed HTTP client for the CMS /api/plugin/v1 surface
// with retry/backoff for transient failures (429 and 5xx). It authenticates
// with the run token the plugin runner hands the plugin as CMS_TOKEN.
package cmsclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	BaseURL string
	Token   string
	SiteID  string
	HTTP    *http.Client
}

func New(baseURL, token, siteID string) *Client {
	// The CMS is reached directly. Proxy variables the runner sets are for
	// internet access and must never carry the run token elsewhere.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		SiteID:  siteID,
		HTTP:    &http.Client{Timeout: 120 * time.Second, Transport: transport},
	}
}

type TermInput struct {
	ExternalID       string `json:"external_id"`
	Name             string `json:"name"`
	Slug             string `json:"slug"`
	Description      string `json:"description"`
	ParentExternalID string `json:"parent_external_id,omitempty"`
}

type TermResult struct {
	ExternalID string `json:"external_id"`
	TermID     string `json:"term_id"`
	Action     string `json:"action"`
	Error      string `json:"error,omitempty"`
}

type EntryInput struct {
	ExternalID              string                 `json:"external_id"`
	Slug                    string                 `json:"slug"`
	Title                   string                 `json:"title"`
	Document                map[string]interface{} `json:"document"`
	TaxonomyTermExternalIDs map[string][]string    `json:"taxonomy_term_external_ids,omitempty"`
	Status                  string                 `json:"status"`
	PublishedAt             *time.Time             `json:"published_at,omitempty"`
	ScheduledAt             *time.Time             `json:"scheduled_at,omitempty"`
	AuthorEmail             string                 `json:"author_email,omitempty"`
	FallbackAuthorEmail     string                 `json:"fallback_author_email,omitempty"`
}

type EntryResult struct {
	ExternalID string   `json:"external_id"`
	EntryID    string   `json:"entry_id"`
	Slug       string   `json:"slug"`
	Action     string   `json:"action"`
	Error      string   `json:"error,omitempty"`
	Warnings   []string `json:"warnings,omitempty"`
}

type AssetResult struct {
	AssetID string `json:"asset_id"`
	URL     string `json:"url"`
	Action  string `json:"action"`
}

type ImportRef struct {
	Kind       string `json:"kind"`
	ExternalID string `json:"external_id"`
	InternalID string `json:"internal_id"`
	Checksum   string `json:"checksum"`
}

type RefPage struct {
	Refs       []ImportRef `json:"refs"`
	NextCursor string      `json:"next_cursor,omitempty"`
}

type apiEnvelope struct {
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

const maxAttempts = 3

// maxRetryAfter caps how long a Retry-After header can make a request wait.
const maxRetryAfter = time.Minute

// retryDelay is the wait before attempt (1-based retries): the server's
// Retry-After when it sent one, otherwise exponential backoff with jitter.
func retryDelay(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		return min(retryAfter, maxRetryAfter)
	}
	backoff := time.Duration(1<<attempt) * time.Second
	return backoff + time.Duration(rand.Int63n(int64(backoff/2)))
}

func parseRetryAfter(resp *http.Response) time.Duration {
	seconds, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After")))
	if err != nil || seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// withRetries runs attempt until it succeeds, fails for good, or has failed
// transiently maxAttempts times. attempt reports whether its error is
// transient and how long the server asked to wait.
func withRetries(ctx context.Context, attempt func() (retry bool, retryAfter time.Duration, err error)) error {
	var lastErr error
	var retryAfter time.Duration
	for i := 0; i < maxAttempts; i++ {
		if i > 0 {
			if err := sleepContext(ctx, retryDelay(i, retryAfter)); err != nil {
				return err
			}
		}
		retry, after, err := attempt()
		if err == nil {
			return nil
		}
		if !retry {
			return err
		}
		lastErr, retryAfter = err, after
	}
	return fmt.Errorf("request failed after %d attempts: %w", maxAttempts, lastErr)
}

// doJSON performs a request with retries on 429/5xx and decodes the data
// envelope into target (which may be nil).
func (c *Client) doJSON(ctx context.Context, method, path string, body []byte, contentType string, target interface{}) error {
	return withRetries(ctx, func() (bool, time.Duration, error) {
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		return c.send(ctx, method, path, reader, contentType, target)
	})
}

// send performs one request and decodes the data envelope into target. retry
// is true for a transient failure (transport error, 429, 5xx).
func (c *Client) send(ctx context.Context, method, path string, body io.Reader, contentType string, target interface{}) (bool, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return false, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return true, 0, err
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	resp.Body.Close()
	if err != nil {
		return true, 0, err
	}

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return true, parseRetryAfter(resp), fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(payload, 200))
	}

	var envelope apiEnvelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		if resp.StatusCode >= 400 {
			return false, 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(payload, 200))
		}
		return false, 0, fmt.Errorf("decode response: %w", err)
	}
	if resp.StatusCode >= 400 {
		if envelope.Error != nil {
			return false, 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, envelope.Error.Message)
		}
		return false, 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(payload, 200))
	}

	if target != nil {
		if err := json.Unmarshal(envelope.Data, target); err != nil {
			return false, 0, fmt.Errorf("decode response data: %w", err)
		}
	}
	return false, 0, nil
}

func truncate(payload []byte, limit int) string {
	text := string(payload)
	if len(text) > limit {
		return text[:limit] + "..."
	}
	return text
}

type JobOffer struct {
	ID       string                 `json:"id"`
	Kind     string                 `json:"kind"`
	Status   string                 `json:"status"`
	Payload  map[string]interface{} `json:"payload"`
	FileName string                 `json:"file_name"`
	FileSize int64                  `json:"file_size"`
}

// RunContext describes the calling run: its plugin, site, approved
// permissions, and, for a job run, its job.
type RunContext struct {
	RunID       string    `json:"run_id"`
	PluginID    string    `json:"plugin_id"`
	SiteID      string    `json:"site_id"`
	Permissions []string  `json:"permissions"`
	Job         *JobOffer `json:"job"`
}

func (c *Client) Run(ctx context.Context) (*RunContext, error) {
	var data RunContext
	if err := c.doJSON(ctx, http.MethodGet, "/api/plugin/v1/run", nil, "", &data); err != nil {
		return nil, err
	}
	return &data, nil
}

// Heartbeat reports progress for the admin UI. A service run also receives
// the oldest pending job; a job run only ever sees its own job.
func (c *Client) Heartbeat(ctx context.Context, progress map[string]interface{}, message string) (*JobOffer, error) {
	body, err := json.Marshal(map[string]interface{}{
		"progress": progress,
		"message":  message,
	})
	if err != nil {
		return nil, err
	}

	var data struct {
		Status string    `json:"status"`
		Job    *JobOffer `json:"job"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/plugin/v1/heartbeat", body, "application/json", &data); err != nil {
		return nil, err
	}
	return data.Job, nil
}

// UpdateJobStatus transitions a job (claim with "running", finish with
// "completed"/"failed"). The server rejects invalid transitions with 409.
func (c *Client) UpdateJobStatus(ctx context.Context, jobID, status, message string) error {
	body, err := json.Marshal(map[string]string{
		"status":  status,
		"message": message,
	})
	if err != nil {
		return err
	}
	return c.doJSON(ctx, http.MethodPost, "/api/plugin/v1/jobs/"+jobID+"/status", body, "application/json", nil)
}

func (c *Client) DownloadJobFile(ctx context.Context, jobID, destPath string) error {
	return withRetries(ctx, func() (bool, time.Duration, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/plugin/v1/jobs/"+jobID+"/file", nil)
		if err != nil {
			return false, 0, err
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)

		resp, err := c.HTTP.Do(req)
		if err != nil {
			return true, 0, err
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			payload, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
			return true, parseRetryAfter(resp), fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(payload, 200))
		}
		if resp.StatusCode >= 400 {
			payload, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
			return false, 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(payload, 200))
		}

		dst, err := os.OpenFile(destPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return false, 0, err
		}
		_, copyErr := io.Copy(dst, resp.Body)
		closeErr := dst.Close()
		if copyErr != nil {
			return true, 0, copyErr
		}
		return false, 0, closeErr
	})
}

func (c *Client) ImportTerms(ctx context.Context, source, taxonomy string, terms []TermInput) ([]TermResult, error) {
	body, err := json.Marshal(map[string]interface{}{
		"source":   source,
		"taxonomy": taxonomy,
		"terms":    terms,
	})
	if err != nil {
		return nil, err
	}

	var data struct {
		Results []TermResult `json:"results"`
	}
	path := fmt.Sprintf("/api/plugin/v1/%s/import/terms:batch", c.SiteID)
	if err := c.doJSON(ctx, http.MethodPost, path, body, "application/json", &data); err != nil {
		return nil, err
	}
	return data.Results, nil
}

func (c *Client) ImportEntries(ctx context.Context, source, typeKey string, entries []EntryInput) ([]EntryResult, error) {
	body, err := json.Marshal(map[string]interface{}{
		"source":   source,
		"type_key": typeKey,
		"entries":  entries,
	})
	if err != nil {
		return nil, err
	}

	var data struct {
		Results []EntryResult `json:"results"`
	}
	path := fmt.Sprintf("/api/plugin/v1/%s/import/entries:batch", c.SiteID)
	if err := c.doJSON(ctx, http.MethodPost, path, body, "application/json", &data); err != nil {
		return nil, err
	}
	return data.Results, nil
}

// UploadAsset streams one media file as a multipart upload. content is read
// again from its current position on every attempt, so a rate-limited or
// failed upload is retried like any other request.
func (c *Client) UploadAsset(ctx context.Context, source, externalID, checksum, altText, filename, contentType string, size int64, content io.ReadSeeker) (*AssetResult, error) {
	start, err := content.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	var result AssetResult
	path := fmt.Sprintf("/api/plugin/v1/%s/import/assets", c.SiteID)
	err = withRetries(ctx, func() (bool, time.Duration, error) {
		if _, err := content.Seek(start, io.SeekStart); err != nil {
			return false, 0, err
		}
		pr, pw := io.Pipe()
		writer := multipart.NewWriter(pw)
		errCh := make(chan error, 1)
		go func() {
			writeErr := writeAssetForm(writer, content, source, externalID, checksum, altText, filename, contentType)
			// A nil error closes the pipe normally, ending the request body.
			_ = pw.CloseWithError(writeErr)
			errCh <- writeErr
		}()
		retry, retryAfter, err := c.send(ctx, http.MethodPost, path, pr, writer.FormDataContentType(), &result)
		// Request construction and transport failures can return before the
		// HTTP client consumes the pipe. Closing the reader unblocks the
		// multipart producer so its result is always collected.
		_ = pr.CloseWithError(err)
		writeErr := <-errCh
		if err != nil {
			return retry, retryAfter, err
		}
		return false, 0, writeErr
	})
	if err != nil {
		return nil, err
	}
	_ = size // size is validated by the caller; server enforces its own cap
	return &result, nil
}

func writeAssetForm(writer *multipart.Writer, content io.Reader, source, externalID, checksum, altText, filename, contentType string) error {
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, content); err != nil {
		return err
	}
	fields := [][2]string{
		{"source", source},
		{"external_id", externalID},
		{"checksum", checksum},
		{"alt_text", altText},
		{"filename", filename},
	}
	if contentType != "" {
		fields = append(fields, [2]string{"content_type", contentType})
	}
	for _, field := range fields {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			return err
		}
	}
	return writer.Close()
}

func (c *Client) GetLimits(ctx context.Context) (assetUploadMaxBytes int64, err error) {
	var data struct {
		AssetUploadMaxBytes int64 `json:"asset_upload_max_bytes"`
	}
	path := fmt.Sprintf("/api/plugin/v1/%s/limits", c.SiteID)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, "", &data); err != nil {
		return 0, err
	}
	return data.AssetUploadMaxBytes, nil
}

// ListRefs pages through the server-side import ledger.
func (c *Client) ListRefs(ctx context.Context, source, kind string) ([]ImportRef, error) {
	var all []ImportRef
	cursor := ""
	for {
		path := fmt.Sprintf("/api/plugin/v1/%s/import/refs?source=%s&kind=%s&cursor=%s", c.SiteID, source, kind, cursor)
		var page RefPage
		if err := c.doJSON(ctx, http.MethodGet, path, nil, "", &page); err != nil {
			return nil, err
		}
		all = append(all, page.Refs...)
		if page.NextCursor == "" {
			return all, nil
		}
		cursor = page.NextCursor
	}
}
