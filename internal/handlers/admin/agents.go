package admin

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/walnut-cms/walnutcms/internal/agentaccess"
	"github.com/walnut-cms/walnutcms/internal/agentauth"
	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// The consent screen and the "Connected apps" lists. The OAuth protocol
// endpoints live in handlers/oauth; these are dashboard calls made with the
// user's own session.

func (h *Handler) agentService() *agentauth.Service {
	appURL := ""
	if cfg := services.GetConfig(); cfg != nil {
		appURL = cfg.AppURL
	}
	return agentauth.NewService(h.db, nil, agentaccess.AccountCheck(h.db), agentauth.NewEndpoints(appURL))
}

type agentAuthorizationResponse struct {
	ID              string                   `json:"id"`
	ClientName      string                   `json:"client_name"`
	ClientID        string                   `json:"client_id"`
	ClientHost      string                   `json:"client_host"`
	ClientURI       string                   `json:"client_uri,omitempty"`
	RedirectHost    string                   `json:"redirect_host"`
	RequestedScopes []string                 `json:"requested_scopes"`
	ExpiresAt       time.Time                `json:"expires_at"`
	Scopes          []agentauth.ScopeInfo    `json:"scopes"`
	Sites           []agentaccess.SiteOption `json:"sites"`
}

func agentsDisabled(w http.ResponseWriter) bool {
	if services.GetSettings().AgentAccessEnabled() {
		return false
	}
	response.Error(w, http.StatusNotFound, "agent_access_disabled", "AI app connections are turned off for this instance")
	return true
}

func (h *Handler) GetAgentAuthorization(w http.ResponseWriter, r *http.Request) {
	if agentsDisabled(w) {
		return
	}
	user := middleware.GetUser(r.Context())
	authorization, err := h.agentService().PendingAuthorization(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeAgentError(w, err)
		return
	}
	sites, err := agentaccess.SitesForUser(h.db.WithContext(r.Context()), user.ID, user.Role)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, agentAuthorizationResponse{
		ID:              authorization.ID,
		ClientName:      authorization.ClientName,
		ClientID:        authorization.ClientID,
		ClientHost:      hostOf(authorization.ClientID),
		ClientURI:       authorization.ClientURI,
		RedirectHost:    hostOf(authorization.RedirectURI),
		RequestedScopes: authorization.RequestedScopes,
		ExpiresAt:       authorization.ExpiresAt,
		Scopes:          agentauth.Scopes(),
		Sites:           sites,
	})
}

type approveAgentRequest struct {
	SiteIDs []string `json:"site_ids"`
	Scopes  []string `json:"scopes"`
}

type agentRedirectResponse struct {
	RedirectURL string `json:"redirect_url"`
}

func (h *Handler) ApproveAgentAuthorization(w http.ResponseWriter, r *http.Request) {
	if agentsDisabled(w) {
		return
	}
	var request approveAgentRequest
	if !httprequest.DecodeStrictJSON(w, r, &request) {
		return
	}
	user := middleware.GetUser(r.Context())
	service := h.agentService()
	authorization, err := service.PendingAuthorization(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeAgentError(w, err)
		return
	}
	options, err := agentaccess.SitesForUser(h.db.WithContext(r.Context()), user.ID, user.Role)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	// The user may grant less than the app asked for, never more.
	for _, scope := range request.Scopes {
		if !slices.Contains([]string(authorization.RequestedScopes), scope) {
			writeAgentError(w, agentaccess.ErrInvalidSelection)
			return
		}
	}
	sites, err := agentaccess.ValidateSelection(options, request.SiteIDs, request.Scopes)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	var account models.User
	if err := h.db.WithContext(r.Context()).Select("id", "password_hash").First(&account, "id = ?", user.ID).Error; err != nil {
		response.InternalError(w, "The request could not be completed")
		return
	}
	redirect, err := service.Approve(r.Context(), authorization.ID, agentauth.Approval{
		UserID:                 user.ID,
		CredentialsFingerprint: account.CredentialsFingerprint(),
		Sites:                  sites,
	})
	if err != nil {
		writeAgentError(w, err)
		return
	}
	granted := make(map[string][]string, len(sites))
	for _, site := range sites {
		granted[site.SiteID] = site.Scopes
	}
	middleware.AddMutationAuditValues(r.Context(), map[string]interface{}{
		"client_name": authorization.ClientName,
		"client_id":   authorization.ClientID,
		"site_scopes": granted,
	})
	response.JSON(w, http.StatusOK, agentRedirectResponse{RedirectURL: redirect})
}

func (h *Handler) DenyAgentAuthorization(w http.ResponseWriter, r *http.Request) {
	if agentsDisabled(w) {
		return
	}
	user := middleware.GetUser(r.Context())
	redirect, err := h.agentService().Deny(r.Context(), chi.URLParam(r, "id"), user.ID)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	response.JSON(w, http.StatusOK, agentRedirectResponse{RedirectURL: redirect})
}

type agentConnectionSite struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
}

