package agentauth

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/models"
)

// Endpoints derives every URL the protocol publishes from the instance's
// public APP_URL. The issuer is the APP_URL origin and the MCP resource is
// served at /mcp on the same origin.
type Endpoints struct {
	Issuer string
}

func NewEndpoints(appURL string) Endpoints {
	return Endpoints{Issuer: strings.TrimRight(strings.TrimSpace(appURL), "/")}
}

func (e Endpoints) Resource() string              { return e.Issuer + "/mcp" }
func (e Endpoints) AuthorizationEndpoint() string { return e.Issuer + "/oauth/authorize" }
func (e Endpoints) TokenEndpoint() string         { return e.Issuer + "/oauth/token" }
func (e Endpoints) RevocationEndpoint() string    { return e.Issuer + "/oauth/revoke" }
func (e Endpoints) ResourceMetadataURL() string {
	return e.Issuer + "/.well-known/oauth-protected-resource/mcp"
}

// ConsentURL is the dashboard page where the user reviews a request.
func (e Endpoints) ConsentURL(authorizationID string) string {
	return e.Issuer + "/connect/" + url.PathEscape(authorizationID)
}

// MatchesResource reports whether an RFC 8707 resource value names this
// server's MCP endpoint.
func (e Endpoints) MatchesResource(resource string) bool {
	return strings.TrimRight(resource, "/") == e.Resource()
}

// AccountCheck confirms that the user behind a connection may still act
// through it and returns the account. It returns an *AccountDenial when the
// account may not, and any other error when the check could not run.
type AccountCheck func(ctx context.Context, grant *models.AgentGrant) (*models.User, error)

// AccountDenial means the account behind a connection may not use it right
// now. RevokeReason is set when the denial is final for the connection, such
// as a password change, so the connection is revoked instead of refused.
type AccountDenial struct {
	Description  string
	RevokeReason string
}

func (e *AccountDenial) Error() string {
	return e.Description
}

type Service struct {
	db        *gorm.DB
	clients   ClientMetadataFetcher
	accounts  AccountCheck
	endpoints Endpoints
	now       func() time.Time
}

// NewService builds the service. clients fetches CIMD documents; accounts
// runs whenever a connection is used, at the token endpoint and on every
// MCP request. A service built without one refuses those calls.
func NewService(db *gorm.DB, clients ClientMetadataFetcher, accounts AccountCheck, endpoints Endpoints) *Service {
	return &Service{db: db, clients: clients, accounts: accounts, endpoints: endpoints, now: time.Now}
}

func (s *Service) checkAccount(ctx context.Context, grant *models.AgentGrant) (*models.User, error) {
	if s.accounts == nil {
		return nil, errors.New("account check is not configured")
	}
	return s.accounts(ctx, grant)
}

// refuseAccount answers a token request whose account was denied, revoking
// the connection first when the denial ends it. It runs after the token
// transaction, which holds locks on the rows revocation deletes.
func (s *Service) refuseAccount(ctx context.Context, grantID string, denial *AccountDenial) error {
	if denial.RevokeReason != "" {
		if err := s.RevokeGrant(ctx, grantID, "", denial.RevokeReason); err != nil && !errors.Is(err, ErrGrantNotFound) {
			return err
		}
	}
	return invalidGrant(denial.Description)
}

func (s *Service) Endpoints() Endpoints {
	return s.endpoints
}

type AuthorizeRequest struct {
	ResponseType        string
	ClientID            string
	RedirectURI         string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
	Scope               string
	Resource            string
}

// AuthorizeError is an authorization failure. When RedirectURI is empty the
// client or redirect URI could not be trusted, so the error is shown to the
// user instead of being sent back to the app (RFC 6749 section 4.1.2.1).
type AuthorizeError struct {
	Code        string
	Description string
	RedirectURI string
	State       string
}

func (e *AuthorizeError) Error() string {
	return e.Code + ": " + e.Description
}

func (e *AuthorizeError) RedirectURL(issuer string) string {
	values := url.Values{}
	values.Set("error", e.Code)
	if e.Description != "" {
		values.Set("error_description", e.Description)
	}
	return callbackURL(e.RedirectURI, values, e.State, issuer)
}

func callbackURL(redirectURI string, values url.Values, state, issuer string) string {
	if state != "" {
		values.Set("state", state)
	}
	values.Set("iss", issuer)
	separator := "?"
	if strings.Contains(redirectURI, "?") {
		separator = "&"
	}
	return redirectURI + separator + values.Encode()
}

