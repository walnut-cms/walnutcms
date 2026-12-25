package models

import "time"

// Agent access lets an AI app act for one user through the MCP server. The
// CMS is its own OAuth 2.1 authorization server: a user approves an app on a
// consent screen, which creates an AgentGrant, and the app then exchanges
// short-lived tokens bound to that grant. Every token, code, and request
// stores only a hash of its secret.

const (
	AgentTokenKindAccess  = "access"
	AgentTokenKindRefresh = "refresh"
)

// AgentGrant is one app a user connected. Each of its sites carries the
// scopes the user approved there; what the app may do on each request is
// always those scopes intersected with the user's current role on the site.
type AgentGrant struct {
	ID         string `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	UserID     string `json:"user_id" gorm:"type:uuid;not null;index:idx_agent_grants_user"`
	ClientID   string `json:"client_id" gorm:"type:text;not null;index:idx_agent_grants_client"`
	ClientName string `json:"client_name" gorm:"type:text;not null;default:''"`
	ClientURI  string `json:"client_uri" gorm:"type:text;not null;default:''"`
	// Scopes is every scope granted on any site: what the token endpoint
	// reports. Authorization uses the per-site scopes in Sites.
	Scopes JSONStringSlice `json:"scopes" gorm:"type:jsonb;not null;default:'[]'"`
	// CredentialsFingerprint ties the grant to the user's password at
	// approval time, so a password change disconnects every app the same
	// way it ends dashboard sessions.
	CredentialsFingerprint string     `json:"-" gorm:"type:char(64);not null"`
	ExpiresAt              time.Time  `json:"expires_at" gorm:"not null;index:idx_agent_grants_expiry"`
	LastUsedAt             *time.Time `json:"last_used_at,omitempty"`
	RevokedAt              *time.Time `json:"revoked_at,omitempty" gorm:"index:idx_agent_grants_revoked"`
	RevokedReason          string     `json:"revoked_reason,omitempty" gorm:"type:text;not null;default:''"`
	CreatedAt              time.Time  `json:"created_at" gorm:"not null;default:now()"`

	Sites []AgentGrantSite `json:"sites,omitempty" gorm:"foreignKey:GrantID;constraint:OnDelete:CASCADE"`
	User  User             `json:"-" gorm:"foreignKey:UserID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (AgentGrant) TableName() string {
	return "agent_grants"
}

func (g *AgentGrant) IsActive(now time.Time) bool {
	return g.RevokedAt == nil && now.Before(g.ExpiresAt)
}

// AgentGrantSite is one site a grant covers, with the scopes the user
// approved on that site. A site that later allows more, or a role that later
// grows, never widens them without fresh consent. Removing the site removes
// it from every grant.
type AgentGrantSite struct {
	GrantID string          `json:"grant_id" gorm:"type:uuid;primaryKey"`
	SiteID  string          `json:"site_id" gorm:"primaryKey;index:idx_agent_grant_sites_site"`
	Scopes  JSONStringSlice `json:"scopes" gorm:"type:jsonb;not null;default:'[]'"`

	Site Site `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (AgentGrantSite) TableName() string {
	return "agent_grant_sites"
}

// AgentToken is an access or refresh token for one grant. Refresh tokens are
// single use: redeeming one sets UsedAt, and presenting a used one again
// revokes the whole grant because the token chain has leaked.
type AgentToken struct {
	ID        string     `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	GrantID   string     `json:"grant_id" gorm:"type:uuid;not null;index:idx_agent_tokens_grant"`
	Kind      string     `json:"kind" gorm:"type:text;not null;check:chk_agent_tokens_kind,kind IN ('access', 'refresh')"`
	TokenHash string     `json:"-" gorm:"type:char(64);not null;uniqueIndex:idx_agent_tokens_hash"`
	ExpiresAt time.Time  `json:"expires_at" gorm:"not null;index:idx_agent_tokens_expiry"`
	UsedAt    *time.Time `json:"used_at,omitempty"`
	CreatedAt time.Time  `json:"created_at" gorm:"not null;default:now()"`

	Grant AgentGrant `json:"-" gorm:"foreignKey:GrantID;constraint:OnDelete:CASCADE"`
}

func (AgentToken) TableName() string {
	return "agent_tokens"
}

// AgentAuthorization is one OAuth authorization request. It starts pending
// while the user reviews the consent screen; approving it creates the grant
// and a one-time code the app redeems at the token endpoint.
type AgentAuthorization struct {
	ID              string          `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	ClientID        string          `json:"client_id" gorm:"type:text;not null"`
	ClientName      string          `json:"client_name" gorm:"type:text;not null;default:''"`
	ClientURI       string          `json:"client_uri" gorm:"type:text;not null;default:''"`
	RedirectURI     string          `json:"redirect_uri" gorm:"type:text;not null"`
	State           string          `json:"-" gorm:"type:text;not null;default:''"`
	CodeChallenge   string          `json:"-" gorm:"type:text;not null"`
	Resource        string          `json:"resource" gorm:"type:text;not null"`
	RequestedScopes JSONStringSlice `json:"requested_scopes" gorm:"type:jsonb;not null;default:'[]'"`
	UserID          *string         `json:"user_id,omitempty" gorm:"type:uuid;index:idx_agent_authorizations_user"`
	GrantID         *string         `json:"grant_id,omitempty" gorm:"type:uuid;index:idx_agent_authorizations_grant"`
	CodeHash        *string         `json:"-" gorm:"type:char(64);uniqueIndex:idx_agent_authorizations_code"`
	DecidedAt       *time.Time      `json:"decided_at,omitempty"`
	ConsumedAt      *time.Time      `json:"consumed_at,omitempty"`
	ExpiresAt       time.Time       `json:"expires_at" gorm:"not null;index:idx_agent_authorizations_expiry"`
	CreatedAt       time.Time       `json:"created_at" gorm:"not null;default:now()"`

	User  *User       `json:"-" gorm:"foreignKey:UserID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Grant *AgentGrant `json:"-" gorm:"foreignKey:GrantID;constraint:OnDelete:CASCADE"`
}

func (AgentAuthorization) TableName() string {
	return "agent_authorizations"
}

// AgentIdempotencyKey reserves an idempotency key an app sent with a write,
// so a retried request returns the first result instead of writing twice.
// The key is reserved before the write runs and bound to the tool, the site,
// and a hash of the request, so a key reused for a different request is
// refused. CompletedAt stays nil while the write is in progress, or when its
// outcome is unknown because the result could not be stored.
type AgentIdempotencyKey struct {
	GrantID     string     `json:"grant_id" gorm:"type:uuid;primaryKey"`
	Key         string     `json:"key" gorm:"type:varchar(128);primaryKey"`
	Tool        string     `json:"tool" gorm:"type:text;not null"`
	SiteID      string     `json:"site_id" gorm:"type:text;not null"`
	RequestHash string     `json:"request_hash" gorm:"type:char(64);not null"`
	Result      string     `json:"result" gorm:"type:text;not null;default:''"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at" gorm:"not null;default:now();index:idx_agent_idempotency_keys_created"`

	Grant AgentGrant `json:"-" gorm:"foreignKey:GrantID;constraint:OnDelete:CASCADE"`
}

func (AgentIdempotencyKey) TableName() string {
	return "agent_idempotency_keys"
}
