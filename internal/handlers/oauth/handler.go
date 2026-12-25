// Package oauth serves the OAuth 2.1 endpoints that let AI apps connect to
// the MCP server: discovery metadata, authorization, token, and revocation.
// The consent screen itself is a dashboard page backed by the admin API.
package oauth

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/agentauth"
	"github.com/walnut-cms/walnutcms/internal/services"
)

type Handler struct {
	service *agentauth.Service
}

func New(service *agentauth.Service) *Handler {
	return &Handler{service: service}
}

// RequireAgentAccess hides every agent endpoint while agent access is off
// for the instance, so a disabled server is indistinguishable from one
// without MCP support.
func RequireAgentAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !services.GetSettings().AgentAccessEnabled() {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// AuthorizationServerMetadata serves RFC 8414 metadata.
func (h *Handler) AuthorizationServerMetadata(w http.ResponseWriter, _ *http.Request) {
	endpoints := h.service.Endpoints()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"issuer":                                         endpoints.Issuer,
		"authorization_endpoint":                         endpoints.AuthorizationEndpoint(),
		"token_endpoint":                                 endpoints.TokenEndpoint(),
		"revocation_endpoint":                            endpoints.RevocationEndpoint(),
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"scopes_supported":                               agentauth.ScopeKeys(),
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	})
}

// ProtectedResourceMetadata serves RFC 9728 metadata for the MCP endpoint.
func (h *Handler) ProtectedResourceMetadata(w http.ResponseWriter, _ *http.Request) {
	endpoints := h.service.Endpoints()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"resource":                 endpoints.Resource(),
		"authorization_servers":    []string{endpoints.Issuer},
		"scopes_supported":         agentauth.ScopeKeys(),
		"bearer_methods_supported": []string{"header"},
		"resource_name":            services.GetSettings().GetSiteName(),
	})
}

// Authorize starts an authorization and sends the user to the consent
// screen. Errors the app can be told about go back to its redirect URI;
// errors about the app itself are shown to the user.
func (h *Handler) Authorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	authorization, err := h.service.StartAuthorization(r.Context(), agentauth.AuthorizeRequest{
		ResponseType:        query.Get("response_type"),
		ClientID:            query.Get("client_id"),
		RedirectURI:         query.Get("redirect_uri"),
		State:               query.Get("state"),
		CodeChallenge:       query.Get("code_challenge"),
		CodeChallengeMethod: query.Get("code_challenge_method"),
		Scope:               query.Get("scope"),
		Resource:            query.Get("resource"),
	})
	if err != nil {
		var authorizeErr *agentauth.AuthorizeError
		if errors.As(err, &authorizeErr) {
			if authorizeErr.RedirectURI != "" {
				http.Redirect(w, r, authorizeErr.RedirectURL(h.service.Endpoints().Issuer), http.StatusFound)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "This app cannot be connected: "+authorizeErr.Description, http.StatusBadRequest)
			return
		}
		slog.ErrorContext(r.Context(), "Agent authorization failed", "event", "agent_authorize_failed", "error", err)
		http.Error(w, "The authorization request could not be started", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, h.service.Endpoints().ConsentURL(authorization.ID), http.StatusFound)
}

func (h *Handler) Token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeTokenError(w, &agentauth.TokenError{Code: "invalid_request", Description: "the request body must be form encoded"})
		return
	}
	form := r.PostForm
	var (
		result *agentauth.TokenResponse
		err    error
	)
	switch form.Get("grant_type") {
	case "authorization_code":
		result, err = h.service.ExchangeCode(r.Context(), agentauth.ExchangeCodeRequest{
			Code:         form.Get("code"),
			ClientID:     form.Get("client_id"),
			RedirectURI:  form.Get("redirect_uri"),
			CodeVerifier: form.Get("code_verifier"),
			Resource:     form.Get("resource"),
		})
	case "refresh_token":
		result, err = h.service.Refresh(r.Context(), agentauth.RefreshRequest{
			RefreshToken: form.Get("refresh_token"),
			ClientID:     form.Get("client_id"),
			Resource:     form.Get("resource"),
		})
	default:
		err = &agentauth.TokenError{Code: "unsupported_grant_type", Description: "grant_type must be authorization_code or refresh_token"}
	}
	if err != nil {
		var tokenErr *agentauth.TokenError
		if errors.As(err, &tokenErr) {
			writeTokenError(w, tokenErr)
			return
		}
		slog.ErrorContext(r.Context(), "Agent token request failed", "event", "agent_token_failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, agentauth.TokenError{Code: "server_error"})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// Revoke serves RFC 7009 token revocation.
func (h *Handler) Revoke(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeTokenError(w, &agentauth.TokenError{Code: "invalid_request", Description: "the request body must be form encoded"})
		return
	}
	token := strings.TrimSpace(r.PostForm.Get("token"))
	if err := h.service.Revoke(r.Context(), token, r.PostForm.Get("client_id")); err != nil {
		slog.ErrorContext(r.Context(), "Agent token revocation failed", "event", "agent_revoke_failed", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, agentauth.TokenError{Code: "temporarily_unavailable"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

func writeTokenError(w http.ResponseWriter, tokenErr *agentauth.TokenError) {
	status := http.StatusBadRequest
	if tokenErr.Code == "invalid_client" {
		status = http.StatusUnauthorized
	}
	writeJSON(w, status, tokenErr)
}

func writeJSON(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