// StartAuthorization validates an authorization request, fetches the app's
// metadata document, and stores the pending request for the consent screen.
func (s *Service) StartAuthorization(ctx context.Context, request AuthorizeRequest) (*models.AgentAuthorization, error) {
	if s.clients == nil {
		return nil, errors.New("client metadata fetcher is not configured")
	}
	client, err := s.clients.Fetch(ctx, request.ClientID)
	if err != nil {
		return nil, &AuthorizeError{Code: "invalid_client", Description: strings.TrimPrefix(err.Error(), ErrInvalidClient.Error()+": ")}
	}
	if request.RedirectURI == "" || !client.AllowsRedirect(request.RedirectURI) {
		return nil, &AuthorizeError{Code: "invalid_request", Description: "redirect_uri is not registered in the client metadata document"}
	}
	fail := func(code, description string) error {
		return &AuthorizeError{Code: code, Description: description, RedirectURI: request.RedirectURI, State: request.State}
	}
	if request.ResponseType != "code" {
		return nil, fail("unsupported_response_type", "only response_type=code is supported")
	}
	if request.CodeChallengeMethod != "S256" || !validCodeChallenge(request.CodeChallenge) {
		return nil, fail("invalid_request", "PKCE with code_challenge_method=S256 is required")
	}
	if request.Resource != "" && !s.endpoints.MatchesResource(request.Resource) {
		return nil, fail("invalid_target", "resource must be "+s.endpoints.Resource())
	}
	if len(request.State) > 1024 {
		return nil, fail("invalid_request", "state is too long")
	}

	// A request that names no scope this server defines, either none at all
	// or only foreign ones such as openid, offers the whole catalog; the
	// user still chooses on the consent screen.
	scopes := ParseScopes(request.Scope)
	if len(scopes) == 0 {
		scopes = ScopeKeys()
	}
	now := s.now()
	authorization := models.AgentAuthorization{
		ClientID:        request.ClientID,
		ClientName:      client.DisplayName(),
		ClientURI:       client.ClientURI,
		RedirectURI:     request.RedirectURI,
		State:           request.State,
		CodeChallenge:   request.CodeChallenge,
		Resource:        s.endpoints.Resource(),
		RequestedScopes: scopes,
		ExpiresAt:       now.Add(AuthorizationRequestLifetime),
		CreatedAt:       now,
	}
	if err := s.db.WithContext(ctx).Create(&authorization).Error; err != nil {
		return nil, err
	}
	return &authorization, nil
}

// ErrAuthorizationNotFound means the request is missing, decided, or expired.
var ErrAuthorizationNotFound = errors.New("authorization request not found or expired")

func (s *Service) PendingAuthorization(ctx context.Context, id string) (*models.AgentAuthorization, error) {
	if !isUUID(id) {
		return nil, ErrAuthorizationNotFound
	}
	var authorization models.AgentAuthorization
	err := s.db.WithContext(ctx).
		Where("id = ? AND decided_at IS NULL AND expires_at > ?", id, s.now()).
		First(&authorization).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAuthorizationNotFound
		}
		return nil, err
	}
	return &authorization, nil
}

type SiteScopes struct {
	SiteID string
	Scopes []string
}

// Approval is what the user chose on the consent screen. The caller has
// already checked each site's scopes against the user's permissions there.
type Approval struct {
	UserID                 string
	CredentialsFingerprint string
	Sites                  []SiteScopes
}

