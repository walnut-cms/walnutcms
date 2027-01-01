package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/agentaccess"
	"github.com/walnut-cms/walnutcms/internal/agentauth"
	"github.com/walnut-cms/walnutcms/internal/mcpserver"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/router"
	"github.com/walnut-cms/walnutcms/internal/services"
	webhooksvc "github.com/walnut-cms/walnutcms/internal/services/webhooks"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

// A reverse proxy on the same machine (the shipped systemd Caddyfile)
// forwards the public Host over a loopback connection. That must work, while
// any other Host on a loopback connection is refused as DNS rebinding.
func TestMCPBehindLoopbackProxy(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	tokens := connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID}, []string{agentauth.ScopeContentRead})

	const publicURL = "https://cms.example.com"
	handler := mcpserver.NewHandler(env.DB, agentauth.NewService(env.DB, agentTestClients{}, agentaccess.AccountCheck(env.DB), agentauth.NewEndpoints(publicURL)))
	send := func(host string) *httptest.ResponseRecorder {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
		loopback := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, loopback))
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	if rr := send("cms.example.com"); rr.Code != http.StatusOK {
		t.Fatalf("public host through a loopback proxy: %d %s", rr.Code, rr.Body.String())
	}
	if rr := send("localhost:8080"); rr.Code != http.StatusOK {
		t.Fatalf("loopback host: %d %s", rr.Code, rr.Body.String())
	}
	if rr := send("rebind.attacker.example"); rr.Code != http.StatusForbidden {
		t.Fatalf("foreign host on a loopback connection answered %d", rr.Code)
	}
}

// The server mounts the dashboard as a catch-all route behind the API. It must
// not answer the methods MCP does not use: clients on older protocol revisions
// ask for a GET stream again and again until they get a 405.
func TestMCPRefusesOtherMethods(t *testing.T) {
	env, _ := setupSeed(t)
	// NewCacheMiddleware would replace the cache the shared test router uses.
	mux := router.New(env.DB, &middleware.CacheMiddleware{})
	mux.Handle("/*", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("dashboard")) }))
	send := func(method string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(method, "/mcp", nil))
		return rr
	}

	methods := []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions}
	for _, method := range methods {
		if rr := send(method); rr.Code != http.StatusNotFound {
			t.Errorf("%s answered %d while agent access is off", method, rr.Code)
		}
	}
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	for _, method := range methods {
		if rr := send(method); rr.Code != http.StatusMethodNotAllowed || rr.Header().Get("Allow") != http.MethodPost {
			t.Errorf("%s answered %d with Allow %q", method, rr.Code, rr.Header().Get("Allow"))
		}
	}
	if rr := send(http.MethodPost); rr.Code != http.StatusUnauthorized {
		t.Errorf("POST without a token answered %d", rr.Code)
	}
}

// A browser-based MCP client on an allowed origin sends the protocol's own
// headers and reads the challenge that names the OAuth server.
func TestMCPWorksFromAnAllowedBrowserOrigin(t *testing.T) {
	env, _ := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	testsupport.SetSetting(t, "allowed_origins", []string{"https://inspector.example.com"})
	send := func(method, path, origin string, headers map[string]string) http.Header {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Origin", origin)
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		rr := httptest.NewRecorder()
		env.Router.ServeHTTP(rr, req)
		return rr.Header()
	}

	for _, path := range []string{"/mcp", "/.well-known/oauth-protected-resource/mcp"} {
		preflight := map[string]string{
			"Access-Control-Request-Method":  http.MethodPost,
			"Access-Control-Request-Headers": "authorization,content-type,mcp-method,mcp-name,mcp-protocol-version",
		}
		allowed := send(http.MethodOptions, path, "https://inspector.example.com", preflight)
		if got := strings.ToLower(allowed.Get("Access-Control-Allow-Headers")); !strings.Contains(got, "mcp-method, mcp-name, mcp-protocol-version") {
			t.Errorf("%s: preflight allows headers %q", path, got)
		}
		if got := send(http.MethodOptions, path, "https://other.example.com", preflight).Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("%s: preflight allows another origin: %q", path, got)
		}
	}
	challenge := send(http.MethodPost, "/mcp", "https://inspector.example.com", nil)
	if challenge.Get("WWW-Authenticate") == "" || !strings.Contains(strings.ToLower(challenge.Get("Access-Control-Expose-Headers")), "www-authenticate") {
		t.Errorf("the browser cannot read the challenge: %v", challenge)
	}
}

