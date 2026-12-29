package plugins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"strings"
	"time"
)

const (
	resendEmailsURL       = "https://api.resend.com/emails"
	resendRequestTimeout  = 30 * time.Second
	maxResendResponseSize = 64 << 10
)

type resendSender struct {
	client   *http.Client
	endpoint string
	apiKey   string
}

type resendEmailRequest struct {
	From    string   `json:"from"`
	To      []string `json:"to"`
	Cc      []string `json:"cc,omitempty"`
	Bcc     []string `json:"bcc,omitempty"`
	Subject string   `json:"subject"`
	HTML    string   `json:"html"`
	ReplyTo string   `json:"reply_to,omitempty"`
}

func newResendSender(_ context.Context, config GlobalConfig) (emailSender, error) {
	return &resendSender{
		client:   &http.Client{Timeout: resendRequestTimeout},
		endpoint: resendEmailsURL,
		apiKey:   secretSetting(config, "resend_api_key"),
	}, nil
}

func (s *resendSender) send(ctx context.Context, email outgoingEmail) error {
	payload, err := json.Marshal(resendEmailRequest{
		From:    resendAddress(email.from),
		To:      email.to,
		Cc:      email.cc,
		Bcc:     email.bcc,
		Subject: email.subject,
		HTML:    email.html,
		ReplyTo: email.replyTo,
	})
	if err != nil {
		return fmt.Errorf("encode Resend request: %w", err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("create Resend request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+s.apiKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "WalnutCMS")
	if email.id != "" {
		// A retry after a lost response must not send the email twice. Resend
		// rejects a reused key whose payload changed, for example after the
		// from address was corrected, so the payload is part of the key.
		digest := sha256.Sum256(payload)
		request.Header.Set("Idempotency-Key", email.id+"-"+hex.EncodeToString(digest[:8]))
	}

	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("send email through Resend: %w", err)
	}
	defer response.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxResendResponseSize))
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}

	var failure struct {
		Message string `json:"message"`
	}
	if readErr != nil || json.Unmarshal(body, &failure) != nil || strings.TrimSpace(failure.Message) == "" {
		return fmt.Errorf("send email through Resend: %s", response.Status)
	}
	return fmt.Errorf("send email through Resend: %s: %s", response.Status, failure.Message)
}

// resendAddress keeps a non-ASCII name as plain UTF-8, as Resend expects.
// mail.Address.String would encode it for a raw message header.
func resendAddress(address mail.Address) string {
	name := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(address.Name)
	return fmt.Sprintf(`"%s" <%s>`, name, address.Address)
}