// Approve records the user's consent, creates the grant, and returns the app
// callback URL carrying a one-time authorization code.
func (s *Service) Approve(ctx context.Context, authorizationID string, approval Approval) (string, error) {
	if len(approval.Sites) == 0 {
		return "", errors.New("choose at least one site")
	}
	sites := make([]models.AgentGrantSite, 0, len(approval.Sites))
	var all []string
	for _, site := range approval.Sites {
		siteScopes := NormalizeScopes(site.Scopes)
		if site.SiteID == "" || len(siteScopes) == 0 || slices.ContainsFunc(sites, func(existing models.AgentGrantSite) bool { return existing.SiteID == site.SiteID }) {
			return "", errors.New("choose at least one permission for each site")
		}
		sites = append(sites, models.AgentGrantSite{SiteID: site.SiteID, Scopes: siteScopes})
		all = append(all, siteScopes...)
	}
	scopes := NormalizeScopes(all)
	if len(approval.CredentialsFingerprint) != 64 {
		return "", errors.New("credentials fingerprint is required")
	}
	code, err := newSecret(authorizationCodePrefix)
	if err != nil {
		return "", err
	}

	var redirect string
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		authorization, err := lockPendingAuthorization(tx, authorizationID, s.now())
		if err != nil {
			return err
		}
		now := s.now()
		grant := models.AgentGrant{
			UserID:                 approval.UserID,
			ClientID:               authorization.ClientID,
			ClientName:             authorization.ClientName,
			ClientURI:              authorization.ClientURI,
			Scopes:                 scopes,
			CredentialsFingerprint: approval.CredentialsFingerprint,
			ExpiresAt:              now.Add(GrantLifetime),
			CreatedAt:              now,
		}
		if err := tx.Create(&grant).Error; err != nil {
			return err
		}
		for i := range sites {
			sites[i].GrantID = grant.ID
		}
		if err := tx.Create(&sites).Error; err != nil {
			return err
		}
		codeHash := HashSecret(code)
		if err := tx.Model(&models.AgentAuthorization{}).Where("id = ?", authorization.ID).Updates(map[string]interface{}{
			"user_id":    approval.UserID,
			"grant_id":   grant.ID,
			"code_hash":  codeHash,
			"decided_at": now,
			"expires_at": now.Add(AuthorizationCodeLifetime),
		}).Error; err != nil {
			return err
		}
		values := url.Values{}
		values.Set("code", code)
		redirect = callbackURL(authorization.RedirectURI, values, authorization.State, s.endpoints.Issuer)
		return nil
	})
	if err != nil {
		return "", err
	}
	return redirect, nil
}

// Deny records that the user refused and returns the app callback URL that
// reports access_denied.
func (s *Service) Deny(ctx context.Context, authorizationID, userID string) (string, error) {
	var redirect string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		authorization, err := lockPendingAuthorization(tx, authorizationID, s.now())
		if err != nil {
			return err
		}
		if err := tx.Model(&models.AgentAuthorization{}).Where("id = ?", authorization.ID).Updates(map[string]interface{}{
			"user_id":    userID,
			"decided_at": s.now(),
		}).Error; err != nil {
			return err
		}
		redirect = (&AuthorizeError{
			Code:        "access_denied",
			Description: "the user denied the request",
			RedirectURI: authorization.RedirectURI,
			State:       authorization.State,
		}).RedirectURL(s.endpoints.Issuer)
		return nil
	})
	return redirect, err
}

func lockPendingAuthorization(tx *gorm.DB, id string, now time.Time) (*models.AgentAuthorization, error) {
	if !isUUID(id) {
		return nil, ErrAuthorizationNotFound
	}
	var authorization models.AgentAuthorization
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND decided_at IS NULL AND expires_at > ?", id, now).
		First(&authorization).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAuthorizationNotFound
		}
		return nil, err
	}
	return &authorization, nil
}

type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope"`
}

type TokenError struct {
	Code        string `json:"error"`
	Description string `json:"error_description,omitempty"`
}

func (e *TokenError) Error() string {
	return e.Code + ": " + e.Description
}

func invalidGrant(description string) *TokenError {
	return &TokenError{Code: "invalid_grant", Description: description}
}

type ExchangeCodeRequest struct {
	Code         string
	ClientID     string
	RedirectURI  string
	CodeVerifier string
	Resource     string
}

