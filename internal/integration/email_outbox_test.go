package integration

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/handlers/admin"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

var emailLinkPattern = regexp.MustCompile(`href="([^"]+)"`)

func deliverQueuedEmails(t *testing.T, env *testsupport.TestEnv) []plugins.EmailMessage {
	t.Helper()
	var (
		mu   sync.Mutex
		sent []plugins.EmailMessage
	)
	restore := services.SetEmailTransportForTests(func(_ context.Context, message plugins.EmailMessage) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, message)
		return nil
	})
	defer restore()
	if _, err := services.DeliverQueuedEmails(context.Background(), env.DB, "test-worker"); err != nil {
		t.Fatalf("deliver queued emails: %v", err)
	}
	return sent
}

func singleDeliveredEmail(t *testing.T, env *testsupport.TestEnv, recipient string) plugins.EmailMessage {
	t.Helper()
	sent := deliverQueuedEmails(t, env)
	if len(sent) != 1 || !slices.Equal(sent[0].To, []string{recipient}) {
		t.Fatalf("expected one email to %s, got %#v", recipient, sent)
	}
	return sent[0]
}

func emailLink(t *testing.T, message plugins.EmailMessage) string {
	t.Helper()
	match := emailLinkPattern.FindStringSubmatch(message.HTML)
	if match == nil {
		t.Fatalf("expected a link in email %q", message.Subject)
	}
	return html.UnescapeString(match[1])
}

func emailToken(t *testing.T, message plugins.EmailMessage) string {
	t.Helper()
	link := emailLink(t, message)
	parsed, err := url.Parse(link)
	if err != nil || parsed.Query().Get("token") == "" {
		t.Fatalf("expected a token in link %q", link)
	}
	return parsed.Query().Get("token")
}

func useConfiguredEmail(t *testing.T) {
	t.Helper()
	restore := admin.SetEmailServiceFactoryForTests(func() admin.EmailAvailability {
		return &fakeEmailService{}
	})
	t.Cleanup(restore)
}

func TestForgotPasswordQueuesUsableResetLinkWithCooldown(t *testing.T) {
	env, fixtures := setupSeed(t)
	useConfiguredEmail(t)
	testsupport.SetSetting(t, "site_name", "Acme Newsroom")

	request := map[string]string{"email": fixtures.Author.Email}
	if response := env.Request(t, http.MethodPost, "/api/auth/forgot-password", request, nil); response.Code != http.StatusOK {
		t.Fatalf("forgot password: %d %s", response.Code, response.Body.String())
	}

	var queued models.EmailOutboxMessage
	if err := env.DB.First(&queued, "user_id = ? AND kind = ?", fixtures.Author.ID, models.EmailKindPasswordReset).Error; err != nil {
		t.Fatalf("expected queued reset email: %v", err)
	}
	if strings.Contains(queued.Body, "reset-password") {
		t.Fatal("expected the queued body to be encrypted at rest")
	}

	message := singleDeliveredEmail(t, env, fixtures.Author.Email)
	if !strings.Contains(emailLink(t, message), "/reset-password?token=") {
		t.Fatalf("expected a reset link, got %q", emailLink(t, message))
	}
	if !strings.Contains(message.HTML, "Acme Newsroom") || !strings.Contains(message.HTML, fixtures.Author.Email) {
		t.Fatalf("expected the email to name the instance and the account:\n%s", message.HTML)
	}
	if err := env.DB.First(&queued, "id = ?", queued.ID).Error; err != nil {
		t.Fatalf("reload queued email: %v", err)
	}
	if queued.Status != models.EmailOutboxStatusSent || queued.Body != "" || queued.FinishedAt == nil {
		t.Fatalf("expected a finished message without its body, got %#v", queued)
	}

	if response := env.Request(t, http.MethodPost, "/api/auth/forgot-password", request, nil); response.Code != http.StatusOK {
		t.Fatalf("repeat forgot password: %d %s", response.Code, response.Body.String())
	}
	if sent := deliverQueuedEmails(t, env); len(sent) != 0 {
		t.Fatalf("expected no second email within the cooldown, got %#v", sent)
	}

	reset := env.Request(t, http.MethodPost, "/api/auth/reset-password", map[string]string{
		"token":    emailToken(t, message),
		"password": "correct-horse-battery-queued",
	}, nil)
	if reset.Code != http.StatusOK {
		t.Fatalf("reset with emailed token: %d %s", reset.Code, reset.Body.String())
	}

	unknown := env.Request(t, http.MethodPost, "/api/auth/forgot-password", map[string]string{"email": "missing@example.com"}, nil)
	if unknown.Code != http.StatusOK {
		t.Fatalf("unknown address: %d %s", unknown.Code, unknown.Body.String())
	}
}

