package agentauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/testdatabase"
)

const (
	testClientID = "https://app.example.com/oauth/client.json"
	testRedirect = "https://app.example.com/callback"
	testIssuer   = "https://cms.example.com"
	// Matches the users table check; tests never verify the password.
	testPasswordHash = "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA"
)

type staticClients map[string]*ClientMetadata

func (c staticClients) Fetch(_ context.Context, clientID string) (*ClientMetadata, error) {
	if metadata, ok := c[clientID]; ok {
		return metadata, nil
	}
	return nil, ErrInvalidClient
}

type flowFixture struct {
	db       *gorm.DB
	service  *Service
	clock    time.Time
	userID   string
	siteID   string
	verifier string
	// denial, when set, is what the account check answers.
	denial *AccountDenial
}

// checkAccount stands in for agentaccess.AccountCheck: it loads the account
// and answers f.denial when a test sets one.
func (f *flowFixture) checkAccount(ctx context.Context, grant *models.AgentGrant) (*models.User, error) {
	if f.denial != nil {
		return nil, f.denial
	}
	var user models.User
	if err := f.db.WithContext(ctx).First(&user, "id = ?", grant.UserID).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

func newFlowFixture(t *testing.T) *flowFixture {
	t.Helper()
	connection := testdatabase.IsolatedURL(t)
	if err := database.RunMigrations(connection); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenWithPool(context.Background(), connection, 4, 2, time.Minute, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	user := models.User{Email: "agent-owner@example.com", PasswordHash: new(testPasswordHash), IsApproved: true, IsActive: true}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	site := models.Site{ID: "site-one", Name: "Site one", IsActive: true}
	if err := db.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	fixture := &flowFixture{
		db:       db,
		clock:    time.Now().UTC().Truncate(time.Microsecond),
		userID:   user.ID,
		siteID:   site.ID,
		verifier: strings.Repeat("k", 50),
	}
	fixture.service = NewService(db, staticClients{testClientID: {
		ClientID:     testClientID,
		ClientName:   "Example app",
		RedirectURIs: []string{testRedirect},
	}}, fixture.checkAccount, NewEndpoints(testIssuer))
	fixture.service.now = func() time.Time { return fixture.clock }
	return fixture
}

func (f *flowFixture) challenge() string {
	sum := sha256.Sum256([]byte(f.verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (f *flowFixture) approve(t *testing.T, scopes ...string) string {
	t.Helper()
	ctx := context.Background()
	authorization, err := f.service.StartAuthorization(ctx, AuthorizeRequest{
		ResponseType:        "code",
		ClientID:            testClientID,
		RedirectURI:         testRedirect,
		State:               "opaque-state",
		CodeChallenge:       f.challenge(),
		CodeChallengeMethod: "S256",
		Scope:               strings.Join(scopes, " "),
		Resource:            testIssuer + "/mcp",
	})
	if err != nil {
		t.Fatal(err)
	}
	redirect, err := f.service.Approve(ctx, authorization.ID, Approval{
		UserID:                 f.userID,
		CredentialsFingerprint: strings.Repeat("f", 64),
		Sites:                  []SiteScopes{{SiteID: f.siteID, Scopes: scopes}},
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(redirect)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	if !strings.HasPrefix(redirect, testRedirect+"?") || query.Get("state") != "opaque-state" || query.Get("iss") != testIssuer {
		t.Fatalf("unexpected callback %s", redirect)
	}
	if _, err := f.service.PendingAuthorization(ctx, authorization.ID); !errors.Is(err, ErrAuthorizationNotFound) {
		t.Fatalf("approved request still pending: %v", err)
	}
	return query.Get("code")
}

func (f *flowFixture) exchange(code string) (*TokenResponse, error) {
	return f.service.ExchangeCode(context.Background(), ExchangeCodeRequest{
		Code: code, ClientID: testClientID, RedirectURI: testRedirect, CodeVerifier: f.verifier, Resource: testIssuer + "/mcp",
	})
}

func assertInvalidGrant(t *testing.T, err error) {
	t.Helper()
	var tokenErr *TokenError
	if !errors.As(err, &tokenErr) || tokenErr.Code != "invalid_grant" {
		t.Fatalf("want invalid_grant, got %v", err)
	}
}

func TestAuthorizationCodeFlow(t *testing.T) {
	f := newFlowFixture(t)
	ctx := context.Background()
	code := f.approve(t, ScopeContentRead, ScopeContentWrite)

	if _, err := f.service.ExchangeCode(ctx, ExchangeCodeRequest{
		Code: code, ClientID: testClientID, RedirectURI: testRedirect, CodeVerifier: strings.Repeat("x", 50),
	}); err == nil {
		t.Fatal("wrong PKCE verifier accepted")
	}
	tokens, err := f.exchange(code)
	if err != nil {
		t.Fatal(err)
	}
	if tokens.Scope != "content:read content:write" || tokens.ExpiresIn != int(AccessTokenLifetime.Seconds()) {
		t.Fatalf("unexpected token response %+v", tokens)
	}
	access, err := f.service.VerifyAccessToken(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if access.Grant.UserID != f.userID || len(access.SiteScopes) != 1 || len(access.SiteScopes[f.siteID]) != 2 {
		t.Fatalf("unexpected grant %+v", access)
	}
	if _, err := f.service.VerifyAccessToken(ctx, tokens.RefreshToken); !errors.Is(err, ErrInvalidAccessToken) {
		t.Fatal("refresh token accepted as an access token")
	}

	f.clock = f.clock.Add(AccessTokenLifetime + time.Second)
	if _, err := f.service.VerifyAccessToken(ctx, tokens.AccessToken); !errors.Is(err, ErrInvalidAccessToken) {
		t.Fatal("expired access token accepted")
	}
	rotated, err := f.service.Refresh(ctx, RefreshRequest{RefreshToken: tokens.RefreshToken, ClientID: testClientID})
	if err != nil {
		t.Fatal(err)
	}
	if rotated.RefreshToken == tokens.RefreshToken {
		t.Fatal("refresh token was not rotated")
	}
	if _, err := f.service.VerifyAccessToken(ctx, rotated.AccessToken); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Refresh(ctx, RefreshRequest{RefreshToken: rotated.RefreshToken, ClientID: "https://other.example.com/client.json"}); err == nil {
		t.Fatal("refresh with another client_id accepted")
	}
}

func TestReplayedCodeRevokesConnection(t *testing.T) {
	f := newFlowFixture(t)
	code := f.approve(t, ScopeContentRead)
	tokens, err := f.exchange(code)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.exchange(code)
	assertInvalidGrant(t, err)
	if _, err := f.service.VerifyAccessToken(context.Background(), tokens.AccessToken); !errors.Is(err, ErrInvalidAccessToken) {
		t.Fatal("tokens survived a replayed authorization code")
	}
}

func TestReusedRefreshTokenRevokesConnection(t *testing.T) {
	f := newFlowFixture(t)
	ctx := context.Background()
	tokens, err := f.exchange(f.approve(t, ScopeContentRead))
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := f.service.Refresh(ctx, RefreshRequest{RefreshToken: tokens.RefreshToken, ClientID: testClientID})
	if err != nil {
		t.Fatal(err)
	}
	f.clock = f.clock.Add(RefreshReuseGracePeriod + time.Second)
	_, err = f.service.Refresh(ctx, RefreshRequest{RefreshToken: tokens.RefreshToken, ClientID: testClientID})
	assertInvalidGrant(t, err)
	if _, err := f.service.VerifyAccessToken(ctx, rotated.AccessToken); !errors.Is(err, ErrInvalidAccessToken) {
		t.Fatal("rotated access token survived refresh token reuse")
	}
	_, err = f.service.Refresh(ctx, RefreshRequest{RefreshToken: rotated.RefreshToken, ClientID: testClientID})
	assertInvalidGrant(t, err)
	var grant models.AgentGrant
	if err := f.db.First(&grant, "user_id = ?", f.userID).Error; err != nil {
		t.Fatal(err)
	}
	if grant.RevokedAt == nil || grant.RevokedReason != "refresh token reused" {
		t.Fatalf("grant not revoked: %+v", grant)
	}
}

// Clients that refresh from parallel requests present the same token more
// than once. A repeat inside the grace period gets a fresh pair and leaves
// the connection alone; the period runs from the first use and never
// extends.
func TestRefreshReuseInsideGracePeriod(t *testing.T) {
	f := newFlowFixture(t)
	ctx := context.Background()
	tokens, err := f.exchange(f.approve(t, ScopeContentRead))
	if err != nil {
		t.Fatal(err)
	}
	first, err := f.service.Refresh(ctx, RefreshRequest{RefreshToken: tokens.RefreshToken, ClientID: testClientID})
	if err != nil {
		t.Fatal(err)
	}
	f.clock = f.clock.Add(RefreshReuseGracePeriod / 2)
	second, err := f.service.Refresh(ctx, RefreshRequest{RefreshToken: tokens.RefreshToken, ClientID: testClientID})
	if err != nil {
		t.Fatalf("repeat inside the grace period refused: %v", err)
	}
	if second.RefreshToken == first.RefreshToken || second.AccessToken == first.AccessToken {
		t.Fatal("repeat inside the grace period returned the first pair")
	}
	for _, access := range []string{first.AccessToken, second.AccessToken} {
		if _, err := f.service.VerifyAccessToken(ctx, access); err != nil {
			t.Fatalf("token from a parallel refresh rejected: %v", err)
		}
	}
	if _, err := f.service.Refresh(ctx, RefreshRequest{RefreshToken: tokens.RefreshToken, ClientID: "https://other.example.com/client.json"}); err == nil {
		t.Fatal("repeat with another client_id accepted")
	}

	// A third use just past the first use's grace period is a replay, even
	// though it is inside the period measured from the second use.
	f.clock = f.clock.Add(RefreshReuseGracePeriod/2 + time.Second)
	_, err = f.service.Refresh(ctx, RefreshRequest{RefreshToken: tokens.RefreshToken, ClientID: testClientID})
	assertInvalidGrant(t, err)
	if _, err := f.service.VerifyAccessToken(ctx, second.AccessToken); !errors.Is(err, ErrInvalidAccessToken) {
		t.Fatal("connection survived a replay after the grace period")
	}
}

// The token endpoint refuses an account the MCP endpoint would refuse, and
// a denial that ends the connection revokes it.
func TestTokenEndpointChecksAccount(t *testing.T) {
	f := newFlowFixture(t)
	ctx := context.Background()
	tokens, err := f.exchange(f.approve(t, ScopeContentRead))
	if err != nil {
		t.Fatal(err)
	}

	f.denial = &AccountDenial{Description: "the account cannot sign in"}
	_, err = f.service.Refresh(ctx, RefreshRequest{RefreshToken: tokens.RefreshToken, ClientID: testClientID})
	assertInvalidGrant(t, err)
	var denial *AccountDenial
	if _, err := f.service.VerifyAccessToken(ctx, tokens.AccessToken); !errors.As(err, &denial) {
		t.Fatalf("disabled account's token accepted: %v", err)
	}
	_, err = f.exchange(f.approve(t, ScopeContentRead))
	assertInvalidGrant(t, err)

	// A temporary denial leaves the connection usable once it lifts.
	f.denial = nil
	if _, err := f.service.Refresh(ctx, RefreshRequest{RefreshToken: tokens.RefreshToken, ClientID: testClientID}); err != nil {
		t.Fatalf("refresh after the denial lifted: %v", err)
	}

	second, err := f.exchange(f.approve(t, ScopeContentRead))
	if err != nil {
		t.Fatal(err)
	}
	access, err := f.service.VerifyAccessToken(ctx, second.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	f.denial = &AccountDenial{Description: "the password changed", RevokeReason: "password changed"}
	_, err = f.service.Refresh(ctx, RefreshRequest{RefreshToken: second.RefreshToken, ClientID: testClientID})
	assertInvalidGrant(t, err)
	var grant models.AgentGrant
	if err := f.db.First(&grant, "id = ?", access.Grant.ID).Error; err != nil {
		t.Fatal(err)
	}
	if grant.RevokedAt == nil || grant.RevokedReason != "password changed" {
		t.Fatalf("final denial did not revoke the connection: %+v", grant)
	}
}

// Housekeeping must keep a used refresh token long enough that replaying it
// later is still caught.
func TestRefreshReplayDetectedAfterCleanup(t *testing.T) {
	f := newFlowFixture(t)
	ctx := context.Background()
	tokens, err := f.exchange(f.approve(t, ScopeContentRead))
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := f.service.Refresh(ctx, RefreshRequest{RefreshToken: tokens.RefreshToken, ClientID: testClientID})
	if err != nil {
		t.Fatal(err)
	}
	f.clock = f.clock.Add(48 * time.Hour)
	if err := Cleanup(ctx, f.db, f.clock); err != nil {
		t.Fatal(err)
	}
	_, err = f.service.Refresh(ctx, RefreshRequest{RefreshToken: tokens.RefreshToken, ClientID: testClientID})
	assertInvalidGrant(t, err)
	_, err = f.service.Refresh(ctx, RefreshRequest{RefreshToken: rotated.RefreshToken, ClientID: testClientID})
	assertInvalidGrant(t, err)
	var grant models.AgentGrant
	if err := f.db.First(&grant, "user_id = ?", f.userID).Error; err != nil {
		t.Fatal(err)
	}
	if grant.RevokedReason != "refresh token reused" {
		t.Fatalf("replay after cleanup did not revoke the connection: %+v", grant)
	}
}

func TestExpiredCodeAndGrantLifetime(t *testing.T) {
	f := newFlowFixture(t)
	ctx := context.Background()
	code := f.approve(t, ScopeContentRead)
	f.clock = f.clock.Add(AuthorizationCodeLifetime + time.Second)
	_, err := f.exchange(code)
	assertInvalidGrant(t, err)

	tokens, err := f.exchange(f.approve(t, ScopeContentRead))
	if err != nil {
		t.Fatal(err)
	}
	// Refreshing every 20 days stays inside the 30-day idle window, yet the
	// connection still ends at its 90-day limit.
	step := 20 * 24 * time.Hour
	refresh := tokens.RefreshToken
	for day := 20; day <= 80; day += 20 {
		f.clock = f.clock.Add(step)
		next, err := f.service.Refresh(ctx, RefreshRequest{RefreshToken: refresh, ClientID: testClientID})
		if err != nil {
			t.Fatalf("refresh on day %d: %v", day, err)
		}
		refresh = next.RefreshToken
	}
	f.clock = f.clock.Add(step)
	_, err = f.service.Refresh(ctx, RefreshRequest{RefreshToken: refresh, ClientID: testClientID})
	assertInvalidGrant(t, err)
}

func TestRevocationAndOwnership(t *testing.T) {
	f := newFlowFixture(t)
	ctx := context.Background()
	tokens, err := f.exchange(f.approve(t, ScopeContentRead))
	if err != nil {
		t.Fatal(err)
	}
	access, err := f.service.VerifyAccessToken(ctx, tokens.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	other := models.User{Email: "someone-else@example.com", PasswordHash: new(testPasswordHash), IsApproved: true, IsActive: true}
	if err := f.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.service.RevokeGrant(ctx, access.Grant.ID, other.ID, "nope"); !errors.Is(err, ErrGrantNotFound) {
		t.Fatalf("another user revoked the connection: %v", err)
	}
	if err := f.service.Revoke(ctx, "cmsrt_unknown", testClientID); err != nil {
		t.Fatalf("unknown token must revoke silently: %v", err)
	}
	if err := f.service.Revoke(ctx, tokens.RefreshToken, testClientID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.VerifyAccessToken(ctx, tokens.AccessToken); !errors.Is(err, ErrInvalidAccessToken) {
		t.Fatal("revoking the refresh token left the access token working")
	}
	grants, err := f.service.ListGrants(ctx, GrantFilter{UserID: f.userID})
	if err != nil || len(grants) != 0 {
		t.Fatalf("revoked grant listed as active: %v %v", grants, err)
	}

	f.clock = f.clock.Add(finishedGrantRetention + time.Hour)
	if err := Cleanup(ctx, f.db, f.clock); err != nil {
		t.Fatal(err)
	}
	var remaining int64
	if err := f.db.Model(&models.AgentGrant{}).Count(&remaining).Error; err != nil || remaining != 0 {
		t.Fatalf("cleanup kept %d grants: %v", remaining, err)
	}
}

func TestAuthorizeErrors(t *testing.T) {
	f := newFlowFixture(t)
	ctx := context.Background()
	base := AuthorizeRequest{
		ResponseType: "code", ClientID: testClientID, RedirectURI: testRedirect, State: "s",
		CodeChallenge: f.challenge(), CodeChallengeMethod: "S256",
	}
	check := func(name string, mutate func(*AuthorizeRequest), code string, toApp bool) {
		request := base
		mutate(&request)
		_, err := f.service.StartAuthorization(ctx, request)
		var authorizeErr *AuthorizeError
		if !errors.As(err, &authorizeErr) || authorizeErr.Code != code || (authorizeErr.RedirectURI != "") != toApp {
			t.Errorf("%s: got %v", name, err)
		}
	}
	check("unknown client", func(r *AuthorizeRequest) { r.ClientID = "https://evil.example.com/c.json" }, "invalid_client", false)
	check("unregistered redirect", func(r *AuthorizeRequest) { r.RedirectURI = "https://evil.example.com/cb" }, "invalid_request", false)
	check("plain PKCE", func(r *AuthorizeRequest) { r.CodeChallengeMethod = "plain" }, "invalid_request", true)
	check("token response", func(r *AuthorizeRequest) { r.ResponseType = "token" }, "unsupported_response_type", true)
	check("other resource", func(r *AuthorizeRequest) { r.Resource = "https://other.example.com/mcp" }, "invalid_target", true)

	authorization, err := f.service.StartAuthorization(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(authorization.RequestedScopes) != len(ScopeKeys()) {
		t.Errorf("empty scope must request every scope, got %v", authorization.RequestedScopes)
	}
	foreign := base
	foreign.Scope = "openid profile"
	if offered, err := f.service.StartAuthorization(ctx, foreign); err != nil || len(offered.RequestedScopes) != len(ScopeKeys()) {
		t.Errorf("a request with only unknown scopes must offer every scope, got %v %v", offered, err)
	}
	redirect, err := f.service.Deny(ctx, authorization.ID, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	if parsed, _ := url.Parse(redirect); parsed.Query().Get("error") != "access_denied" || parsed.Query().Get("iss") != testIssuer {
		t.Errorf("deny callback %s", redirect)
	}
	if _, err := f.service.Approve(ctx, authorization.ID, Approval{
		UserID: f.userID, CredentialsFingerprint: strings.Repeat("f", 64), Sites: []SiteScopes{{SiteID: f.siteID, Scopes: []string{ScopeContentRead}}},
	}); !errors.Is(err, ErrAuthorizationNotFound) {
		t.Errorf("denied request was approved: %v", err)
	}
}