// Protocol revisions before 2025-06-18 allow several messages in one request.
// Each counts against the call limit, or one request could run any number.
func TestMCPBatchCountsEveryCall(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	connect := func() string {
		return connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID}, []string{agentauth.ScopeContentRead}).AccessToken
	}
	first, second := connect(), connect()
	middleware.SetRateLimitingForTests(true)
	defer middleware.SetRateLimitingForTests(false)

	send := func(token string, calls int) (*httptest.ResponseRecorder, int) {
		t.Helper()
		messages := make([]map[string]any, calls)
		for index := range messages {
			messages[index] = map[string]any{"jsonrpc": "2.0", "id": index, "method": "tools/call", "params": map[string]any{"name": "list_sites", "arguments": map[string]any{}}}
		}
		body, err := json.Marshal(messages)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(append([]byte(" \n"), body...)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+token)
		rr := httptest.NewRecorder()
		env.Router.ServeHTTP(rr, req)
		var answers []json.RawMessage
		_ = json.Unmarshal(rr.Body.Bytes(), &answers)
		return rr, len(answers)
	}

	if rr, answered := send(first, 119); rr.Code != http.StatusOK || answered != 119 {
		t.Fatalf("batch within the limit: %d with %d answers", rr.Code, answered)
	}
	if rr := mcpRequest(t, env, first, "ping", map[string]any{}); rr.Code != http.StatusOK {
		t.Fatalf("call 120: %d %s", rr.Code, rr.Body.String())
	}
	if rr := mcpRequest(t, env, first, "ping", map[string]any{}); rr.Code != http.StatusTooManyRequests {
		t.Fatalf("call 121: %d %s", rr.Code, rr.Body.String())
	}
	if rr, _ := send(second, 121); rr.Code != http.StatusTooManyRequests || rr.Header().Get("Retry-After") == "" {
		t.Fatalf("batch over the limit: %d %s", rr.Code, rr.Body.String())
	}
	// The refused batch ran nothing, so it cost one call and 119 are left.
	if rr, answered := send(second, 119); rr.Code != http.StatusOK || answered != 119 {
		t.Fatalf("batch after a refused one: %d with %d answers", rr.Code, answered)
	}
	if rr := mcpRequest(t, env, second, "ping", map[string]any{}); rr.Code != http.StatusTooManyRequests {
		t.Fatalf("call after a full minute: %d %s", rr.Code, rr.Body.String())
	}
}

// An active webhook subscription records an outbox event in the same
// transaction as the draft; the event's source must be accepted.
func TestMCPWriteWithWebhookSubscriber(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	endpoint := models.WebhookEndpoint{
		ID: uuid.New(), SiteID: fixtures.Site.ID, Name: "entry-events",
		URL: "https://hooks.example.com/entries", Status: models.WebhookStatusActive,
		APIVersion: models.WebhookAPIVersion, PayloadMode: models.WebhookPayloadFull,
		Filters: models.JSONMap{}, PayloadMappings: models.JSONMap{},
		SigningSecretCiphertext: "test-ciphertext", LogRetentionDays: 30,
	}
	if err := env.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&endpoint).Error; err != nil {
			return err
		}
		return tx.Create(&models.WebhookEventSubscription{
			ID: uuid.New(), WebhookEndpointID: endpoint.ID, EventType: webhooksvc.EventContentCreated,
		}).Error
	}); err != nil {
		t.Fatal(err)
	}
	tokens := connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID}, []string{agentauth.ScopeContentRead, agentauth.ScopeContentWrite})

	created := callTool(t, env, tokens.AccessToken, "create_draft", map[string]interface{}{
		"site": fixtures.Site.ID, "type": "article", "fields": map[string]interface{}{"title": "Announced by webhook", "content": "Body"},
	})
	if created.IsError {
		t.Fatalf("create_draft with a webhook subscriber: %s", created.text())
	}
	var event models.WebhookOutboxEvent
	if err := env.DB.Where("site_id = ? AND event_type = ?", fixtures.Site.ID, webhooksvc.EventContentCreated).First(&event).Error; err != nil {
		t.Fatalf("no outbox event: %v", err)
	}
	if event.Source != "mcp" || event.ActorType != "user" || event.ActorID == nil || *event.ActorID != fixtures.Editor.ID {
		t.Errorf("unexpected event attribution: source=%q actor=%q %v", event.Source, event.ActorType, event.ActorID)
	}
}

