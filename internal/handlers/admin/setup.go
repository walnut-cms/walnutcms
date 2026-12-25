package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/deviceproof"
	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/security/clientip"
	"github.com/walnut-cms/walnutcms/internal/security/email"
	"github.com/walnut-cms/walnutcms/internal/security/passwords"
	"github.com/walnut-cms/walnutcms/internal/services"
)

type ClaimInstanceSetupRequest struct {
	Token           string          `json:"token"`
	Email           string          `json:"email"`
	Password        string          `json:"password"`
	Name            string          `json:"name"`
	DeviceName      string          `json:"device_name"`
	DevicePublicKey json.RawMessage `json:"device_public_key"`
}

func (h *Handler) GetInstanceSetupStatus(w http.ResponseWriter, _ *http.Request) {
	status, err := services.CurrentInstanceSetupStatus()
	if err != nil {
		response.InternalError(w, "Failed to inspect instance setup")
		return
	}

	payload := map[string]interface{}{"state": status.State}
	if status.TokenExpiresAt != nil {
		payload["token_expires_at"] = status.TokenExpiresAt.UTC().Format(time.RFC3339)
	}
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, http.StatusOK, payload)
}

type VerifyInstanceSetupTokenRequest struct {
	Token string `json:"token"`
}

// VerifyInstanceSetupToken lets the setup screen reject a wrong or expired
// token before it asks for account details. It never consumes the token.
func (h *Handler) VerifyInstanceSetupToken(w http.ResponseWriter, r *http.Request) {
	var req VerifyInstanceSetupTokenRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	token := strings.TrimSpace(req.Token)
	if token == "" {
		response.ValidationError(w, "Token is required", nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	err := services.VerifyInstanceSetupToken(h.db, token, time.Now())
	if errors.Is(err, services.ErrInstanceAlreadyInitialized) {
		response.Error(w, http.StatusConflict, "already_initialized", "This WalnutCMS instance is already initialized")
		return
	}
	if errors.Is(err, services.ErrInvalidSetupToken) {
		response.Error(w, http.StatusUnauthorized, "invalid_or_expired_setup_token", "The setup token is invalid or expired")
		return
	}
	if err != nil {
		response.InternalError(w, "Failed to verify the setup token")
		return
	}
	response.JSON(w, http.StatusOK, map[string]interface{}{"valid": true})
}

func (h *Handler) ClaimInstanceSetup(w http.ResponseWriter, r *http.Request) {
	var req ClaimInstanceSetupRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	req.Name = strings.TrimSpace(req.Name)
	if req.Token == "" || req.Email == "" || req.Password == "" {
		response.ValidationError(w, "Token, email, and password are required", nil)
		return
	}
	normalizedEmail, err := email.Normalize(req.Email)
	if err != nil {
		response.ValidationError(w, email.NormalizeErrorMessage(err), map[string]interface{}{
			"email": email.NormalizeErrorMessage(err),
		})
		return
	}
	req.Email = normalizedEmail
	if err := passwords.Validate(req.Password); err != nil {
		writeWeakPassword(w, err)
		return
	}
	if req.Name == "" {
		req.Name = "Administrator"
	}

	_, storedPublicKey, thumbprint, err := deviceproof.ParsePublicJWK(req.DevicePublicKey)
	if err != nil {
		response.ValidationError(w, "A valid P-256 device public key is required", nil)
		return
	}
	deviceName := strings.TrimSpace(req.DeviceName)
	if deviceName == "" {
		deviceName = r.UserAgent()
	}

	user := &models.User{Email: req.Email, Name: req.Name}
	if err := user.SetPassword(req.Password); err != nil {
		if writeWeakPassword(w, err) {
			return
		}
		response.InternalError(w, "Failed to process password")
		return
	}

	var session *models.UserSession
	var authToken string
	err = services.ClaimInstanceSetupToken(h.db, req.Token, user, func(tx *gorm.DB, claimed *models.User) error {
		var sessionErr error
		session, sessionErr = services.CreateUserSessionWithDB(
			tx,
			claimed.ID,
			storedPublicKey,
			thumbprint,
			deviceName,
			clientip.FromRequest(r),
		)
		if sessionErr != nil {
			return sessionErr
		}
		authToken, sessionErr = middleware.GenerateToken(claimed, session)
		return sessionErr
	})
	if errors.Is(err, services.ErrInstanceAlreadyInitialized) {
		response.Error(w, http.StatusConflict, "already_initialized", "This WalnutCMS instance is already initialized")
		return
	}
	if errors.Is(err, services.ErrInvalidSetupToken) {
		response.Error(w, http.StatusUnauthorized, "invalid_or_expired_setup_token", "The setup token is invalid or expired")
		return
	}
	if err != nil {
		response.InternalError(w, "Failed to initialize WalnutCMS")
		return
	}

	setAuthCookie(w, authToken, session.ExpiresAt)
	_ = h.db.Model(user).Update("last_login_at", time.Now()).Error
	services.NewAuditService().LogUserLogin(user.ID, clientip.FromRequest(r), r.UserAgent())
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, http.StatusCreated, map[string]interface{}{
		"user":    toUserResponse(*user),
		"session": toUserSessionAuthResponse(session),
	})
}
