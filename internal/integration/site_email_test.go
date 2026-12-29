package integration

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

const siteEmailPath = "/api/admin/sites-management/site-1/email"

// fakeSES stands in for Amazon SES and records who each message is from. It
// refuses the senders it is told to.
type fakeSES struct {
	mu     sync.Mutex
	from   []string
	refuse string
}

func newFakeSES(t *testing.T) *fakeSES {
	t.Helper()
	fake := &fakeSES{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ FromEmailAddress string }
		_ = json.NewDecoder(r.Body).Decode(&request)
		fake.mu.Lock()
		defer fake.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if fake.refuse != "" && strings.Contains(request.FromEmailAddress, fake.refuse) {
			w.Header().Set("X-Amzn-ErrorType", "MessageRejected")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"message":"Email address is not verified."}`))
			return
		}
		fake.from = append(fake.from, request.FromEmailAddress)
		_, _ = w.Write([]byte(`{"MessageId":"1"}`))
	}))
	t.Cleanup(server.Close)
	t.Setenv("AWS_ENDPOINT_URL", server.URL)
	return fake
}

func (f *fakeSES) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	from := f.from
	f.from = nil
	return from
}

func ownSiteEmail(extra map[string]any) map[string]any {
	settings := map[string]any{
		"use_own": true, "provider": "aws_ses", "region": "eu-west-1", "from_email": "hello@primary.example.com", "from_name": "Primary",
		"access_key_id": "AKIASITE", "secret_access_key": "site-secret",
	}
	for key, value := range extra {
		settings[key] = value
	}
	return settings
}

func TestSiteEmailSetupIsSeparateFromTheSystemOne(t *testing.T) {
	env, fixtures := setupSeed(t)
	ses := newFakeSES(t)

	if rr := env.Request(t, http.MethodPut, siteEmailPath, ownSiteEmail(nil), &fixtures.SuperAdmin); rr.Code != http.StatusConflict || errorCode(t, rr) != "email_plugin_off" {
		t.Fatalf("expected the plugin to be needed first: %d %s", rr.Code, rr.Body.String())
	}
	enableEmailPlugin(t, env, &fixtures.SuperAdmin)
	if rr := env.Request(t, http.MethodPut, siteEmailPath, ownSiteEmail(nil), &fixtures.Admin); rr.Code != http.StatusForbidden {
		t.Fatalf("expected site admins to be refused: %d %s", rr.Code, rr.Body.String())
	}
	if missing := missingSettings(t, env.Request(t, http.MethodPut, siteEmailPath, ownSiteEmail(map[string]any{"region": ""}), &fixtures.SuperAdmin)); len(missing) != 1 || missing[0] != "region" {
		t.Fatalf("missing = %v", missing)
	}

	send := func(siteID string) {
		t.Helper()
		if err := plugins.Get().SendEmail(context.Background(), plugins.EmailMessage{
			ID: "1", SiteID: siteID, FromName: "Primary Site", To: []string{"ada@visitor.example"}, Subject: "Hi", HTML: "<p>Hi</p>",
		}); err != nil {
			t.Fatalf("send for %q: %v", siteID, err)
		}
	}
	send("site-1")
	if from := ses.take(); len(from) != 1 || from[0] != `"Primary Site" <noreply@example.com>` {
		t.Fatalf("expected the system address with the site's name, got %v", from)
	}

	saved := env.Request(t, http.MethodPut, siteEmailPath, ownSiteEmail(nil), &fixtures.SuperAdmin)
	if saved.Code != http.StatusOK || strings.Contains(saved.Body.String(), "site-secret") || strings.Contains(saved.Body.String(), "AKIASITE") {
		t.Fatalf("save the site's email: %d %s", saved.Code, saved.Body.String())
	}
	send("site-1")
	send("site-2")
	if from := ses.take(); len(from) != 2 || from[0] != `"Primary" <hello@primary.example.com>` || from[1] != `"Primary Site" <noreply@example.com>` {
		t.Fatalf("expected only site-1 to use its own address, got %v", from)
	}

	detail, err := plugins.Get().Detail(plugins.EmailPluginID)
	if err != nil || len(detail.OwnEmailSites) != 1 || detail.OwnEmailSites[0].ID != "site-1" {
		t.Fatalf("own email sites = %+v, %v", detail.OwnEmailSites, err)
	}
	if detail.GlobalConfig["from_email"] != "noreply@example.com" {
		t.Fatalf("expected the system settings to stay, got %v", detail.GlobalConfig)
	}

	// A new address with the keys left blank keeps the stored keys, and the
	// next message uses it.
	changed := env.Request(t, http.MethodPut, siteEmailPath, ownSiteEmail(map[string]any{
		"from_email": "team@primary.example.com", "access_key_id": "", "secret_access_key": "",
	}), &fixtures.SuperAdmin)
	if changed.Code != http.StatusOK {
		t.Fatalf("change the address: %d %s", changed.Code, changed.Body.String())
	}
	send("site-1")
	if from := ses.take(); len(from) != 1 || !strings.Contains(from[0], "team@primary.example.com") {
		t.Fatalf("expected the new address, got %v", from)
	}

	back := env.Request(t, http.MethodPut, siteEmailPath, map[string]any{"use_own": false}, &fixtures.SuperAdmin)
	var settings struct {
		UseOwn bool           `json:"use_own"`
		Config map[string]any `json:"config"`
	}
	testsupport.DecodeJSON(t, back, &settings)
	if back.Code != http.StatusOK || settings.UseOwn || settings.Config["secret_access_key_configured"] != true {
		t.Fatalf("expected the keys to be kept: %d %s", back.Code, back.Body.String())
	}
	send("site-1")
	if from := ses.take(); len(from) != 1 || !strings.Contains(from[0], "noreply@example.com") {
		t.Fatalf("expected the system address again, got %v", from)
	}
}

func TestBrokenSiteEmailDoesNotAffectAnythingElse(t *testing.T) {
	env, fixtures := setupSeed(t)
	ses := newFakeSES(t)
	enableEmailPlugin(t, env, &fixtures.SuperAdmin)
	if rr := env.Request(t, http.MethodPut, siteEmailPath, ownSiteEmail(nil), &fixtures.SuperAdmin); rr.Code != http.StatusOK {
		t.Fatalf("save the site's email: %d %s", rr.Code, rr.Body.String())
	}
	mustSaveFormEmail(t, env, fixtures, notifyOnly(map[string]any{"to": []any{emailTarget("role", "editor")}}))
	ses.refuse = "primary.example.com"

	submitContact(t, env, "", map[string]any{"name": "Ada", "email": "ada@visitor.example"})
	if _, err := services.DeliverQueuedEmails(context.Background(), env.DB, "test-worker"); err != nil {
		t.Fatal(err)
	}
	var queued models.SiteEmailOutboxMessage
	if err := env.DB.First(&queued, "site_id = ?", "site-1").Error; err != nil {
		t.Fatal(err)
	}
	if queued.Status != models.EmailOutboxStatusPending || !strings.Contains(queued.LastError, "not verified") {
		t.Fatalf("expected a retry that keeps the reason, got %#v", queued)
	}
	if from := ses.take(); len(from) != 0 {
		t.Fatalf("expected no fallback to the system address, got %v", from)
	}

	var settings struct {
		LastFailure *services.SiteEmailFailure `json:"last_failure"`
		AutoReplies bool                       `json:"auto_replies"`
	}
	testsupport.DecodeJSON(t, env.Request(t, http.MethodGet, siteEmailPath, nil, &fixtures.SuperAdmin), &settings)
	if settings.AutoReplies {
		t.Fatal("no form replies to visitors yet")
	}
	if settings.LastFailure == nil || !strings.Contains(settings.LastFailure.Message, "not verified") {
		t.Fatalf("expected the failure to be shown, got %+v", settings.LastFailure)
	}
	mustSaveFormEmail(t, env, fixtures, replyOnly("Thanks", "We got it."))
	testsupport.DecodeJSON(t, env.Request(t, http.MethodGet, siteEmailPath, nil, &fixtures.SuperAdmin), &settings)
	if !settings.AutoReplies {
		t.Fatal("expected the automatic reply to be reported")
	}
	test := env.Request(t, http.MethodPost, siteEmailPath+"/test", nil, &fixtures.SuperAdmin)
	if test.Code != http.StatusUnprocessableEntity || !strings.Contains(test.Body.String(), "not verified") {
		t.Fatalf("expected the test to report the reason: %d %s", test.Code, test.Body.String())
	}

	detail, err := plugins.Get().Detail(plugins.EmailPluginID)
	if err != nil || detail.RuntimeState != string(models.PluginRuntimeStateRunning) || detail.LastError != "" {
		t.Fatalf("expected the plugin to keep running, got %+v, %v", detail, err)
	}
	if err := plugins.Get().SendEmail(context.Background(), plugins.EmailMessage{
		ID: "2", To: []string{fixtures.Author.Email}, Subject: "Reset", HTML: "<p>Reset</p>",
	}); err != nil {
		t.Fatalf("expected account email to keep working: %v", err)
	}

	// Saving the settings again clears the old failure.
	if rr := env.Request(t, http.MethodPut, siteEmailPath, map[string]any{"use_own": false}, &fixtures.SuperAdmin); strings.Contains(rr.Body.String(), "last_failure") {
		t.Fatalf("expected the failure to be cleared: %s", rr.Body.String())
	}
}

func TestASiteWithAHangingProviderDelaysNobodyElse(t *testing.T) {
	env, fixtures := setupSeed(t)
	hang := make(chan struct{})
	release := sync.OnceFunc(func() { close(hang) })
	var mu sync.Mutex
	started := map[string]int{}
	restore := services.SetEmailTransportForTests(func(_ context.Context, message plugins.EmailMessage) error {
		mu.Lock()
		started[message.SiteID]++
		mu.Unlock()
		if message.SiteID == "site-1" {
			<-hang
		}
		return nil
	})
	defer restore()

	queueForSite := func(siteID string, count int) {
		t.Helper()
		for range count {
			if err := services.QueueSiteEmail(env.DB, services.QueuedSiteEmail{
				Kind: models.EmailKindFormReply, SiteID: siteID, To: []string{"ada@visitor.example"},
				Subject: "Thanks", HTML: "<p>Thanks</p>", ExpiresAt: time.Now().Add(time.Hour),
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	queueForSite("site-1", 12)

	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		services.RunEmailOutbox(ctx)
	}()
	defer func() {
		release()
		stop()
		<-stopped
	}()
	expect := func(want map[string]int) {
		t.Helper()
		var got map[string]int
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			mu.Lock()
			got = maps.Clone(started)
			mu.Unlock()
			if maps.Equal(got, want) {
				return
			}
		}
		t.Errorf("sends by site = %v, want %v", got, want)
	}

	// The key without a site counts account email.
	expect(map[string]int{"site-1": 1})
	queueForSite("site-2", 7)
	if err := services.QueueEmail(env.DB, services.QueuedEmail{
		Kind: models.EmailKindPasswordReset, UserID: fixtures.Author.ID, Recipient: fixtures.Author.Email,
		Subject: "Reset", HTML: "<p>Reset</p>", ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	expect(map[string]int{"site-1": 1, "site-2": 7, "": 1})

	release()
	expect(map[string]int{"site-1": 12, "site-2": 7, "": 1})
}

func TestDeletingASiteRemovesItsEmailSetup(t *testing.T) {
	env, fixtures := setupSeed(t)
	if err := env.DB.Create(&models.Site{ID: "empty-site", Name: "Empty", Domain: "empty.example.com", APIAccessMode: string(models.APIAccessPublic), IsActive: true}).Error; err != nil {
		t.Fatal(err)
	}
	enableEmailPlugin(t, env, &fixtures.SuperAdmin)
	if rr := env.Request(t, http.MethodPut, "/api/admin/sites-management/empty-site/email", ownSiteEmail(nil), &fixtures.SuperAdmin); rr.Code != http.StatusOK {
		t.Fatalf("save the site's email: %d %s", rr.Code, rr.Body.String())
	}
	if rr := env.Request(t, http.MethodDelete, "/api/admin/sites-management/empty-site", nil, &fixtures.SuperAdmin); rr.Code != http.StatusOK && rr.Code != http.StatusNoContent {
		t.Fatalf("delete site: %d %s", rr.Code, rr.Body.String())
	}
	var left int64
	if err := env.DB.Model(&models.PluginConfig{}).Where("scope_id = ?", "empty-site").Count(&left).Error; err != nil || left != 0 {
		t.Fatalf("expected the settings to go with the site, got %d, %v", left, err)
	}
}