// A restore drains writes; MCP and the OAuth token endpoint write too.
func TestMCPAndOAuthWaitForRestore(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	tokens := connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID}, []string{agentauth.ScopeContentRead})

	services.SetMaintenanceMode(true)
	t.Cleanup(func() { services.SetMaintenanceMode(false) })

	body, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]interface{}{}})
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	rr := httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("MCP during a restore answered %d", rr.Code)
	}

	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens.RefreshToken}, "client_id": {agentTestClientID}}
	req = httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr = httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("token endpoint during a restore answered %d", rr.Code)
	}
}

// Each site keeps the permissions shown for it on the consent screen. A
// later promotion on a site does not widen the connection there.
func TestAgentScopesArePerSite(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	secondary := fixtures.SecondarySite.ID
	if err := env.DB.Create(&models.UserSite{UserID: fixtures.Editor.ID, SiteID: secondary, Role: string(models.RoleViewer)}).Error; err != nil {
		t.Fatal(err)
	}
	tokens := connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID, secondary},
		[]string{agentauth.ScopeContentRead, agentauth.ScopeContentWrite})

	listed := env.Request(t, http.MethodGet, "/api/admin/agents/connections", nil, &fixtures.Editor)
	var connections []struct {
		Sites []struct {
			ID     string   `json:"id"`
			Scopes []string `json:"scopes"`
		} `json:"sites"`
	}
	testsupport.DecodeJSON(t, listed, &connections)
	if len(connections) != 1 {
		t.Fatalf("expected one connection, got %d", len(connections))
	}
	granted := map[string]string{}
	for _, site := range connections[0].Sites {
		granted[site.ID] = strings.Join(site.Scopes, " ")
	}
	if granted[fixtures.Site.ID] != "content:read content:write" || granted[secondary] != "content:read" {
		t.Fatalf("unexpected per-site scopes: %v", granted)
	}

	if err := env.DB.Model(&models.UserSite{}).Where("user_id = ? AND site_id = ?", fixtures.Editor.ID, secondary).
		Update("role", string(models.RoleEditor)).Error; err != nil {
		t.Fatal(err)
	}
	draft := map[string]interface{}{"site": secondary, "type": "article", "fields": map[string]interface{}{"title": "Not consented", "content": "Body"}}
	if refused := callTool(t, env, tokens.AccessToken, "create_draft", draft); !refused.IsError {
		t.Fatal("a promotion widened the connection on a site without new consent")
	}
	draft["site"] = fixtures.Site.ID
	if created := callTool(t, env, tokens.AccessToken, "create_draft", draft); created.IsError {
		t.Fatalf("create_draft on the consented site: %s", created.text())
	}

	// A site that would receive none of the chosen permissions is refused.
	if err := env.DB.Model(&models.UserSite{}).Where("user_id = ? AND site_id = ?", fixtures.Editor.ID, secondary).
		Update("role", string(models.RoleViewer)).Error; err != nil {
		t.Fatal(err)
	}
	request := startAgentAuthorization(t, env)
	refused := env.Request(t, http.MethodPost, "/api/admin/agents/authorizations/"+request+"/approve",
		map[string]interface{}{"site_ids": []string{fixtures.Site.ID, secondary}, "scopes": []string{agentauth.ScopeContentWrite}}, &fixtures.Editor)
	if refused.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a site without any granted permission was accepted: %d %s", refused.Code, refused.Body.String())
	}
}

