package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/agentaccess"
	"github.com/walnut-cms/walnutcms/internal/agentauth"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

const (
	agentTestClientID = "https://app.example.com/oauth/client.json"
	agentTestRedirect = "https://app.example.com/callback"
	agentTestVerifier = "integration-test-code-verifier-with-enough-entropy-0123"
)

type agentTestClients struct{}

func (agentTestClients) Fetch(_ context.Context, clientID string) (*agentauth.ClientMetadata, error) {
	if clientID != agentTestClientID {
		return nil, agentauth.ErrInvalidClient
	}
	return &agentauth.ClientMetadata{ClientID: clientID, ClientName: "Example agent", RedirectURIs: []string{agentTestRedirect}}, nil
}

// connectAgent runs the whole connection flow: the app's authorization
// request, the user's approval on the consent screen, and the token
// exchange. The client metadata document is served by a stub because the
// production fetcher refuses loopback addresses.
func connectAgent(t *testing.T, env *testsupport.TestEnv, user *models.User, siteIDs, scopes []string) agentauth.TokenResponse {
	t.Helper()
	sum := sha256.Sum256([]byte(agentTestVerifier))
	authService := agentauth.NewService(env.DB, agentTestClients{}, agentaccess.AccountCheck(env.DB), agentauth.NewEndpoints(services.GetConfig().AppURL))
	authorization, err := authService.StartAuthorization(context.Background(), agentauth.AuthorizeRequest{
		ResponseType:        "code",
		ClientID:            agentTestClientID,
		RedirectURI:         agentTestRedirect,
		State:               "state-1",
		CodeChallenge:       base64.RawURLEncoding.EncodeToString(sum[:]),
		CodeChallengeMethod: "S256",
	})
	if err != nil {
		t.Fatal(err)
	}

	pending := env.Request(t, http.MethodGet, "/api/admin/agents/authorizations/"+authorization.ID, nil, user)
	if pending.Code != http.StatusOK {
		t.Fatalf("load consent request: %d %s", pending.Code, pending.Body.String())
	}
	approved := env.Request(t, http.MethodPost, "/api/admin/agents/authorizations/"+authorization.ID+"/approve",
		map[string]interface{}{"site_ids": siteIDs, "scopes": scopes}, user)
	if approved.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", approved.Code, approved.Body.String())
	}
	var redirect struct {
		RedirectURL string `json:"redirect_url"`
	}
	testsupport.DecodeJSON(t, approved, &redirect)
	callback, err := url.Parse(redirect.RedirectURL)
	if err != nil {
		t.Fatal(err)
	}

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {callback.Query().Get("code")},
		"client_id":     {agentTestClientID},
		"redirect_uri":  {agentTestRedirect},
		"code_verifier": {agentTestVerifier},
	}
	exchanged := oauthForm(t, env, "/oauth/token", form)
	if exchanged.Code != http.StatusOK {
		t.Fatalf("token exchange: %d %s", exchanged.Code, exchanged.Body.String())
	}
	var tokens agentauth.TokenResponse
	if err := json.Unmarshal(exchanged.Body.Bytes(), &tokens); err != nil {
		t.Fatal(err)
	}
	return tokens
}

func oauthForm(t *testing.T, env *testsupport.TestEnv, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	testsupport.AssertOpenAPIResponse(t, req, rr)
	return rr
}

type mcpToolResult struct {
	IsError           bool                     `json:"isError"`
	Content           []map[string]interface{} `json:"content"`
	StructuredContent json.RawMessage          `json:"structuredContent"`
}