type agentConnectionResponse struct {
	ID            string                `json:"id"`
	ClientName    string                `json:"client_name"`
	ClientHost    string                `json:"client_host"`
	Scopes        []string              `json:"scopes"`
	Sites         []agentConnectionSite `json:"sites"`
	UserID        string                `json:"user_id"`
	UserEmail     string                `json:"user_email,omitempty"`
	CreatedAt     time.Time             `json:"created_at"`
	LastUsedAt    *time.Time            `json:"last_used_at,omitempty"`
	ExpiresAt     time.Time             `json:"expires_at"`
	RevokedAt     *time.Time            `json:"revoked_at,omitempty"`
	RevokedReason string                `json:"revoked_reason,omitempty"`
}

func (h *Handler) ListMyAgentConnections(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	h.listAgentConnections(w, r, agentauth.GrantFilter{UserID: user.ID, IncludeRevoked: true}, false)
}

func (h *Handler) ListAllAgentConnections(w http.ResponseWriter, r *http.Request) {
	h.listAgentConnections(w, r, agentauth.GrantFilter{}, true)
}

func (h *Handler) listAgentConnections(w http.ResponseWriter, r *http.Request, filter agentauth.GrantFilter, withUsers bool) {
	grants, err := h.agentService().ListGrants(r.Context(), filter)
	if err != nil {
		response.InternalError(w, "Failed to load connected apps")
		return
	}
	siteNames, userEmails, err := h.agentConnectionLabels(r, grants, withUsers)
	if err != nil {
		response.InternalError(w, "Failed to load connected apps")
		return
	}
	result := make([]agentConnectionResponse, 0, len(grants))
	for _, grant := range grants {
		sites := make([]agentConnectionSite, 0, len(grant.Sites))
		for _, site := range grant.Sites {
			sites = append(sites, agentConnectionSite{ID: site.SiteID, Name: siteNames[site.SiteID], Scopes: site.Scopes})
		}
		result = append(result, agentConnectionResponse{
			ID:            grant.ID,
			ClientName:    grant.ClientName,
			ClientHost:    hostOf(grant.ClientID),
			Scopes:        grant.Scopes,
			Sites:         sites,
			UserID:        grant.UserID,
			UserEmail:     userEmails[grant.UserID],
			CreatedAt:     grant.CreatedAt,
			LastUsedAt:    grant.LastUsedAt,
			ExpiresAt:     grant.ExpiresAt,
			RevokedAt:     grant.RevokedAt,
			RevokedReason: grant.RevokedReason,
		})
	}
	response.JSON(w, http.StatusOK, result)
}

func (h *Handler) agentConnectionLabels(r *http.Request, grants []models.AgentGrant, withUsers bool) (map[string]string, map[string]string, error) {
	siteIDs := []string{}
	userIDs := []string{}
	for _, grant := range grants {
		userIDs = append(userIDs, grant.UserID)
		for _, site := range grant.Sites {
			siteIDs = append(siteIDs, site.SiteID)
		}
	}
	siteNames := map[string]string{}
	userEmails := map[string]string{}
	db := h.db.WithContext(r.Context())
	if len(siteIDs) > 0 {
		var sites []models.Site
		if err := db.Select("id", "name").Where("id IN ?", siteIDs).Find(&sites).Error; err != nil {
			return nil, nil, err
		}
		for _, site := range sites {
			siteNames[site.ID] = site.Name
		}
	}
	if withUsers && len(userIDs) > 0 {
		var users []models.User
		if err := db.Select("id", "email").Where("id IN ?", userIDs).Find(&users).Error; err != nil {
			return nil, nil, err
		}
		for _, user := range users {
			userEmails[user.ID] = user.Email
		}
	}
	return siteNames, userEmails, nil
}

func (h *Handler) RevokeMyAgentConnection(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if err := h.agentService().RevokeGrant(r.Context(), chi.URLParam(r, "id"), user.ID, "disconnected by the user"); err != nil {
		writeAgentError(w, err)
		return
	}
	response.NoContent(w)
}

func (h *Handler) RevokeAgentConnection(w http.ResponseWriter, r *http.Request) {
	if err := h.agentService().RevokeGrant(r.Context(), chi.URLParam(r, "id"), "", "disconnected by an administrator"); err != nil {
		writeAgentError(w, err)
		return
	}
	response.NoContent(w)
}

func writeAgentError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, agentauth.ErrAuthorizationNotFound):
		response.Error(w, http.StatusNotFound, "authorization_not_found", "This connection request has expired or was already answered. Start again from the app.")
	case errors.Is(err, agentauth.ErrGrantNotFound):
		response.NotFound(w, "Connected app")
	case errors.Is(err, agentaccess.ErrInvalidSelection):
		response.Error(w, http.StatusUnprocessableEntity, "invalid_selection", "Choose at least one site and permission that your role allows.")
	case errors.Is(err, agentaccess.ErrPermissionBackend):
		response.Error(w, http.StatusServiceUnavailable, "permission_backend_unavailable", "Permission service is temporarily unavailable")
	default:
		response.InternalError(w, "The request could not be completed")
	}
}

func hostOf(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return parsed.Host
}