// Without content:read, write and workflow tools answer with a receipt and
// never disclose the document.
func TestAgentWritesWithoutReadReturnReceipts(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	tokens := connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID},
		[]string{agentauth.ScopeContentWrite, agentauth.ScopeContentTransition})

	created := callTool(t, env, tokens.AccessToken, "create_draft", map[string]interface{}{
		"site": fixtures.Site.ID, "type": "article", "fields": map[string]interface{}{"title": "Private draft", "content": "Secret body"},
		"taxonomy_term_ids": map[string]interface{}{"tags": []string{fixtures.TagTerm.ID.String()}},
	})
	if created.IsError {
		t.Fatalf("create_draft: %s", created.text())
	}
	var receipt struct {
		ID             string                 `json:"id"`
		Title          string                 `json:"title"`
		Author         string                 `json:"author"`
		DraftVersionID string                 `json:"draft_version_id"`
		Fields         map[string]interface{} `json:"fields"`
		ContentHidden  bool                   `json:"content_hidden"`
	}
	if err := json.Unmarshal(created.StructuredContent, &receipt); err != nil {
		t.Fatal(err)
	}
	if !receipt.ContentHidden || receipt.Title != "" || receipt.Author != "" || len(receipt.Fields) != 0 || receipt.ID == "" || receipt.DraftVersionID == "" {
		t.Fatalf("create_draft disclosed content without content:read: %s", created.StructuredContent)
	}

	updated := callTool(t, env, tokens.AccessToken, "update_draft", map[string]interface{}{
		"site": fixtures.Site.ID, "type": "article", "entry_id": receipt.ID, "base_version_id": receipt.DraftVersionID,
		"fields":            map[string]interface{}{"title": "Renamed"},
		"taxonomy_term_ids": map[string]interface{}{"categories": []string{fixtures.CategoryTerm.ID.String()}},
	})
	if updated.IsError {
		t.Fatalf("update_draft: %s", updated.text())
	}
	if strings.Contains(string(updated.StructuredContent), "Secret body") || !strings.Contains(string(updated.StructuredContent), `"content_hidden":true`) {
		t.Fatalf("update_draft disclosed untouched fields: %s", updated.StructuredContent)
	}
	var stored models.ContentEntry
	if err := env.DB.First(&stored, "id = ?", receipt.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.DisplayTitle != "Renamed" || stored.Slug != "private-draft" {
		t.Fatalf("update_draft without a slug: got title %q, slug %q", stored.DisplayTitle, stored.Slug)
	}
	var termIDs []uuid.UUID
	if err := env.DB.Model(&models.ContentVersionTerm{}).Where("content_version_id = ?", stored.DraftVersionID).Pluck("taxonomy_term_id", &termIDs).Error; err != nil {
		t.Fatal(err)
	}
	if len(termIDs) != 2 || !slices.Contains(termIDs, fixtures.TagTerm.ID) || !slices.Contains(termIDs, fixtures.CategoryTerm.ID) {
		t.Fatalf("update_draft with only categories: got terms %v", termIDs)
	}
}

func TestAgentReadsTheAuthorOfTheRequestedVersion(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	id := fixtures.ArticleEntry.ID
	entryDetail(t, env.Request(t, http.MethodPost, "/api/admin/site-1/content/article/"+id.String()+"/transitions/start_revision", map[string]string{}, &fixtures.Editor), http.StatusOK)
	entryDetail(t, saveDraft(t, env, &fixtures.Editor, "article", id, map[string]any{"author_id": fixtures.Editor.ID}), http.StatusOK)
	tokens := connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID}, []string{agentauth.ScopeContentRead})

	for version, want := range map[string]string{"draft": fixtures.Editor.Name, "published": fixtures.Author.Name} {
		result := callTool(t, env, tokens.AccessToken, "get_entry", map[string]interface{}{
			"site": fixtures.Site.ID, "type": "article", "entry_id": id.String(), "version": version,
		})
		if result.IsError {
			t.Fatalf("get_entry: %s", result.text())
		}
		var entry struct {
			Author string `json:"author"`
		}
		if err := json.Unmarshal(result.StructuredContent, &entry); err != nil {
			t.Fatal(err)
		}
		if entry.Author != want {
			t.Errorf("author of the %s version = %q, want %q", version, entry.Author, want)
		}
	}
}