// ExchangeCode redeems a one-time code. Presenting a code twice revokes the
// grant it created, because a replayed code means it was intercepted.
func (s *Service) ExchangeCode(ctx context.Context, request ExchangeCodeRequest) (*TokenResponse, error) {
	if request.Code == "" || request.ClientID == "" || request.CodeVerifier == "" {
		return nil, &TokenError{Code: "invalid_request", Description: "code, client_id, and code_verifier are required"}
	}
	if request.Resource != "" && !s.endpoints.MatchesResource(request.Resource) {
		return nil, &TokenError{Code: "invalid_target", Description: "resource must be " + s.endpoints.Resource()}
	}

	var (
		response      *TokenResponse
		replayedGrant string
		deniedGrant   string
		denial        *AccountDenial
	)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var authorization models.AgentAuthorization
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("code_hash = ?", HashSecret(request.Code)).
			First(&authorization).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return invalidGrant("authorization code is invalid")
			}
			return err
		}
		now := s.now()
		if authorization.ConsumedAt != nil {
			if authorization.GrantID != nil {
				replayedGrant = *authorization.GrantID
			}
			return nil
		}
		if !now.Before(authorization.ExpiresAt) || authorization.GrantID == nil {
			return invalidGrant("authorization code has expired")
		}
		if authorization.ClientID != request.ClientID {
			return invalidGrant("client_id does not match the authorization request")
		}
		if authorization.RedirectURI != request.RedirectURI {
			return invalidGrant("redirect_uri does not match the authorization request")
		}
		if !verifyPKCE(request.CodeVerifier, authorization.CodeChallenge) {
			return invalidGrant("code_verifier does not match the code challenge")
		}
		if err := tx.Model(&models.AgentAuthorization{}).Where("id = ?", authorization.ID).Update("consumed_at", now).Error; err != nil {
			return err
		}
		grant, err := loadActiveGrant(tx, *authorization.GrantID, now)
		if err != nil {
			return err
		}
		// The code stays consumed when the account is refused, so it can
		// never be redeemed later.
		if _, err := s.checkAccount(ctx, grant); err != nil {
			if errors.As(err, &denial) {
				deniedGrant = grant.ID
				return nil
			}
			return err
		}
		response, err = issueTokens(tx, grant, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	if replayedGrant != "" {
		if err := s.RevokeGrant(ctx, replayedGrant, "", "authorization code reused"); err != nil && !errors.Is(err, ErrGrantNotFound) {
			return nil, err
		}
		return nil, invalidGrant("authorization code was already used; the connection has been revoked")
	}
	if denial != nil {
		return nil, s.refuseAccount(ctx, deniedGrant, denial)
	}
	if response == nil {
		return nil, invalidGrant("authorization code was already used")
	}
	return response, nil
}

type RefreshRequest struct {
	RefreshToken string
	ClientID     string
	Resource     string
}

// Refresh rotates a refresh token. A refresh token presented again after
// RefreshReuseGracePeriod revokes the grant: one copy was stolen, and the
// server cannot tell which. Inside the grace period a repeat gets a fresh
// pair instead, because clients that refresh from parallel requests send the
// same token more than once.
func (s *Service) Refresh(ctx context.Context, request RefreshRequest) (*TokenResponse, error) {
	if request.RefreshToken == "" || request.ClientID == "" {
		return nil, &TokenError{Code: "invalid_request", Description: "refresh_token and client_id are required"}
	}
	if request.Resource != "" && !s.endpoints.MatchesResource(request.Resource) {
		return nil, &TokenError{Code: "invalid_target", Description: "resource must be " + s.endpoints.Resource()}
	}

	var (
		response      *TokenResponse
		replayedGrant string
		deniedGrant   string
		denial        *AccountDenial
	)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var token models.AgentToken
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("token_hash = ? AND kind = ?", HashSecret(request.RefreshToken), models.AgentTokenKindRefresh).
			First(&token).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return invalidGrant("refresh token is invalid")
			}
			return err
		}
		now := s.now()
		if token.UsedAt != nil && now.Sub(*token.UsedAt) > RefreshReuseGracePeriod {
			replayedGrant = token.GrantID
			return nil
		}
		if !now.Before(token.ExpiresAt) {
			return invalidGrant("refresh token has expired")
		}
		grant, err := loadActiveGrant(tx, token.GrantID, now)
		if err != nil {
			return err
		}
		if grant.ClientID != request.ClientID {
			return invalidGrant("client_id does not match the connection")
		}
		if _, err := s.checkAccount(ctx, grant); err != nil {
			if errors.As(err, &denial) {
				deniedGrant = grant.ID
				return nil
			}
			return err
		}
		// A repeat inside the grace period keeps the first use's time, so
		// the period never extends past the first redemption.
		if token.UsedAt == nil {
			if err := tx.Model(&models.AgentToken{}).Where("id = ?", token.ID).Update("used_at", now).Error; err != nil {
				return err
			}
		}
		response, err = issueTokens(tx, grant, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	if replayedGrant != "" {
		if err := s.RevokeGrant(ctx, replayedGrant, "", "refresh token reused"); err != nil && !errors.Is(err, ErrGrantNotFound) {
			return nil, err
		}
		return nil, invalidGrant("refresh token was already used; the connection has been revoked")
	}
	if denial != nil {
		return nil, s.refuseAccount(ctx, deniedGrant, denial)
	}
	return response, nil
}

