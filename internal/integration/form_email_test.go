package integration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

const contactFormPath = "/api/v1/site-1/form/contact"

func enableEmailPlugin(t *testing.T, env *testsupport.TestEnv, user *models.User) {
	t.Helper()
	if rr := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses/config", sesSettings(nil), user); rr.Code != http.StatusOK {
		t.Fatalf("configure email: %d %s", rr.Code, rr.Body.String())
	}
	if rr := env.Request(t, http.MethodPut, "/api/admin/plugins/email.aws_ses", map[string]bool{"enabled": true}, user); rr.Code != http.StatusOK {
		t.Fatalf("enable email: %d %s", rr.Code, rr.Body.String())
	}
}

func emailTarget(kind, value string) map[string]any {
	return map[string]any{"type": kind, "value": value}
}

func paragraph(text string) map[string]any {
	return map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text}}},
	}}
}

func notifyOnly(notify map[string]any) map[string]any {
	settings := map[string]any{
		"enabled": true, "subject": "", "include_answers": true, "to": []any{}, "cc": []any{}, "bcc": []any{},
	}
	for key, value := range notify {
		settings[key] = value
	}
	return map[string]any{"notify": settings, "reply": map[string]any{"enabled": false}}
}

func replyOnly(subject, body string) map[string]any {
	return map[string]any{
		"notify": map[string]any{"enabled": false, "include_answers": true},
		"reply":  map[string]any{"enabled": true, "field": "email", "subject": subject, "body": paragraph(body)},
	}
}

func saveFormEmail(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures, email map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return env.Request(t, http.MethodPut, "/api/admin/site-1/forms/"+fixtures.Form.ID.String(), map[string]any{"email": email}, &fixtures.Editor)
}

func mustSaveFormEmail(t *testing.T, env *testsupport.TestEnv, fixtures testsupport.Fixtures, email map[string]any) {
	t.Helper()
	if rr := saveFormEmail(t, env, fixtures, email); rr.Code != http.StatusOK {
		t.Fatalf("save form email: %d %s", rr.Code, rr.Body.String())
	}
}

func submitContact(t *testing.T, env *testsupport.TestEnv, query string, payload map[string]any) string {
	t.Helper()
	rr := env.Request(t, http.MethodPost, contactFormPath+query, payload, nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("submit: %d %s", rr.Code, rr.Body.String())
	}
	var result struct {
		ID string `json:"id"`
	}
	testsupport.DecodeJSON(t, rr, &result)
	return result.ID
}