// An idempotency key belongs to one request: reusing it for a different
// one is refused instead of returning the first result.
func TestAgentIdempotencyKeyIsBoundToRequest(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	tokens := connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID}, []string{agentauth.ScopeContentRead, agentauth.ScopeContentWrite})

	first := map[string]interface{}{
		"site": fixtures.Site.ID, "type": "article", "idempotency_key": "shared-key",
		"fields": map[string]interface{}{"title": "First", "content": "Body"},
	}
	if created := callTool(t, env, tokens.AccessToken, "create_draft", first); created.IsError {
		t.Fatalf("create_draft: %s", created.text())
	}
	second := map[string]interface{}{
		"site": fixtures.Site.ID, "type": "article", "idempotency_key": "shared-key",
		"fields": map[string]interface{}{"title": "Second", "content": "Body"},
	}
	reused := callTool(t, env, tokens.AccessToken, "create_draft", second)
	if !reused.IsError || !strings.Contains(reused.text(), "different request") {
		t.Fatalf("a reused key returned another request's result: %s", reused.text())
	}

	// A write that fails releases its key.
	invalid := map[string]interface{}{"site": fixtures.Site.ID, "type": "missing-type", "idempotency_key": "retry-key", "fields": map[string]interface{}{}}
	for attempt := 0; attempt < 2; attempt++ {
		failed := callTool(t, env, tokens.AccessToken, "create_draft", invalid)
		if !failed.IsError || strings.Contains(failed.text(), "still running") {
			t.Fatalf("attempt %d: a failed write kept its key reserved: %s", attempt, failed.text())
		}
	}
}

// Making two-factor authentication mandatory stops existing connections of
// accounts that have not enrolled, like their dashboard sessions.
func TestAgentConnectionsRequireTwoFactorEnrollment(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	tokens := connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID}, []string{agentauth.ScopeContentRead})

	testsupport.SetSetting(t, "two_factor_requirement", string(services.TwoFactorRequirementEveryone))
	t.Cleanup(func() { testsupport.SetSetting(t, "two_factor_requirement", string(services.TwoFactorRequirementOff)) })
	if rr := mcpRequest(t, env, tokens.AccessToken, "tools/list", map[string]interface{}{}); rr.Code != http.StatusUnauthorized {
		t.Fatalf("a connection of an unenrolled account answered %d", rr.Code)
	}
}

// get_site_schema follows the dashboard's permissions for taxonomies and
// workflows.
func TestAgentSchemaFollowsDefinitionPermissions(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	tokens := connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID}, []string{agentauth.ScopeSchemaRead})

	var editor models.Role
	if err := env.DB.Where("key = ?", string(middleware.RoleEditor)).First(&editor).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Where("role_id = ? AND permission IN ?", editor.ID,
		[]string{string(middleware.PermViewTaxonomies), string(middleware.PermManageTaxonomies), string(middleware.PermViewWorkflows)}).
		Delete(&models.RolePermission{}).Error; err != nil {
		t.Fatal(err)
	}
	middleware.InvalidatePermissionCache()
	t.Cleanup(middleware.InvalidatePermissionCache)

	schema := callTool(t, env, tokens.AccessToken, "get_site_schema", map[string]interface{}{"site": fixtures.Site.ID})
	if schema.IsError {
		t.Fatalf("get_site_schema: %s", schema.text())
	}
	var output struct {
		ContentTypes []json.RawMessage `json:"content_types"`
		Taxonomies   []json.RawMessage `json:"taxonomies"`
		Workflows    []json.RawMessage `json:"workflows"`
	}
	if err := json.Unmarshal(schema.StructuredContent, &output); err != nil {
		t.Fatal(err)
	}
	if len(output.ContentTypes) == 0 || len(output.Taxonomies) != 0 || len(output.Workflows) != 0 {
		t.Fatalf("schema ignored taxonomy and workflow permissions: %d types, %d taxonomies, %d workflows",
			len(output.ContentTypes), len(output.Taxonomies), len(output.Workflows))
	}
}