func TestEmailOutboxRetriesFailuresAndStopsAtExpiry(t *testing.T) {
	env, fixtures := setupSeed(t)

	queue := func(expiresAt time.Time) models.EmailOutboxMessage {
		t.Helper()
		if err := services.QueueEmail(env.DB, services.QueuedEmail{
			Kind: models.EmailKindAccountApproved, UserID: fixtures.Author.ID, Recipient: fixtures.Author.Email,
			Subject: "Approved", HTML: "<p>approved</p>", ExpiresAt: expiresAt,
		}); err != nil {
			t.Fatalf("queue email: %v", err)
		}
		var message models.EmailOutboxMessage
		if err := env.DB.Order("created_at DESC").First(&message, "user_id = ?", fixtures.Author.ID).Error; err != nil {
			t.Fatalf("load queued email: %v", err)
		}
		return message
	}

	failing := queue(time.Now().Add(time.Hour))
	restore := services.SetEmailTransportForTests(func(context.Context, plugins.EmailMessage) error {
		return errors.New("provider unavailable")
	})
	if _, err := services.DeliverQueuedEmails(context.Background(), env.DB, "test-worker"); err != nil {
		t.Fatalf("deliver queued emails: %v", err)
	}
	restore()
	if err := env.DB.First(&failing, "id = ?", failing.ID).Error; err != nil {
		t.Fatalf("reload failed email: %v", err)
	}
	if failing.Status != models.EmailOutboxStatusPending || failing.Attempts != 1 ||
		!failing.NextAttemptAt.After(time.Now()) || failing.LastError != "provider unavailable" || failing.Body == "" {
		t.Fatalf("expected a scheduled retry that keeps the body, got %#v", failing)
	}
	if sent := deliverQueuedEmails(t, env); len(sent) != 0 {
		t.Fatalf("expected no delivery before the retry is due, got %#v", sent)
	}

	if err := env.DB.Model(&failing).Update("next_attempt_at", time.Now().Add(-time.Second)).Error; err != nil {
		t.Fatalf("make retry due: %v", err)
	}
	singleDeliveredEmail(t, env, fixtures.Author.Email)

	expired := queue(time.Now().Add(-time.Minute))
	if sent := deliverQueuedEmails(t, env); len(sent) != 0 {
		t.Fatalf("expected an expired message not to be sent, got %#v", sent)
	}
	if err := env.DB.First(&expired, "id = ?", expired.ID).Error; err != nil {
		t.Fatalf("reload expired email: %v", err)
	}
	if expired.Status != models.EmailOutboxStatusFailed || expired.Body != "" {
		t.Fatalf("expected the expired message to fail without its body, got %#v", expired)
	}
}