func queuedFormEmails(t *testing.T, env *testsupport.TestEnv) int64 {
	t.Helper()
	var count int64
	if err := env.DB.Model(&models.SiteEmailOutboxMessage{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	return count
}

func TestFormSubmissionNotifiesTheTeam(t *testing.T) {
	env, fixtures := setupSeed(t)
	enableEmailPlugin(t, env, &fixtures.SuperAdmin)
	mustSaveFormEmail(t, env, fixtures, notifyOnly(map[string]any{
		"subject": "New request from {name}",
		"to":      []any{emailTarget("role", "editor"), emailTarget("user", fixtures.Admin.ID)},
		"cc":      []any{emailTarget("address", "Sales@Agency.example"), emailTarget("user", fixtures.Editor.ID)},
		"bcc":     []any{emailTarget("role", "super_admin")},
	}))

	id := submitContact(t, env, "", map[string]any{"name": "Priya\r\nBcc: x@example.com", "email": "priya@visitor.example", "message": "Line one\nLine <b>two</b>"})
	sent := deliverQueuedEmails(t, env)
	if len(sent) != 1 {
		t.Fatalf("expected one message, got %#v", sent)
	}
	message := sent[0]
	if want := []string{"editor@example.com", "scoped@example.com", "admin@example.com"}; !slices.Equal(message.To, want) {
		t.Fatalf("to = %v, want %v", message.To, want)
	}
	// The editor is already in To, so the CC does not repeat them.
	if !slices.Equal(message.Cc, []string{"sales@agency.example"}) || !slices.Equal(message.Bcc, []string{"super@example.com"}) {
		t.Fatalf("cc = %v, bcc = %v", message.Cc, message.Bcc)
	}
	if message.ReplyTo != "priya@visitor.example" || message.SiteID != "site-1" || message.FromName != "Primary Site" {
		t.Fatalf("unexpected sender details %#v", message)
	}
	if message.Subject != "New request from Priya Bcc: x@example.com" {
		t.Fatalf("subject = %q", message.Subject)
	}
	if !strings.Contains(message.HTML, "Line &lt;b&gt;two&lt;/b&gt;") || strings.Contains(message.HTML, "<b>two") {
		t.Fatalf("expected the answers to be escaped:\n%s", message.HTML)
	}
	opened := env.Request(t, http.MethodGet, "/api/admin/site-1/forms/"+fixtures.Form.ID.String()+"/responses/"+id, nil, &fixtures.Editor)
	if opened.Code != http.StatusOK || !strings.Contains(opened.Body.String(), "priya@visitor.example") {
		t.Fatalf("open the response: %d %s", opened.Code, opened.Body.String())
	}
	if other := env.Request(t, http.MethodGet, "/api/admin/site-2/forms/"+fixtures.Form.ID.String()+"/responses/"+id, nil, &fixtures.SuperAdmin); other.Code != http.StatusNotFound {
		t.Fatalf("expected another site not to open it, got %d", other.Code)
	}
	if link := emailLink(t, message); !strings.HasSuffix(link, "/forms/"+fixtures.Form.ID.String()+"?site=site-1&response="+id) {
		t.Fatalf("link = %q", link)
	}

	var stored models.SiteEmailOutboxMessage
	if err := env.DB.First(&stored, "site_id = ?", "site-1").Error; err != nil {
		t.Fatal(err)
	}
	if stored.Body != "" || stored.Status != models.EmailOutboxStatusSent {
		t.Fatalf("expected a finished site message without its body, got %#v", stored)
	}
}

func TestFormNotificationSkipsPeopleWithoutAccess(t *testing.T) {
	env, fixtures := setupSeed(t)
	enableEmailPlugin(t, env, &fixtures.SuperAdmin)
	mustSaveFormEmail(t, env, fixtures, notifyOnly(map[string]any{
		"include_answers": false,
		"to": []any{
			emailTarget("role", "editor"), emailTarget("user", fixtures.Admin.ID), emailTarget("user", fixtures.DisabledUser.ID),
			emailTarget("user", fixtures.PendingUser.ID),
		},
	}))
	// The admin leaves the site and one editor is turned off after setup.
	if err := env.DB.Where("user_id = ?", fixtures.Admin.ID).Delete(&models.UserSite{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Model(&models.User{}).Where("id = ?", fixtures.ScopedEditor.ID).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}

	submitContact(t, env, "", map[string]any{"name": "Ada", "email": "ada@visitor.example", "message": "Private details"})
	message := singleDeliveredEmail(t, env, "editor@example.com")
	if strings.Contains(message.HTML, "Private details") {
		t.Fatal("expected the answers to be left out")
	}

	if err := env.DB.Where("user_id = ?", fixtures.Editor.ID).Delete(&models.UserSite{}).Error; err != nil {
		t.Fatal(err)
	}
	submitContact(t, env, "", map[string]any{"name": "Ada", "email": "ada@visitor.example"})
	if sent := deliverQueuedEmails(t, env); len(sent) != 0 {
		t.Fatalf("expected nobody to be left to notify, got %#v", sent)
	}
}

func TestFormAutoReplyIsLocalizedAndCannotCarryLinks(t *testing.T) {
	env, fixtures := setupSeed(t)
	enableEmailPlugin(t, env, &fixtures.SuperAdmin)
	addLocale(t, env, "site-1", "fr", "en")
	email := replyOnly("Thanks, {name}", "Hello {name}, we will write to {email}.")
	email["reply"].(map[string]any)["reply_to"] = "sales@primary.example.com"
	mustSaveFormEmail(t, env, fixtures, email)

	submitContact(t, env, "", map[string]any{"name": "Ada win-money.example.com https://evil.test", "email": "ada@visitor.example"})
	message := singleDeliveredEmail(t, env, "ada@visitor.example")
	if message.Subject != "Thanks, Ada" || message.ReplyTo != "sales@primary.example.com" {
		t.Fatalf("unexpected reply %#v", message)
	}
	if strings.Contains(message.HTML, "win-money") || strings.Contains(message.HTML, "evil") {
		t.Fatalf("expected the visitor's links to be removed:\n%s", message.HTML)
	}
	if !strings.Contains(message.HTML, "we will write to ada@visitor.example.") || strings.Contains(message.HTML, "WalnutCMS") {
		t.Fatalf("expected the visitor's address and the site's own name:\n%s", message.HTML)
	}

	path := "/api/admin/site-1/forms/" + fixtures.Form.ID.String() + "/translations/fr"
	refused := env.Request(t, http.MethodPut, path, map[string]any{"fields": map[string]any{}, "reply": map[string]any{"subject": "Merci {phone}"}}, &fixtures.Admin)
	if refused.Code != http.StatusBadRequest || !strings.Contains(refused.Body.String(), "{phone}") {
		t.Fatalf("expected an unknown field to be refused: %d %s", refused.Code, refused.Body.String())
	}
	saved := env.Request(t, http.MethodPut, path, map[string]any{"fields": map[string]any{}, "reply": map[string]any{
		"subject": "Merci {name}", "body": paragraph("Bonjour {name}."),
	}}, &fixtures.Admin)
	if saved.Code != http.StatusOK {
		t.Fatalf("translate the reply: %d %s", saved.Code, saved.Body.String())
	}
	submitContact(t, env, "?locale=fr", map[string]any{"name": "Zoé", "email": "zoe@visitor.example"})
	french := singleDeliveredEmail(t, env, "zoe@visitor.example")
	if french.Subject != "Merci Zoé" || !strings.Contains(french.HTML, "Bonjour Zoé.") || !strings.Contains(french.HTML, `lang="fr"`) {
		t.Fatalf("unexpected French reply %q:\n%s", french.Subject, french.HTML)
	}
}

func TestFormAutoReplyLimits(t *testing.T) {
	env, fixtures := setupSeed(t)
	enableEmailPlugin(t, env, &fixtures.SuperAdmin)
	mustSaveFormEmail(t, env, fixtures, replyOnly("Thanks", "We got it."))

	for i := range 5 {
		submitContact(t, env, "", map[string]any{"name": "Ada", "email": fmt.Sprintf("Victim+%d@visitor.example", i)})
	}
	if queued := queuedFormEmails(t, env); queued != 3 {
		t.Fatalf("expected three replies a day for one inbox, got %d", queued)
	}

	// Submissions arriving together do not slip past the limit.
	var submissions sync.WaitGroup
	for range 10 {
		submissions.Go(func() {
			if rr := env.Request(t, http.MethodPost, contactFormPath, map[string]any{"name": "Ada", "email": "same@visitor.example"}, nil); rr.Code != http.StatusCreated {
				t.Errorf("submit: %d %s", rr.Code, rr.Body.String())
			}
		})
	}
	submissions.Wait()
	if queued := queuedFormEmails(t, env); queued != 6 {
		t.Fatalf("expected three more replies, got %d", queued-3)
	}

	// Earlier replies leave the window, and the form's hourly limit takes over.
	now := time.Now()
	if err := env.DB.Exec("DELETE FROM site_email_outbox_messages").Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Exec(`INSERT INTO site_email_outbox_messages (site_id, form_id, kind, recipients, visitor_inbox, subject, body, status, next_attempt_at, expires_at, created_at, updated_at)
		SELECT 'site-1', ?, ?, jsonb_build_array('visitor' || n || '@visitor.example'), 'visitor' || n || '@visitor.example', 'Thanks', '', ?, ?, ?, ?, ? FROM generate_series(1, 200) AS n`,
		fixtures.Form.ID, models.EmailKindFormReply, models.EmailOutboxStatusSent, now, now, now, now).Error; err != nil {
		t.Fatal(err)
	}
	submitContact(t, env, "", map[string]any{"name": "Ada", "email": "new@visitor.example"})
	if queued := queuedFormEmails(t, env); queued != 200 {
		t.Fatalf("expected the hourly limit to hold, got %d", queued)
	}
	if err := env.DB.Exec("UPDATE site_email_outbox_messages SET created_at = ?", now.Add(-2*time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	submitContact(t, env, "", map[string]any{"name": "Ada", "email": "new@visitor.example"})
	if queued := queuedFormEmails(t, env); queued != 201 {
		t.Fatalf("expected replies to resume after an hour, got %d", queued)
	}
	var responses int64
	if err := env.DB.Model(&models.FormResponse{}).Count(&responses).Error; err != nil || responses != 17 {
		t.Fatalf("expected every response to be stored, got %d, %v", responses, err)
	}
}

func TestFormEmailsStayQuiet(t *testing.T) {
	env, fixtures := setupSeed(t)
	both := replyOnly("Thanks", "We got it.")
	both["notify"] = notifyOnly(map[string]any{"to": []any{emailTarget("role", "editor")}})["notify"]
	mustSaveFormEmail(t, env, fixtures, both)

	submitContact(t, env, "", map[string]any{"name": "Ada", "email": "ada@visitor.example"})
	if queued := queuedFormEmails(t, env); queued != 0 {
		t.Fatalf("expected nothing while the email plugin is off, got %d", queued)
	}
	enableEmailPlugin(t, env, &fixtures.SuperAdmin)
	submitContact(t, env, "", map[string]any{"name": "Bot", "email": "bot@visitor.example", "website": "https://spam.example"})
	if queued := queuedFormEmails(t, env); queued != 0 {
		t.Fatalf("expected nothing for spam, got %d", queued)
	}
	submitContact(t, env, "", map[string]any{"name": "Ada", "email": "ada@visitor.example"})
	if queued := queuedFormEmails(t, env); queued != 2 {
		t.Fatalf("expected a notification and a reply, got %d", queued)
	}
}

func TestFormEmailProblemNeverLosesTheResponse(t *testing.T) {
	env, fixtures := setupSeed(t)
	enableEmailPlugin(t, env, &fixtures.SuperAdmin)
	both := replyOnly("Thanks", "We got it.")
	both["notify"] = notifyOnly(map[string]any{"to": []any{emailTarget("role", "editor")}})["notify"]
	mustSaveFormEmail(t, env, fixtures, both)
	if err := env.DB.Exec(`ALTER TABLE site_email_outbox_messages ADD CONSTRAINT refuse_notifications CHECK (kind <> 'form_notification')`).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := env.DB.Exec(`ALTER TABLE site_email_outbox_messages DROP CONSTRAINT refuse_notifications`).Error; err != nil {
			t.Error(err)
		}
	})

	id := submitContact(t, env, "", map[string]any{"name": "Ada", "email": "ada@visitor.example"})
	if err := env.DB.First(&models.FormResponse{}, "id = ?", id).Error; err != nil {
		t.Fatalf("expected the response to be stored: %v", err)
	}
	singleDeliveredEmail(t, env, "ada@visitor.example")
}

func TestFormEmailSettingsValidationAndAccess(t *testing.T) {
	env, fixtures := setupSeed(t)
	to := []any{emailTarget("role", "editor")}
	invalid := map[string]struct {
		email map[string]any
		want  string
	}{
		"no recipient":       {notifyOnly(nil), "at least one recipient"},
		"unknown role":       {notifyOnly(map[string]any{"to": []any{emailTarget("role", "nobody")}}), "role that does not exist"},
		"unknown user":       {notifyOnly(map[string]any{"to": []any{emailTarget("user", "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa")}}), "user that does not exist"},
		"bad address":        {notifyOnly(map[string]any{"to": []any{emailTarget("address", "Ada <ada@example.com>")}}), "not an email address"},
		"unknown field":      {notifyOnly(map[string]any{"to": to, "subject": "From {phone}"}), "no such field"},
		"long text field":    {notifyOnly(map[string]any{"to": to, "subject": "About {message}"}), "do not fit"},
		"reply without body": {replyOnly("Thanks", " "), "needs a message"},
		"unsafe link": {map[string]any{"notify": map[string]any{}, "reply": map[string]any{
			"enabled": true, "field": "email", "subject": "Hi", "body": map[string]any{"type": "doc", "content": []any{
				map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "x", "marks": []any{
					map[string]any{"type": "link", "attrs": map[string]any{"href": "javascript:alert(1)"}},
				}}}},
			}},
		}}, "links in an email message"},
		"heading": {map[string]any{"notify": map[string]any{}, "reply": map[string]any{
			"enabled": true, "field": "email", "subject": "Hi", "body": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "heading"}}},
		}}, "cannot contain"},
		"reply to a text field": {map[string]any{"notify": map[string]any{}, "reply": map[string]any{
			"enabled": true, "field": "name", "subject": "Hi", "body": paragraph("Hi"),
		}}, "email fields"},
	}
	for name, test := range invalid {
		t.Run(name, func(t *testing.T) {
			rr := saveFormEmail(t, env, fixtures, test.email)
			if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), test.want) {
				t.Fatalf("expected %q, got %d %s", test.want, rr.Code, rr.Body.String())
			}
		})
	}

	mustSaveFormEmail(t, env, fixtures, replyOnly("Thanks {name}", "Hi"))
	formPath := "/api/admin/site-1/forms/" + fixtures.Form.ID.String()
	withoutName := map[string]any{"schema": map[string]any{"fields": []any{
		map[string]any{"key": "email", "label": "Email", "type": "email", "required": true},
	}}}
	if rr := env.Request(t, http.MethodPut, formPath, withoutName, &fixtures.Editor); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "{name}") {
		t.Fatalf("expected removing a field the reply uses to be refused: %d %s", rr.Code, rr.Body.String())
	}
	if rr := env.Request(t, http.MethodPut, formPath, map[string]any{"name": "Contact us"}, &fixtures.Editor); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "Thanks {name}") {
		t.Fatalf("expected an update without email to keep it: %d %s", rr.Code, rr.Body.String())
	}
	if rr := env.Request(t, http.MethodGet, formPath, nil, &fixtures.Editor); !strings.Contains(rr.Body.String(), "Thanks {name}") {
		t.Fatalf("expected the editor to see the email settings: %s", rr.Body.String())
	}
	viewer := env.Request(t, http.MethodGet, formPath, nil, &fixtures.Viewer)
	if viewer.Code == http.StatusOK && strings.Contains(viewer.Body.String(), `"email":{`) {
		t.Fatalf("expected the viewer not to see the email settings: %s", viewer.Body.String())
	}
	for _, path := range []string{"options", "preview", "test"} {
		method := http.MethodPost
		if path == "options" {
			method = http.MethodGet
		}
		if rr := env.Request(t, method, "/api/admin/site-1/forms/email/"+path, map[string]any{}, &fixtures.Viewer); rr.Code != http.StatusForbidden {
			t.Fatalf("%s as a viewer: %d %s", path, rr.Code, rr.Body.String())
		}
	}
}