// The schema must ask for the version up front: an app that leaves it out
// only learns from an error that nearly every transition needs it.
func TestAgentTransitionAsksForTheReviewedVersion(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	if err := env.DB.Model(&models.Site{}).Where("id = ?", fixtures.Site.ID).Update("agent_publish_enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	tokens := connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID}, []string{
		agentauth.ScopeContentRead, agentauth.ScopeContentWrite, agentauth.ScopeContentTransition, agentauth.ScopeContentPublish,
	})

	var listed struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				InputSchema struct {
					Required []string `json:"required"`
				} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	testsupport.DecodeJSON(t, mcpRequest(t, env, tokens.AccessToken, "tools/list", map[string]interface{}{}), &listed)
	found := false
	for _, tool := range listed.Result.Tools {
		if tool.Name == "transition_entry" {
			found = true
			if !slices.Contains(tool.InputSchema.Required, "base_version_id") {
				t.Errorf("transition_entry does not require base_version_id: %v", tool.InputSchema.Required)
			}
		}
	}
	if !found {
		t.Fatal("transition_entry is not listed")
	}

	type entryState struct {
		ID             string `json:"id"`
		Stage          string `json:"stage"`
		DraftVersionID string `json:"draft_version_id"`
	}
	read := func(result mcpToolResult) entryState {
		t.Helper()
		if result.IsError {
			t.Fatalf("tool failed: %s", result.text())
		}
		var state entryState
		if err := json.Unmarshal(result.StructuredContent, &state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	draft := read(callTool(t, env, tokens.AccessToken, "create_draft", map[string]interface{}{
		"site": fixtures.Site.ID, "type": "article", "fields": map[string]interface{}{"title": "Round trip", "content": "Body"},
	}))
	arguments := map[string]interface{}{"site": fixtures.Site.ID, "type": "article", "entry_id": draft.ID, "transition": "publish_from_draft"}
	missing := callTool(t, env, tokens.AccessToken, "transition_entry", arguments)
	if !missing.IsError || !strings.Contains(missing.text(), "base_version_id") {
		t.Fatalf("transition without a version: error=%v %s", missing.IsError, missing.text())
	}

	arguments["base_version_id"] = draft.DraftVersionID
	if published := read(callTool(t, env, tokens.AccessToken, "transition_entry", arguments)); published.Stage != "published" {
		t.Fatalf("stage after publishing: %q", published.Stage)
	}
	// A published entry still has a draft version ID to pass on.
	live := read(callTool(t, env, tokens.AccessToken, "get_entry", map[string]interface{}{
		"site": fixtures.Site.ID, "type": "article", "entry_id": draft.ID,
	}))
	if live.DraftVersionID == "" {
		t.Fatal("published entry has no draft_version_id")
	}
	arguments["transition"], arguments["base_version_id"] = "start_revision", live.DraftVersionID
	if revised := read(callTool(t, env, tokens.AccessToken, "transition_entry", arguments)); revised.Stage != "draft" {
		t.Fatalf("stage after start_revision: %q", revised.Stage)
	}
}

type namedAgentClient string

func (name namedAgentClient) Fetch(_ context.Context, clientID string) (*agentauth.ClientMetadata, error) {
	return &agentauth.ClientMetadata{ClientID: clientID, ClientName: string(name), RedirectURIs: []string{agentTestRedirect}}, nil
}

func TestAgentAuthorizationAcceptsAnyAppName(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	for name, want := range map[string]string{
		strings.Repeat("a", 119) + "é and more": strings.Repeat("a", 119),
		"Exam\x00ple":                           "Example",
	} {
		authorization, err := agentauth.NewService(env.DB, namedAgentClient(name), agentaccess.AccountCheck(env.DB), agentauth.NewEndpoints(services.GetConfig().AppURL)).
			StartAuthorization(context.Background(), agentauth.AuthorizeRequest{
				ResponseType: "code", ClientID: agentTestClientID, RedirectURI: agentTestRedirect,
				CodeChallenge: "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", CodeChallengeMethod: "S256",
			})
		if err != nil {
			t.Errorf("app name %q: %v", name, err)
			continue
		}
		var consent struct {
			ClientName string `json:"client_name"`
		}
		testsupport.DecodeJSON(t, env.Request(t, http.MethodGet, "/api/admin/agents/authorizations/"+authorization.ID, nil, &fixtures.Editor), &consent)
		if consent.ClientName != want {
			t.Errorf("app name %q shown as %q, want %q", name, consent.ClientName, want)
		}
	}
}

func startAgentAuthorization(t *testing.T, env *testsupport.TestEnv) string {
	t.Helper()
	authorization, err := agentauth.NewService(env.DB, agentTestClients{}, agentaccess.AccountCheck(env.DB), agentauth.NewEndpoints(services.GetConfig().AppURL)).
		StartAuthorization(context.Background(), agentauth.AuthorizeRequest{
			ResponseType: "code", ClientID: agentTestClientID, RedirectURI: agentTestRedirect,
			CodeChallenge: "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", CodeChallengeMethod: "S256",
		})
	if err != nil {
		t.Fatal(err)
	}
	return authorization.ID
}