func TestResendVerificationReplacesLinkAfterCooldown(t *testing.T) {
	env, _ := setupSeed(t)
	useConfiguredEmail(t)
	testsupport.SetSetting(t, "require_email_verification", true)

	address := "resend-endpoint@example.com"
	register := env.Request(t, http.MethodPost, "/api/auth/register", map[string]string{
		"email": address, "password": "correct-horse-battery", "name": "Resend Endpoint",
	}, nil)
	if register.Code != http.StatusAccepted {
		t.Fatalf("register: %d %s", register.Code, register.Body.String())
	}
	// Leave the first message undelivered, as if the provider were down.
	var user models.User
	if err := env.DB.First(&user, "email = ?", address).Error; err != nil {
		t.Fatalf("load user: %v", err)
	}

	resend := func() {
		t.Helper()
		response := env.Request(t, http.MethodPost, "/api/auth/resend-verification", map[string]string{"email": address}, nil)
		if response.Code != http.StatusOK {
			t.Fatalf("resend verification: %d %s", response.Code, response.Body.String())
		}
	}
	resend()
	var queued int64
	if err := env.DB.Model(&models.EmailOutboxMessage{}).Where("user_id = ?", user.ID).Count(&queued).Error; err != nil {
		t.Fatalf("count queued email: %v", err)
	}
	if queued != 1 {
		t.Fatalf("expected the resend within the cooldown to be ignored, got %d messages", queued)
	}

	if err := env.DB.Model(&models.EmailOutboxMessage{}).Where("user_id = ?", user.ID).
		Update("created_at", time.Now().Add(-2*time.Minute)).Error; err != nil {
		t.Fatalf("age queued email: %v", err)
	}
	resend()

	var withdrawn models.EmailOutboxMessage
	if err := env.DB.Order("created_at").First(&withdrawn, "user_id = ?", user.ID).Error; err != nil {
		t.Fatalf("load first email: %v", err)
	}
	if withdrawn.Status != models.EmailOutboxStatusFailed || withdrawn.Body != "" {
		t.Fatalf("expected the undelivered stale link to be withdrawn, got %#v", withdrawn)
	}

	token := emailToken(t, singleDeliveredEmail(t, env, address))
	if err := services.ConsumeEmailVerificationToken(token); err != nil {
		t.Fatalf("verify with resent token: %v", err)
	}

	unknown := env.Request(t, http.MethodPost, "/api/auth/resend-verification", map[string]string{"email": "missing@example.com"}, nil)
	if unknown.Code != http.StatusOK {
		t.Fatalf("unknown address: %d %s", unknown.Code, unknown.Body.String())
	}
}

func TestApprovingUserQueuesOneApprovalEmail(t *testing.T) {
	env, fixtures := setupSeed(t)
	useConfiguredEmail(t)

	for range 2 {
		response := env.Request(t, http.MethodPost, "/api/admin/users/"+fixtures.PendingUser.ID+"/approve", nil, &fixtures.Admin)
		if response.Code != http.StatusOK {
			t.Fatalf("approve user: %d %s", response.Code, response.Body.String())
		}
	}
	message := singleDeliveredEmail(t, env, fixtures.PendingUser.Email)
	if message.Subject != "Your account is approved" || !strings.HasSuffix(emailLink(t, message), "/login") {
		t.Fatalf("unexpected approval email %#v", message)
	}
}

func TestContentTypeWithEntriesCannotBeDeleted(t *testing.T) {
	env, fixtures := setupSeed(t)

	createType := env.Request(t, http.MethodPost, "/api/admin/site-1/content-types", map[string]interface{}{
		"key": "note", "name": "Note", "title_field": "title", "slug_field": "title",
		"workflow_key": "editorial_default", "taxonomies": []interface{}{},
		"schema": map[string]interface{}{"fields": []map[string]interface{}{
			{"key": "title", "label": "Title", "type": "text", "required": true},
		}},
	}, &fixtures.SuperAdmin)
	if createType.Code != http.StatusCreated {
		t.Fatalf("create content type: %d %s", createType.Code, createType.Body.String())
	}
	createEntry := env.Request(t, http.MethodPost, "/api/admin/site-1/content/note", map[string]interface{}{
		"slug": "first-note", "document": map[string]interface{}{"title": "First note"},
		"taxonomy_term_ids": map[string][]string{},
	}, &fixtures.Author)
	if createEntry.Code != http.StatusCreated {
		t.Fatalf("create entry: %d %s", createEntry.Code, createEntry.Body.String())
	}

	deleteType := env.Request(t, http.MethodDelete, "/api/admin/site-1/content-types/note", nil, &fixtures.SuperAdmin)
	if deleteType.Code != http.StatusConflict || !strings.Contains(deleteType.Body.String(), "content_type_has_entries") {
		t.Fatalf("expected 409 content_type_has_entries, got %d: %s", deleteType.Code, deleteType.Body.String())
	}

	// The foreign key enforces the same rule for writers that skip the check.
	if err := database.GetDB().Exec("DELETE FROM content_types WHERE site_id = ? AND key = ?", fixtures.Site.ID, "note").Error; err == nil {
		t.Fatal("expected the database to reject deleting a content type that has entries")
	}
	var entries int64
	if err := env.DB.Model(&models.ContentEntry{}).Where("slug = ?", "first-note").Count(&entries).Error; err != nil {
		t.Fatalf("count entries: %v", err)
	}
	if entries != 1 {
		t.Fatalf("expected the entry to survive, got %d", entries)
	}
}