func TestFormEmailOptionsPreviewAndTest(t *testing.T) {
	env, fixtures := setupSeed(t)
	enableEmailPlugin(t, env, &fixtures.SuperAdmin)

	var options services.FormEmailOptions
	testsupport.DecodeJSON(t, env.Request(t, http.MethodGet, "/api/admin/site-1/forms/email/options", nil, &fixtures.Editor), &options)
	if !options.Sender.Available || options.Sender.Own || options.Sender.FromEmail != "noreply@example.com" {
		t.Fatalf("sender = %+v", options.Sender)
	}
	people := map[string]string{}
	for _, person := range options.People {
		people[person.Email] = person.Role
	}
	if people["editor@example.com"] != "editor" || people["super@example.com"] != "super_admin" || people["pending@example.com"] != "" {
		t.Fatalf("people = %v", people)
	}

	draft := map[string]any{
		"kind": "reply", "name": "Unsaved form",
		"schema": map[string]any{"fields": []any{
			map[string]any{"key": "contact", "label": "Email", "type": "email", "required": true},
			map[string]any{"key": "topic", "label": "Topic", "type": "select", "options": []any{map[string]any{"value": "a", "label": "Pricing"}}},
		}},
		"email": map[string]any{"notify": map[string]any{}, "reply": map[string]any{
			"field": "contact", "subject": "About {topic}", "body": paragraph("Hello"),
		}},
	}
	preview := env.Request(t, http.MethodPost, "/api/admin/site-1/forms/email/preview", draft, &fixtures.Editor)
	var rendered services.RenderedEmail
	testsupport.DecodeJSON(t, preview, &rendered)
	if preview.Code != http.StatusOK || rendered.Subject != "About Pricing" || !strings.Contains(rendered.HTML, "Hello") {
		t.Fatalf("preview: %d %+v", preview.Code, rendered)
	}

	var sent []plugins.EmailMessage
	var refuse error
	restore := services.SetEmailTransportForTests(func(_ context.Context, message plugins.EmailMessage) error {
		sent = append(sent, message)
		return refuse
	})
	defer restore()
	draft["kind"] = "notify"
	draft["email"].(map[string]any)["notify"] = map[string]any{"to": []any{emailTarget("role", "admin")}, "include_answers": true}
	test := env.Request(t, http.MethodPost, "/api/admin/site-1/forms/email/test", draft, &fixtures.Editor)
	if test.Code != http.StatusOK || len(sent) != 1 || !slices.Equal(sent[0].To, []string{"editor@example.com"}) || len(sent[0].Cc)+len(sent[0].Bcc) != 0 {
		t.Fatalf("expected the test to reach only the editor: %d %s %#v", test.Code, test.Body.String(), sent)
	}
	refuse = errors.New("sender not verified")
	if rr := env.Request(t, http.MethodPost, "/api/admin/site-1/forms/email/test", draft, &fixtures.Editor); rr.Code != http.StatusUnprocessableEntity ||
		errorCode(t, rr) != "email_not_sent" || !strings.Contains(rr.Body.String(), "sender not verified") {
		t.Fatalf("expected the provider's reason: %d %s", rr.Code, rr.Body.String())
	}
	if queued := queuedFormEmails(t, env); queued != 0 {
		t.Fatalf("expected tests not to be queued, got %d", queued)
	}
}