func loadActiveGrant(tx *gorm.DB, grantID string, now time.Time) (*models.AgentGrant, error) {
	var grant models.AgentGrant
	if err := tx.Where("id = ?", grantID).First(&grant).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, invalidGrant("the connection no longer exists")
		}
		return nil, err
	}
	if !grant.IsActive(now) {
		return nil, invalidGrant("the connection was revoked or has expired")
	}
	return &grant, nil
}

func issueTokens(tx *gorm.DB, grant *models.AgentGrant, now time.Time) (*TokenResponse, error) {
	accessToken, err := newSecret(accessTokenPrefix)
	if err != nil {
		return nil, err
	}
	refreshToken, err := newSecret(refreshTokenPrefix)
	if err != nil {
		return nil, err
	}
	accessExpiry := minTime(now.Add(AccessTokenLifetime), grant.ExpiresAt)
	refreshExpiry := minTime(now.Add(RefreshTokenIdleLifetime), grant.ExpiresAt)
	tokens := []models.AgentToken{
		{GrantID: grant.ID, Kind: models.AgentTokenKindAccess, TokenHash: HashSecret(accessToken), ExpiresAt: accessExpiry, CreatedAt: now},
		{GrantID: grant.ID, Kind: models.AgentTokenKindRefresh, TokenHash: HashSecret(refreshToken), ExpiresAt: refreshExpiry, CreatedAt: now},
	}
	if err := tx.Create(&tokens).Error; err != nil {
		return nil, err
	}
	return &TokenResponse{
		AccessToken:  accessToken,
		TokenType:    "Bearer",
		ExpiresIn:    int(accessExpiry.Sub(now).Seconds()),
		RefreshToken: refreshToken,
		Scope:        strings.Join(grant.Scopes, " "),
	}, nil
}

// Revoke implements RFC 7009. Revoking either token of a connection ends the
// whole connection. Unknown tokens succeed silently, as the RFC requires.
func (s *Service) Revoke(ctx context.Context, token, clientID string) error {
	if token == "" {
		return nil
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var record models.AgentToken
		if err := tx.Where("token_hash = ?", HashSecret(token)).First(&record).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		var grant models.AgentGrant
		if err := tx.Where("id = ?", record.GrantID).First(&grant).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if clientID != "" && grant.ClientID != clientID {
			return nil
		}
		return revokeGrantTx(tx, grant.ID, "revoked by the app", s.now())
	})
}

// RevokeGrant ends a connection from the dashboard. ownerID limits the call
// to the user's own connections; an empty ownerID is for administrators.
func (s *Service) RevokeGrant(ctx context.Context, grantID, ownerID, reason string) error {
	if !isUUID(grantID) {
		return ErrGrantNotFound
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Where("id = ?", grantID)
		if ownerID != "" {
			query = query.Where("user_id = ?", ownerID)
		}
		var grant models.AgentGrant
		if err := query.First(&grant).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrGrantNotFound
			}
			return err
		}
		if grant.RevokedAt != nil {
			return nil
		}
		return revokeGrantTx(tx, grant.ID, reason, s.now())
	})
}

// ErrGrantNotFound means the connection does not exist or is not the
// caller's.
var ErrGrantNotFound = errors.New("connection not found")

func revokeGrantTx(tx *gorm.DB, grantID, reason string, now time.Time) error {
	if err := tx.Model(&models.AgentGrant{}).
		Where("id = ? AND revoked_at IS NULL", grantID).
		Updates(map[string]interface{}{"revoked_at": now, "revoked_reason": reason}).Error; err != nil {
		return err
	}
	return tx.Where("grant_id = ?", grantID).Delete(&models.AgentToken{}).Error
}

type AccessGrant struct {
	User  models.User
	Grant models.AgentGrant
	// SiteScopes maps each site of the connection to the scopes granted there.
	SiteScopes map[string][]string
	ExpiresAt  time.Time
}

// ErrInvalidAccessToken means the token is unknown, expired, or its
// connection has ended.
var ErrInvalidAccessToken = errors.New("invalid access token")