func (r mcpToolResult) text() string {
	var parts []string
	for _, item := range r.Content {
		if text, ok := item["text"].(string); ok {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

func mcpRequest(t *testing.T, env *testsupport.TestEnv, token, method string, params interface{}) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	testsupport.AssertOpenAPIResponse(t, req, rr)
	return rr
}

func callTool(t *testing.T, env *testsupport.TestEnv, token, name string, arguments interface{}) mcpToolResult {
	t.Helper()
	rr := mcpRequest(t, env, token, "tools/call", map[string]interface{}{"name": name, "arguments": arguments})
	if rr.Code != http.StatusOK {
		t.Fatalf("%s: HTTP %d %s", name, rr.Code, rr.Body.String())
	}
	var envelope struct {
		Result *mcpToolResult `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("%s: %v %s", name, err, rr.Body.String())
	}
	if envelope.Error != nil {
		t.Fatalf("%s: JSON-RPC error %s", name, envelope.Error.Message)
	}
	if envelope.Result == nil {
		t.Fatalf("%s: no result in %s", name, rr.Body.String())
	}
	return *envelope.Result
}

func TestAgentAccessIsHiddenUntilEnabled(t *testing.T) {
	env, fixtures := setupSeed(t)
	for _, path := range []string{"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource/mcp"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rr := httptest.NewRecorder()
		env.Router.ServeHTTP(rr, req)
		if rr.Code != http.StatusNotFound {
			t.Errorf("%s answered %d while agent access is off", path, rr.Code)
		}
	}
	if rr := mcpRequest(t, env, "cmsat_anything", "tools/list", map[string]interface{}{}); rr.Code != http.StatusNotFound {
		t.Errorf("/mcp answered %d while agent access is off", rr.Code)
	}
	if rr := env.Request(t, http.MethodGet, "/api/admin/agents/authorizations/00000000-0000-0000-0000-000000000000", nil, &fixtures.Editor); rr.Code != http.StatusNotFound {
		t.Errorf("consent API answered %d while agent access is off", rr.Code)
	}
}

func TestAgentDiscoveryAndAuthentication(t *testing.T) {
	env, _ := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)

	req := httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil)
	rr := httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	testsupport.AssertOpenAPIResponse(t, req, rr)
	var metadata map[string]interface{}
	if err := json.Unmarshal(rr.Body.Bytes(), &metadata); err != nil || rr.Code != http.StatusOK {
		t.Fatalf("metadata: %d %s", rr.Code, rr.Body.String())
	}
	if metadata["client_id_metadata_document_supported"] != true {
		t.Error("metadata must advertise CIMD support")
	}

	unauthenticated := mcpRequest(t, env, "", "tools/list", map[string]interface{}{})
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without a token, got %d", unauthenticated.Code)
	}
	if challenge := unauthenticated.Header().Get("WWW-Authenticate"); !strings.Contains(challenge, "/.well-known/oauth-protected-resource/mcp") {
		t.Errorf("401 must point at the resource metadata, got %q", challenge)
	}
	if rr := mcpRequest(t, env, "cmsat_forged", "tools/list", map[string]interface{}{}); rr.Code != http.StatusUnauthorized {
		t.Errorf("forged token answered %d", rr.Code)
	}
}

func TestAgentConnectionDraftsWithinRoleAndSettings(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	site := fixtures.Site.ID

	// A viewer cannot grant write access their role does not have.
	sum := sha256.Sum256([]byte(agentTestVerifier))
	viewerRequest, err := agentauth.NewService(env.DB, agentTestClients{}, agentaccess.AccountCheck(env.DB), agentauth.NewEndpoints(services.GetConfig().AppURL)).
		StartAuthorization(context.Background(), agentauth.AuthorizeRequest{
			ResponseType: "code", ClientID: agentTestClientID, RedirectURI: agentTestRedirect,
			CodeChallenge: base64.RawURLEncoding.EncodeToString(sum[:]), CodeChallengeMethod: "S256",
		})
	if err != nil {
		t.Fatal(err)
	}
	refused := env.Request(t, http.MethodPost, "/api/admin/agents/authorizations/"+viewerRequest.ID+"/approve",
		map[string]interface{}{"site_ids": []string{site}, "scopes": []string{agentauth.ScopeContentWrite}}, &fixtures.Viewer)
	if refused.Code != http.StatusUnprocessableEntity {
		t.Fatalf("viewer granted content:write: %d %s", refused.Code, refused.Body.String())
	}

	// The publish scope cannot be granted while the site keeps agents from
	// publishing.
	tokens := connectAgent(t, env, &fixtures.Editor, []string{site}, []string{
		agentauth.ScopeContentRead, agentauth.ScopeSchemaRead, agentauth.ScopeContentWrite, agentauth.ScopeContentTransition,
	})

	sites := callTool(t, env, tokens.AccessToken, "list_sites", map[string]interface{}{})
	if sites.IsError || !strings.Contains(string(sites.StructuredContent), site) {
		t.Fatalf("list_sites: %s %s", sites.text(), sites.StructuredContent)
	}
	if other := callTool(t, env, tokens.AccessToken, "get_site_schema", map[string]interface{}{"site": fixtures.SecondarySite.ID}); !other.IsError {
		t.Fatal("a site outside the connection was readable")
	}

	created := callTool(t, env, tokens.AccessToken, "create_draft", map[string]interface{}{
		"site": site, "type": "article", "idempotency_key": "draft-1",
		"fields": map[string]interface{}{"title": "Written by an agent", "content": "Hello **world**"},
	})
	if created.IsError {
		t.Fatalf("create_draft: %s", created.text())
	}
	var entry struct {
		ID             string                 `json:"id"`
		DraftVersionID string                 `json:"draft_version_id"`
		Fields         map[string]interface{} `json:"fields"`
	}
	if err := json.Unmarshal(created.StructuredContent, &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Fields["content"] != "Hello **world**" {
		t.Errorf("rich text did not round-trip as Markdown: %#v", entry.Fields["content"])
	}
	retried := callTool(t, env, tokens.AccessToken, "create_draft", map[string]interface{}{
		"site": site, "type": "article", "idempotency_key": "draft-1",
		"fields": map[string]interface{}{"title": "Written by an agent", "content": "Hello **world**"},
	})
	var retriedEntry struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(retried.StructuredContent, &retriedEntry); err != nil || retriedEntry.ID != entry.ID {
		t.Fatalf("retry with the same idempotency key created another entry: %s", retried.StructuredContent)
	}
	var version models.ContentVersion
	if err := env.DB.First(&version, "id = ?", entry.DraftVersionID).Error; err != nil {
		t.Fatal(err)
	}
	if version.CreatedVia != "Example agent" || version.CreatedBy == nil || *version.CreatedBy != fixtures.Editor.ID {
		t.Errorf("version not attributed to the user via the app: by=%v via=%q", version.CreatedBy, version.CreatedVia)
	}
	var audits int64
	env.DB.Model(&models.AuditLog{}).Where("entity_id = ? AND user_id = ?", entry.ID, fixtures.Editor.ID).Count(&audits)
	if audits == 0 {
		t.Error("draft created through MCP was not audited")
	}

	stale := callTool(t, env, tokens.AccessToken, "update_draft", map[string]interface{}{
		"site": site, "type": "article", "entry_id": entry.ID, "base_version_id": "00000000-0000-0000-0000-000000000000",
		"fields": map[string]interface{}{"title": "Overwrite"},
	})
	if !stale.IsError {
		t.Fatal("update with a stale base version was accepted")
	}

	publish := map[string]interface{}{
		"site": site, "type": "article", "entry_id": entry.ID, "transition": "publish_from_draft", "base_version_id": entry.DraftVersionID,
	}
	if blocked := callTool(t, env, tokens.AccessToken, "transition_entry", publish); !blocked.IsError {
		t.Fatal("published without the publish scope")
	}
	if err := env.DB.Model(&models.Site{}).Where("id = ?", site).Update("agent_publish_enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	publisher := connectAgent(t, env, &fixtures.Editor, []string{site}, []string{
		agentauth.ScopeContentRead, agentauth.ScopeContentTransition, agentauth.ScopeContentPublish,
	})
	// Turning the site switch off again stops publishing at once, even for a
	// connection that holds the scope.
	if err := env.DB.Model(&models.Site{}).Where("id = ?", site).Update("agent_publish_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if blocked := callTool(t, env, publisher.AccessToken, "transition_entry", publish); !blocked.IsError {
		t.Fatal("published although the site no longer allows agents to publish")
	}
	if err := env.DB.Model(&models.Site{}).Where("id = ?", site).Update("agent_publish_enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	if published := callTool(t, env, publisher.AccessToken, "transition_entry", publish); published.IsError {
		t.Fatalf("publish with every switch on: %s", published.text())
	}

	// Turning agents off for the site stops the connection there at once.
	if err := env.DB.Model(&models.Site{}).Where("id = ?", site).Update("agent_access_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if blocked := callTool(t, env, tokens.AccessToken, "get_site_schema", map[string]interface{}{"site": site}); !blocked.IsError {
		t.Fatal("site with agents turned off still answered")
	}
}

func TestAgentConnectionRevocation(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	tokens := connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID}, []string{agentauth.ScopeContentRead})

	listed := env.Request(t, http.MethodGet, "/api/admin/agents/connections", nil, &fixtures.Editor)
	var connections []struct {
		ID string `json:"id"`
	}
	testsupport.DecodeJSON(t, listed, &connections)
	if len(connections) != 1 {
		t.Fatalf("expected one connection, got %d", len(connections))
	}
	if denied := env.Request(t, http.MethodDelete, "/api/admin/agents/connections/"+connections[0].ID, nil, &fixtures.Author); denied.Code != http.StatusNotFound {
		t.Fatalf("another user disconnected the app: %d", denied.Code)
	}
	if revoked := env.Request(t, http.MethodDelete, "/api/admin/agents/connections/"+connections[0].ID, nil, &fixtures.Editor); revoked.Code != http.StatusNoContent {
		t.Fatalf("disconnect: %d %s", revoked.Code, revoked.Body.String())
	}
	if rr := mcpRequest(t, env, tokens.AccessToken, "tools/list", map[string]interface{}{}); rr.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token answered %d", rr.Code)
	}
	refreshed := oauthForm(t, env, "/oauth/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {tokens.RefreshToken}, "client_id": {agentTestClientID},
	})
	if refreshed.Code != http.StatusBadRequest {
		t.Fatalf("refresh after disconnect: %d %s", refreshed.Code, refreshed.Body.String())
	}

	// A password change disconnects apps approved with the old password.
	second := connectAgent(t, env, &fixtures.Editor, []string{fixtures.Site.ID}, []string{agentauth.ScopeContentRead})
	if err := env.DB.Model(&models.User{}).Where("id = ?", fixtures.Editor.ID).
		Update("password_hash", "$argon2id$v=19$m=19456,t=2,p=1$bmV3c2FsdA$bmV3aGFzaA").Error; err != nil {
		t.Fatal(err)
	}
	if rr := mcpRequest(t, env, second.AccessToken, "tools/list", map[string]interface{}{}); rr.Code != http.StatusUnauthorized {
		t.Fatalf("token survived a password change: %d", rr.Code)
	}
}
