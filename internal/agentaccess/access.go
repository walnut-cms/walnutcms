// Package agentaccess decides what a connected AI app may do. It is shared
// by the consent screen, which offers only what the user could grant, and by
// the MCP server, which re-checks everything on every call. An app's power is
// always the overlap of the scopes the user granted, the user's current role
// on the site, and the site's agent settings.
package agentaccess

import (
	"context"
	"crypto/subtle"
	"errors"
	"slices"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/agentauth"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// AccountCheck is the check agentauth runs whenever a connection is used:
// at the token endpoint and on every MCP request. The account must still be
// able to sign in and must not owe a password change or a required
// two-factor enrollment, the same gates its dashboard sessions pass. Its
// password must be the one it had when the user approved the app; a changed
// password ends the connection, as it ends dashboard sessions.
func AccountCheck(db *gorm.DB) agentauth.AccountCheck {
	return func(ctx context.Context, grant *models.AgentGrant) (*models.User, error) {
		var user models.User
		if err := db.WithContext(ctx).First(&user, "id = ?", grant.UserID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, &agentauth.AccountDenial{Description: "the account no longer exists"}
			}
			return nil, err
		}
		if subtle.ConstantTimeCompare(
			[]byte(grant.CredentialsFingerprint),
			[]byte(user.CredentialsFingerprint()),
		) != 1 {
			return nil, &agentauth.AccountDenial{
				Description:  "the password changed since this app was connected",
				RevokeReason: "password changed",
			}
		}
		if services.GetSettings().AccountAccessPolicy().Check(&user) != services.AccountAccessAllowed {
			return nil, &agentauth.AccountDenial{Description: "the account cannot sign in"}
		}
		if user.MustChangePassword {
			return nil, &agentauth.AccountDenial{Description: "the account must change its password first"}
		}
		// An administrator may require two-factor authentication after the
		// app was connected. Until the account enrolls, its apps stop like
		// its dashboard does; reconnecting leads through the gated consent
		// screen.
		enrollmentRequired, err := services.TwoFactorEnrollmentRequired(user.ID, user.Role)
		if err != nil {
			return nil, err
		}
		if enrollmentRequired {
			return nil, &agentauth.AccountDenial{Description: "the account must set up two-factor authentication first"}
		}
		return &user, nil
	}
}

// scopePermissions lists, for each scope, the role permissions that satisfy
// it; holding any one of them is enough for the role to grant the scope.
var scopePermissions = map[string][]middleware.Permission{
	agentauth.ScopeContentRead:       {middleware.PermViewContent},
	agentauth.ScopeSchemaRead:        {middleware.PermViewContentTypes},
	agentauth.ScopeAssetsRead:        {middleware.PermViewAssets},
	agentauth.ScopeContentWrite:      {middleware.PermCreateContent, middleware.PermEditContent},
	agentauth.ScopeAssetsWrite:       {middleware.PermUploadAssets},
	agentauth.ScopeContentTransition: {middleware.PermEditContent},
	agentauth.ScopeContentPublish:    {middleware.PermPublishContent},
}

var ErrPermissionBackend = errors.New("permission service is temporarily unavailable")

type SiteOption struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Role           string   `json:"role"`
	Scopes         []string `json:"scopes"`
	PublishAllowed bool     `json:"publish_allowed"`
}

// GrantableScopes returns the scopes role may grant on site, in catalog
// order. The publish scope also needs the site's admin switch.
func GrantableScopes(role string, site *models.Site) ([]string, error) {
	result := []string{}
	for _, scope := range agentauth.ScopeKeys() {
		if scope == agentauth.ScopeContentPublish && !site.AgentPublishEnabled {
			continue
		}
		for _, permission := range scopePermissions[scope] {
			allowed, err := middleware.CheckPermission(role, permission)
			if err != nil {
				return nil, ErrPermissionBackend
			}
			if allowed {
				result = append(result, scope)
				break
			}
		}
	}
	return result, nil
}

// SitesForUser lists the active, agent-enabled sites where the user's role
// may connect AI apps.
func SitesForUser(db *gorm.DB, userID, globalRole string) ([]SiteOption, error) {
	var sites []models.Site
	query := db.Model(&models.Site{}).Where("sites.is_active = ? AND sites.agent_access_enabled = ?", true, true)
	if globalRole != string(models.RoleSuperAdmin) {
		query = query.Joins("JOIN user_sites ON user_sites.site_id = sites.id").Where("user_sites.user_id = ?", userID)
	}
	if err := query.Order("sites.name ASC").Find(&sites).Error; err != nil {
		return nil, err
	}
	roles := map[string]string{}
	if globalRole != string(models.RoleSuperAdmin) {
		var memberships []models.UserSite
		if err := db.Where("user_id = ?", userID).Find(&memberships).Error; err != nil {
			return nil, err
		}
		for _, membership := range memberships {
			roles[membership.SiteID] = membership.Role
		}
	}
	options := make([]SiteOption, 0, len(sites))
	for i := range sites {
		site := &sites[i]
		role := string(models.RoleSuperAdmin)
		if globalRole != string(models.RoleSuperAdmin) {
			var ok bool
			if role, ok = roles[site.ID]; !ok {
				continue
			}
		}
		canConnect, err := middleware.CheckPermission(role, middleware.PermConnectAgents)
		if err != nil {
			return nil, ErrPermissionBackend
		}
		if !canConnect {
			continue
		}
		scopes, err := GrantableScopes(role, site)
		if err != nil {
			return nil, err
		}
		if len(scopes) == 0 {
			continue
		}
		options = append(options, SiteOption{
			ID:             site.ID,
			Name:           site.Name,
			Role:           role,
			Scopes:         scopes,
			PublishAllowed: slices.Contains(scopes, agentauth.ScopeContentPublish),
		})
	}
	return options, nil
}

// ErrInvalidSelection means the consent choice includes a site or scope the
// user cannot grant, or a site where none of the chosen scopes applies.
var ErrInvalidSelection = errors.New("the selected sites or permissions are not available to you")

// ValidateSelection checks a consent choice against the user's options and
// returns what to store: on each chosen site, the chosen scopes the user's
// role may grant there. That is exactly what the consent screen showed, so a
// site that later allows more never widens the grant. Every chosen scope must
// apply on at least one chosen site, and every chosen site must receive at
// least one scope.
func ValidateSelection(options []SiteOption, siteIDs, scopes []string) ([]agentauth.SiteScopes, error) {
	if len(siteIDs) == 0 || len(scopes) == 0 {
		return nil, ErrInvalidSelection
	}
	normalized := agentauth.NormalizeScopes(scopes)
	if len(normalized) != len(dedupe(scopes)) {
		return nil, ErrInvalidSelection
	}
	used := map[string]bool{}
	sites := make([]agentauth.SiteScopes, 0, len(siteIDs))
	for _, siteID := range dedupe(siteIDs) {
		index := slices.IndexFunc(options, func(option SiteOption) bool { return option.ID == siteID })
		if index < 0 {
			return nil, ErrInvalidSelection
		}
		granted := []string{}
		for _, scope := range normalized {
			if slices.Contains(options[index].Scopes, scope) {
				granted = append(granted, scope)
				used[scope] = true
			}
		}
		if len(granted) == 0 {
			return nil, ErrInvalidSelection
		}
		sites = append(sites, agentauth.SiteScopes{SiteID: siteID, Scopes: granted})
	}
	for _, scope := range normalized {
		if !used[scope] {
			return nil, ErrInvalidSelection
		}
	}
	return sites, nil
}

func dedupe(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if !slices.Contains(result, value) {
			result = append(result, value)
		}
	}
	return result
}