// VerifyAccessToken resolves an access token to its live connection and the
// account acting through it. It returns ErrInvalidAccessToken for an unknown
// or ended token and an *AccountDenial when the account may not use the
// connection; a denial that ends the connection revokes it.
func (s *Service) VerifyAccessToken(ctx context.Context, token string) (*AccessGrant, error) {
	if !IsAccessToken(token) {
		return nil, ErrInvalidAccessToken
	}
	now := s.now()
	var record models.AgentToken
	err := s.db.WithContext(ctx).
		Where("token_hash = ? AND kind = ? AND expires_at > ?", HashSecret(token), models.AgentTokenKindAccess, now).
		First(&record).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrInvalidAccessToken
		}
		return nil, err
	}
	var grant models.AgentGrant
	if err := s.db.WithContext(ctx).Preload("Sites").Where("id = ?", record.GrantID).First(&grant).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrInvalidAccessToken
		}
		return nil, err
	}
	if !grant.IsActive(now) {
		return nil, ErrInvalidAccessToken
	}
	user, err := s.checkAccount(ctx, &grant)
	if err != nil {
		var denial *AccountDenial
		if errors.As(err, &denial) && denial.RevokeReason != "" {
			if revokeErr := s.RevokeGrant(ctx, grant.ID, "", denial.RevokeReason); revokeErr != nil && !errors.Is(revokeErr, ErrGrantNotFound) {
				return nil, revokeErr
			}
		}
		return nil, err
	}
	if grant.LastUsedAt == nil || now.Sub(*grant.LastUsedAt) > time.Minute {
		_ = s.db.WithContext(ctx).Model(&models.AgentGrant{}).Where("id = ?", grant.ID).Update("last_used_at", now).Error
	}
	siteScopes := make(map[string][]string, len(grant.Sites))
	for _, site := range grant.Sites {
		siteScopes[site.SiteID] = site.Scopes
	}
	return &AccessGrant{User: *user, Grant: grant, SiteScopes: siteScopes, ExpiresAt: record.ExpiresAt}, nil
}

type GrantFilter struct {
	UserID         string
	IncludeRevoked bool
}

func (s *Service) ListGrants(ctx context.Context, filter GrantFilter) ([]models.AgentGrant, error) {
	query := s.db.WithContext(ctx).Preload("Sites").Order("created_at DESC")
	if filter.UserID != "" {
		query = query.Where("user_id = ?", filter.UserID)
	}
	if !filter.IncludeRevoked {
		query = query.Where("revoked_at IS NULL AND expires_at > ?", s.now())
	}
	var grants []models.AgentGrant
	if err := query.Limit(500).Find(&grants).Error; err != nil {
		return nil, err
	}
	return grants, nil
}

// Retention for finished records. Revoked and expired connections stay
// visible for a while so users can see what ended and why.
const (
	finishedGrantRetention = 30 * 24 * time.Hour
	idempotencyRetention   = 24 * time.Hour
)

// Cleanup removes expired requests, tokens, idempotency records, and
// connections that ended long ago.
func Cleanup(ctx context.Context, db *gorm.DB, now time.Time) error {
	steps := []struct {
		name  string
		query func() *gorm.DB
	}{
		{"authorizations", func() *gorm.DB {
			return db.WithContext(ctx).Where("expires_at < ?", now.Add(-time.Hour)).Delete(&models.AgentAuthorization{})
		}},
		// A used refresh token stays until it would have expired, so
		// presenting it again is still recognized as a replay and ends the
		// connection instead of looking like an unknown token.
		{"tokens", func() *gorm.DB {
			return db.WithContext(ctx).Where("expires_at < ?", now).Delete(&models.AgentToken{})
		}},
		{"idempotency keys", func() *gorm.DB {
			return db.WithContext(ctx).Where("created_at < ?", now.Add(-idempotencyRetention)).Delete(&models.AgentIdempotencyKey{})
		}},
		{"grants", func() *gorm.DB {
			cutoff := now.Add(-finishedGrantRetention)
			return db.WithContext(ctx).Where("revoked_at < ? OR expires_at < ?", cutoff, cutoff).Delete(&models.AgentGrant{})
		}},
	}
	for _, step := range steps {
		if err := step.query().Error; err != nil {
			return fmt.Errorf("clean up agent %s: %w", step.name, err)
		}
	}
	return nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func isUUID(value string) bool {
	_, err := uuid.Parse(value)
	return err == nil
}
