package admin

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/deviceproof"
	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	apiresponse "github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/security/clientip"
	"github.com/walnut-cms/walnutcms/internal/security/email"
	"github.com/walnut-cms/walnutcms/internal/security/passwords"
	"github.com/walnut-cms/walnutcms/internal/services"
)

type LoginRequest struct {
	Email           string          `json:"email"`
	Password        string          `json:"password"`
	DeviceName      string          `json:"device_name"`
	DevicePublicKey json.RawMessage `json:"device_public_key"`
	ResponseMode    string          `json:"response_mode,omitempty"`
}

type UserSessionAuthResponse struct {
	ID            string    `json:"id"`
	KeyThumbprint string    `json:"key_thumbprint"`
	ExpiresAt     time.Time `json:"expires_at"`
}

type UserResponse struct {
	PasswordChange     *services.PasswordChangeStatus `json:"password_change,omitempty"`
	ID                 string                         `json:"id"`
	Email              string                         `json:"email"`
	Name               string                         `json:"name"`
	Role               string                         `json:"role"`
	IsVerified         bool                           `json:"is_verified"`
	IsApproved         bool                           `json:"is_approved"`
	IsActive           bool                           `json:"is_active"`
	MustChangePassword bool                           `json:"must_change_password"`
	TwoFactorEnabled   bool                           `json:"two_factor_enabled"`
	// TwoFactorRequired is true when the two_factor_requirement setting
	// covers this account's role.
	TwoFactorRequired bool     `json:"two_factor_required"`
	Permissions       []string `json:"permissions"`
	// UILocale is the dashboard language this user picked.
	UILocale string `json:"ui_locale"`
	// AvatarURL and Bio are what a byline shows beside the name.
	AvatarURL string `json:"avatar_url"`
	Bio       string `json:"bio"`
}

type RegisterRequest struct {
	Email           string          `json:"email"`
	Password        string          `json:"password"`
	Name            string          `json:"name"`
	DeviceName      string          `json:"device_name"`
	DevicePublicKey json.RawMessage `json:"device_public_key"`
}

type ForgotPasswordRequest struct {
	Email string `json:"email"`
}

type ResetPasswordRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

type VerifyEmailRequest struct {
	Token string `json:"token"`
}

type ResendVerificationRequest struct {
	Email string `json:"email"`
}

type ChangePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type ReauthenticateRequest struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

type VerifyTwoFactorLoginRequest struct {
	ChallengeToken string `json:"challenge_token"`
	Code           string `json:"code"`
}

type SessionResponse struct {
	ID         string     `json:"id"`
	DeviceName string     `json:"device_name"`
	IPAddress  string     `json:"ip_address,omitempty"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	CreatedAt  time.Time  `json:"created_at"`
	IsCurrent  bool       `json:"is_current"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

const (
	// AuthCookieName mirrors middleware.AuthCookieName so the cookie name is
	// defined in exactly one place.
	AuthCookieName = middleware.AuthCookieName

	registrationAcceptedMessage = "If registration can be completed for this address, further instructions will be sent."
)

func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	var req LoginRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if req.Email == "" || req.Password == "" {
		apiresponse.Error(w, http.StatusBadRequest, "validation_error", "Email and password are required")
		return
	}

	normalizedEmail, err := email.Normalize(req.Email)
	if err != nil {
		compareDummyPassword(req.Password)
		logAuthenticationFailure(r, strings.TrimSpace(req.Email))
		apiresponse.Error(w, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password")
		return
	}

	var user models.User
	result := h.db.Where("email = ?", normalizedEmail).First(&user)
	if result.Error != nil {
		compareDummyPassword(req.Password)
		logAuthenticationFailure(r, normalizedEmail)
		apiresponse.Error(w, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password")
		return
	}

	if !user.CheckPassword(req.Password) {
		logAuthenticationFailure(r, normalizedEmail)
		apiresponse.Error(w, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password")
		return
	}

	switch denial := services.GetSettings().AccountAccessPolicy().Check(&user); denial {
	case services.AccountDisabled:
		apiresponse.Error(w, http.StatusUnauthorized, string(denial), "Your account has been disabled")
		return
	case services.AccountEmailNotVerified:
		apiresponse.Error(w, http.StatusUnauthorized, string(denial), "Please verify your email address")
		return
	case services.AccountPendingApproval:
		apiresponse.Error(w, http.StatusUnauthorized, string(denial), "Your account is pending approval")
		return
	}

	mode := strings.ToLower(strings.TrimSpace(req.ResponseMode))
	if mode == "" {
		mode = "cookie"
	}
	if mode != "cookie" && mode != "token" {
		apiresponse.ValidationError(w, "response_mode must be cookie or token", nil)
		return
	}

	_, storedPublicKey, thumbprint, err := deviceproof.ParsePublicJWK(req.DevicePublicKey)
	if err != nil {
		apiresponse.ValidationError(w, "A valid P-256 device public key is required", nil)
		return
	}

	twoFactorEnabled, err := services.IsTwoFactorEnabled(user.ID)
	if err != nil {
		apiresponse.InternalError(w, "Failed to check two-factor authentication")
		return
	}
	if twoFactorEnabled {
		challenge, err := services.CreateTwoFactorLoginChallenge(services.LoginChallengeInput{
			UserID:                 user.ID,
			CredentialsFingerprint: user.CredentialsFingerprint(),
			PublicKeyJWK:           storedPublicKey,
			PublicKeyThumbprint:    thumbprint,
			DeviceName:             req.DeviceName,
			IPAddress:              clientip.FromRequest(r),
			ResponseMode:           mode,
		})
		if err != nil {
			apiresponse.InternalError(w, "Failed to start two-factor authentication")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		apiresponse.JSON(w, http.StatusAccepted, map[string]interface{}{
			"requires_two_factor": true,
			"challenge_token":     challenge.Token,
			"expires_at":          challenge.ExpiresAt,
		})
		return
	}

	h.completeBrowserLogin(w, r, &user, req.DeviceName, req.DevicePublicKey, mode, nil)
}

func (h *Handler) VerifyTwoFactorLogin(w http.ResponseWriter, r *http.Request) {
	var req VerifyTwoFactorLoginRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.ChallengeToken) == "" ||
		strings.TrimSpace(req.Code) == "" {
		apiresponse.BadRequest(w, "Challenge token and authentication code are required")
		return
	}

	var user models.User
	accessPolicy := services.GetSettings().AccountAccessPolicy()
	var session *models.UserSession
	var token string
	errAccountUnavailable := errors.New("two-factor account is unavailable")
	challenge, secondFactor, err := services.CompleteTwoFactorLoginChallenge(
		req.ChallengeToken,
		req.Code,
		func(tx *gorm.DB, challenge *models.UserLoginChallenge, _ services.SecondFactorResult) error {
			if err := tx.First(&user, "id = ?", challenge.UserID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return errAccountUnavailable
				}
				return err
			}
			if accessPolicy.Check(&user) != services.AccountAccessAllowed {
				return errAccountUnavailable
			}

			var err error
			session, err = services.CreateUserSessionWithDB(
				tx,
				user.ID,
				challenge.PublicKeyJWK,
				challenge.PublicKeyThumbprint,
				challenge.DeviceName,
				challenge.IPAddress,
			)
			if err != nil {
				return err
			}
			token, err = middleware.GenerateToken(&user, session)
			return err
		},
	)
	if err != nil {
		if errors.Is(err, errAccountUnavailable) {
			apiresponse.Unauthorized(w, "Authentication required")
			return
		}
		writeTwoFactorError(w, err)
		return
	}
	if secondFactor.RecoveryCodeUsed {
		logTwoFactorEvent(r, user.ID, "two_factor_recovery_code_used", user.ID, map[string]interface{}{
			"context":                  "login",
			"recovery_codes_remaining": secondFactor.RecoveryCodesRemaining,
		})
	}
	h.writeBrowserLogin(
		w,
		r,
		&user,
		session,
		token,
		challenge.ResponseMode,
		&secondFactor,
	)
}

func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	settings := services.GetSettings()
	if !settings.IsRegistrationEnabled() {
		apiresponse.Error(w, http.StatusForbidden, "registration_disabled", "Registration is currently disabled")
		return
	}

	var req RegisterRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if req.Email == "" || req.Password == "" {
		apiresponse.Error(w, http.StatusBadRequest, "validation_error", "Email and password are required")
		return
	}

	normalizedEmail, err := email.Normalize(req.Email)
	if err != nil {
		apiresponse.ValidationError(w, email.NormalizeErrorMessage(err), map[string]interface{}{
			"email": email.NormalizeErrorMessage(err),
		})
		return
	}
	if err := passwords.Validate(req.Password); err != nil {
		writeWeakPassword(w, err)
		return
	}
	if _, _, _, err := deviceproof.ParsePublicJWK(req.DevicePublicKey); err != nil {
		apiresponse.ValidationError(w, "A valid P-256 device public key is required", nil)
		return
	}

	emailService := emailServiceFactory()

	user := &models.User{
		Email:      normalizedEmail,
		Name:       req.Name,
		Role:       settings.GetDefaultUserRole(),
		IsVerified: false,
		IsApproved: !settings.RequireAdminApproval(),
		IsActive:   true,
	}

	if err := user.SetPassword(req.Password); err != nil {
		if writeWeakPassword(w, err) {
			return
		}
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to process password")
		return
	}

	err = services.CreateRegisteredUser(user, !settings.RequireEmailVerification() || emailService.IsConfigured())
	if errors.Is(err, services.ErrEmailExists) {
		if settings.RequireEmailVerification() && emailService.IsConfigured() {
			if resendErr := services.ResendEmailVerification(normalizedEmail); resendErr != nil {
				slog.Error("Failed to queue verification email for registration retry", "error", resendErr)
			}
		}
		writeRegistrationAccepted(w)
		return
	}
	if errors.Is(err, services.ErrRegistrationEmailRequired) {
		apiresponse.Error(w, http.StatusServiceUnavailable, "plugin_unavailable", "The global email plugin must be enabled and configured before email verification can be used")
		return
	}
	if errors.Is(err, services.ErrAdminBootstrapRequired) {
		apiresponse.Error(w, http.StatusForbidden, "setup_required", "Initialize this WalnutCMS instance at /setup before enabling public registration")
		return
	}
	if err != nil {
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to create account")
		return
	}

	if settings.RequireEmailVerification() {
		if err := services.QueueEmailVerification(user.ID); err != nil {
			apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to create verification token")
			return
		}
	}

	writeRegistrationAccepted(w)
}

func (h *Handler) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req ForgotPasswordRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	emailService := emailServiceFactory()
	if !emailService.IsConfigured() {
		apiresponse.Error(w, http.StatusServiceUnavailable, "plugin_unavailable", "The global email plugin is unavailable")
		return
	}

	writeForgotPasswordAccepted := func() {
		apiresponse.JSON(w, http.StatusOK, map[string]string{"message": "If an account with this email exists, you will receive a password reset link"})
	}

	if normalizedEmail, err := email.Normalize(req.Email); err == nil {
		if err := services.RequestPasswordReset(normalizedEmail); err != nil {
			slog.Error("Failed to queue password reset email", "error", err)
		}
	}

	writeForgotPasswordAccepted()
}

// ResendVerificationEmail queues a fresh verification link for an unverified
// account. The response is identical for every address.
func (h *Handler) ResendVerificationEmail(w http.ResponseWriter, r *http.Request) {
	var req ResendVerificationRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if !emailServiceFactory().IsConfigured() {
		apiresponse.Error(w, http.StatusServiceUnavailable, "plugin_unavailable", "The global email plugin is unavailable")
		return
	}

	if normalizedEmail, err := email.Normalize(req.Email); err == nil {
		if err := services.ResendEmailVerification(normalizedEmail); err != nil {
			slog.Error("Failed to queue verification email", "error", err)
		}
	}

	apiresponse.JSON(w, http.StatusOK, map[string]string{"message": "If this account still needs verification, a new link will be sent"})
}

func (h *Handler) ResetPassword(w http.ResponseWriter, r *http.Request) {
	var req ResetPasswordRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if req.Token == "" || req.Password == "" {
		apiresponse.Error(w, http.StatusBadRequest, "validation_error", "Token and password are required")
		return
	}

	if err := passwords.Validate(req.Password); err != nil {
		writeWeakPassword(w, err)
		return
	}

	if _, err := services.ResetPasswordWithToken(req.Token, req.Password); errors.Is(err, services.ErrInvalidPasswordResetToken) {
		apiresponse.Error(w, http.StatusBadRequest, "invalid_token", "Invalid or expired token")
		return
	} else if err != nil {
		if writeWeakPassword(w, err) {
			return
		}
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to update password")
		return
	}

	apiresponse.JSON(w, http.StatusOK, map[string]string{"message": "Password updated successfully"})
}

func (h *Handler) VerifyEmail(w http.ResponseWriter, r *http.Request) {
	var req VerifyEmailRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Token) == "" {
		apiresponse.Error(w, http.StatusBadRequest, "invalid_request", "Invalid request body")
		return
	}
	// Email ownership is not password/MFA authentication. All new sessions must
	// go through the normal sign-in flow, including its account and MFA checks.
	err := services.ConsumeEmailVerificationToken(req.Token)
	if errors.Is(err, services.ErrInvalidEmailVerificationToken) {
		apiresponse.Error(w, http.StatusBadRequest, "invalid_token", "Invalid or expired token")
		return
	} else if err != nil {
		apiresponse.InternalError(w, "Failed to verify email address")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	apiresponse.JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Email verified successfully. Sign in to continue.",
	})
}

func (h *Handler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		apiresponse.Unauthorized(w, "Not authenticated")
		return
	}

	var req ChangePasswordRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if req.CurrentPassword == "" || req.NewPassword == "" {
		apiresponse.Error(w, http.StatusBadRequest, "validation_error", "Current and new password are required")
		return
	}

	if err := passwords.Validate(req.NewPassword); err != nil {
		writeWeakPassword(w, err)
		return
	}

	dbUser, status, err := services.StartPasswordChange(user.ID, user.SessionID, req.CurrentPassword, req.NewPassword)
	if err != nil {
		writePasswordChangeError(w, err)
		return
	}
	if status.Pending {
		apiresponse.JSON(w, http.StatusAccepted, map[string]interface{}{"requires_two_factor": true, "expires_at": status.ExpiresAt})
		return
	}
	completePasswordChangeResponse(w, r, dbUser)
}

func (h *Handler) PasswordChangeStatus(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	apiresponse.JSON(w, http.StatusOK, services.PendingPasswordChangeStatus(user.Session, time.Now()))
}

func (h *Handler) ConfirmPasswordChange(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	var req struct {
		Code string `json:"code"`
	}
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	dbUser, err := services.ConfirmPasswordChange(user.ID, user.SessionID, req.Code)
	if err != nil {
		writePasswordChangeError(w, err)
		return
	}
	completePasswordChangeResponse(w, r, dbUser)
}

func writePasswordChangeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, services.ErrCurrentPasswordInvalid):
		apiresponse.Error(w, http.StatusBadRequest, "invalid_password", err.Error())
	case errors.Is(err, services.ErrPasswordChangePending):
		apiresponse.Error(w, http.StatusForbidden, "password_change_pending", err.Error())
	case errors.Is(err, services.ErrPasswordChangeExpired):
		apiresponse.Error(w, http.StatusGone, "password_change_expired", err.Error())
	case errors.Is(err, services.ErrPasswordChangeStale):
		apiresponse.Error(w, http.StatusConflict, "password_change_stale", err.Error())
	case errors.Is(err, services.ErrInvalidDeviceSession):
		apiresponse.Unauthorized(w, "Device session is no longer valid")
	default:
		if !writeWeakPassword(w, err) {
			writeTwoFactorError(w, err)
		}
	}
}

func completePasswordChangeResponse(w http.ResponseWriter, r *http.Request, dbUser *models.User) {
	user := middleware.GetUser(r.Context())
	token, err := middleware.GenerateToken(dbUser, user.Session)
	if err != nil {
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to refresh session")
		return
	}
	setAuthCookie(w, token, user.Session.ExpiresAt)
	_ = services.NewAuditService().Log(
		user.ID,
		"password_change",
		"user_session",
		user.SessionID,
		"",
		nil,
		map[string]interface{}{"session_id": user.SessionID},
		clientip.FromRequest(r),
		r.UserAgent(),
	)

	apiresponse.JSON(w, http.StatusOK, map[string]string{"message": "Password changed successfully"})
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	if user := middleware.GetUser(r.Context()); user != nil {
		_ = services.RevokeUserSession(user.SessionID, user.ID)
		_ = services.NewAuditService().Log(
			user.ID,
			models.AuditActionLogout,
			"user_session",
			user.SessionID,
			"",
			nil,
			nil,
			clientip.FromRequest(r),
			r.UserAgent(),
		)
	}
	clearSessionCookies(w)

	apiresponse.JSON(w, http.StatusOK, map[string]string{"message": "Logged out successfully"})
}

func (h *Handler) Reauthenticate(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		apiresponse.Unauthorized(w, "Authentication required")
		return
	}

	var req ReauthenticateRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	method := "password"
	var secondFactor services.SecondFactorResult
	twoFactorEnabled, err := services.IsTwoFactorEnabled(user.ID)
	if err != nil {
		apiresponse.InternalError(w, "Failed to confirm session")
		return
	}
	if twoFactorEnabled {
		method = "two_factor"
		if strings.TrimSpace(req.Code) == "" {
			apiresponse.BadRequest(w, "Authentication code is required")
			return
		}
		secondFactor, err = services.VerifySecondFactor(user.ID, req.Code)
		if err != nil {
			writeTwoFactorError(w, err)
			return
		}
	} else {
		if req.Password == "" {
			apiresponse.BadRequest(w, "Password is required")
			return
		}
		var dbUser models.User
		if err := h.db.First(&dbUser, "id = ?", user.ID).Error; err != nil {
			apiresponse.Unauthorized(w, "Authentication required")
			return
		}
		if !dbUser.CheckPassword(req.Password) {
			apiresponse.Error(w, http.StatusUnauthorized, "invalid_password", "Password is incorrect")
			return
		}
	}
	if err := services.ReauthenticateUserSession(user.SessionID, user.ID); err != nil {
		apiresponse.InternalError(w, "Failed to confirm session")
		return
	}
	if secondFactor.RecoveryCodeUsed {
		logTwoFactorEvent(r, user.ID, "two_factor_recovery_code_used", user.ID, map[string]interface{}{
			"context":                  "reauthentication",
			"recovery_codes_remaining": secondFactor.RecoveryCodesRemaining,
		})
	}
	_ = services.NewAuditService().Log(
		user.ID,
		"reauthenticate",
		"user_session",
		user.SessionID,
		"",
		nil,
		map[string]interface{}{
			"valid_for_seconds": int(services.RecentReauthenticationTTL.Seconds()),
			"method":            method,
		},
		clientip.FromRequest(r),
		r.UserAgent(),
	)

	apiresponse.JSON(w, http.StatusOK, map[string]interface{}{
		"message":                  "Session confirmed",
		"valid_for_seconds":        int(services.RecentReauthenticationTTL.Seconds()),
		"reauthenticated_at":       time.Now(),
		"method":                   method,
		"recovery_code_used":       secondFactor.RecoveryCodeUsed,
		"recovery_codes_remaining": secondFactor.RecoveryCodesRemaining,
	})
}

func (h *Handler) ListSessions(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		apiresponse.Unauthorized(w, "Authentication required")
		return
	}
	sessions, err := services.ListUserSessions(user.ID)
	if err != nil {
		apiresponse.InternalError(w, "Failed to load sessions")
		return
	}
	result := make([]SessionResponse, 0, len(sessions))
	for _, session := range sessions {
		result = append(result, SessionResponse{
			ID:         session.ID,
			DeviceName: session.DeviceName,
			IPAddress:  session.IPAddress,
			LastSeenAt: session.LastSeenAt,
			ExpiresAt:  session.ExpiresAt,
			CreatedAt:  session.CreatedAt,
			IsCurrent:  session.ID == user.SessionID,
			RevokedAt:  session.RevokedAt,
		})
	}
	apiresponse.JSON(w, http.StatusOK, result)
}

func (h *Handler) RevokeSession(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		apiresponse.Unauthorized(w, "Authentication required")
		return
	}
	sessionID := chi.URLParam(r, "sessionId")
	if err := services.RevokeUserSession(sessionID, user.ID); err != nil {
		if errors.Is(err, services.ErrSessionNotFound) {
			apiresponse.NotFound(w, "Session")
			return
		}
		apiresponse.InternalError(w, "Failed to revoke session")
		return
	}
	if sessionID == user.SessionID {
		clearSessionCookies(w)
	}
	_ = services.NewAuditService().Log(
		user.ID,
		"revoke",
		"user_session",
		sessionID,
		"",
		nil,
		map[string]interface{}{"revoked_by_session_id": user.SessionID},
		clientip.FromRequest(r),
		r.UserAgent(),
	)
	apiresponse.NoContent(w)
}

func (h *Handler) GetMe(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		apiresponse.Unauthorized(w, "Not authenticated")
		return
	}

	var dbUser models.User
	if err := h.db.First(&dbUser, "id = ?", user.ID).Error; err != nil {
		apiresponse.NotFound(w, "User")
		return
	}

	response := toUserResponse(dbUser)
	status := services.PendingPasswordChangeStatus(user.Session, time.Now())
	response.PasswordChange = &status
	w.Header().Set("Cache-Control", "no-store")

	apiresponse.JSON(w, http.StatusOK, response)
}

// setAuthCookie stores the session token in a cookie that expires with the
// device session it belongs to.
func setAuthCookie(w http.ResponseWriter, token string, expiresAt time.Time) {
	cfg := services.GetConfig()
	isProduction := cfg != nil && cfg.IsProduction()
	maxAge := int(time.Until(expiresAt).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     AuthCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   isProduction,
		SameSite: http.SameSiteStrictMode,
	})
}

func clearSessionCookies(w http.ResponseWriter) {
	cfg := services.GetConfig()
	isProduction := cfg != nil && cfg.IsProduction()
	http.SetCookie(w, &http.Cookie{
		Name:     AuthCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isProduction,
		SameSite: http.SameSiteStrictMode,
		Expires:  time.Unix(0, 0),
	})
}

func (h *Handler) createBrowserSession(
	r *http.Request,
	user *models.User,
	deviceName string,
	rawPublicKey json.RawMessage,
) (*models.UserSession, string, error) {
	_, storedPublicKey, thumbprint, err := deviceproof.ParsePublicJWK(rawPublicKey)
	if err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(deviceName) == "" {
		deviceName = r.UserAgent()
	}
	session, err := services.CreateUserSessionWithDB(h.db,
		user.ID,
		storedPublicKey,
		thumbprint,
		deviceName,
		clientip.FromRequest(r),
	)
	if err != nil {
		return nil, "", err
	}
	token, err := middleware.GenerateToken(user, session)
	if err != nil {
		_ = services.RevokeUserSession(session.ID, user.ID)
		return nil, "", err
	}
	return session, token, nil
}

func (h *Handler) completeBrowserLogin(
	w http.ResponseWriter,
	r *http.Request,
	user *models.User,
	deviceName string,
	rawPublicKey json.RawMessage,
	mode string,
	secondFactor *services.SecondFactorResult,
) {
	session, token, err := h.createBrowserSession(r, user, deviceName, rawPublicKey)
	if err != nil {
		if errors.Is(err, deviceproof.ErrInvalidPublicKey) {
			apiresponse.ValidationError(w, "A valid P-256 device public key is required", nil)
			return
		}
		apiresponse.InternalError(w, "Failed to create device session")
		return
	}
	h.writeBrowserLogin(w, r, user, session, token, mode, secondFactor)
}

func (h *Handler) writeBrowserLogin(
	w http.ResponseWriter,
	r *http.Request,
	user *models.User,
	session *models.UserSession,
	token,
	mode string,
	secondFactor *services.SecondFactorResult,
) {
	if mode == "cookie" {
		setAuthCookie(w, token, session.ExpiresAt)
	}

	now := time.Now()
	_ = h.db.Model(user).Update("last_login_at", now).Error
	services.NewAuditService().LogUserLogin(user.ID, clientip.FromRequest(r), r.UserAgent())

	loginResponse := map[string]interface{}{
		"user":    toUserResponse(*user),
		"session": toUserSessionAuthResponse(session),
	}
	if mode == "token" {
		loginResponse["token"] = token
	}
	if secondFactor != nil {
		loginResponse["recovery_code_used"] = secondFactor.RecoveryCodeUsed
		loginResponse["recovery_codes_remaining"] = secondFactor.RecoveryCodesRemaining
	}
	w.Header().Set("Cache-Control", "no-store")
	apiresponse.JSON(w, http.StatusOK, loginResponse)
}

func writeTwoFactorError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, services.ErrTwoFactorLocked):
		w.Header().Set("Retry-After", strconv.Itoa(int(services.TwoFactorLockDuration.Seconds())))
		apiresponse.Error(w, http.StatusTooManyRequests, "two_factor_locked", "Too many invalid codes. Try again in five minutes.")
	case errors.Is(err, services.ErrInvalidLoginChallenge),
		errors.Is(err, services.ErrLoginChallengeCredentials):
		apiresponse.Error(w, http.StatusUnauthorized, "two_factor_challenge_expired", "Your sign-in challenge has expired. Sign in again.")
	case errors.Is(err, services.ErrInvalidEnrollment):
		apiresponse.Error(w, http.StatusBadRequest, "two_factor_enrollment_expired", "Your authenticator setup has expired. Start again.")
	case errors.Is(err, services.ErrTwoFactorNotEnabled):
		apiresponse.Error(w, http.StatusConflict, "two_factor_not_enabled", "Two-factor authentication is not enabled")
	case errors.Is(err, services.ErrInvalidTwoFactorCode):
		apiresponse.Error(w, http.StatusUnauthorized, "invalid_two_factor_code", "The authentication code is invalid")
	default:
		apiresponse.InternalError(w, "Failed to verify authentication code")
	}
}

func toUserSessionAuthResponse(session *models.UserSession) UserSessionAuthResponse {
	return UserSessionAuthResponse{
		ID:            session.ID,
		KeyThumbprint: session.PublicKeyThumbprint,
		ExpiresAt:     session.ExpiresAt,
	}
}

func logAuthenticationFailure(r *http.Request, email string) {
	_ = services.NewAuditService().Log(
		"",
		"login_failed",
		"user",
		"",
		"",
		nil,
		map[string]interface{}{"email": email},
		clientip.FromRequest(r),
		r.UserAgent(),
	)
}

func compareDummyPassword(password string) {
	_, _ = passwords.Verify(passwords.DummyHash, password)
}

func writeWeakPassword(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	if !errors.Is(err, passwords.ErrTooShort) &&
		!errors.Is(err, passwords.ErrTooLong) &&
		!errors.Is(err, passwords.ErrInvalidUTF8) &&
		!errors.Is(err, passwords.ErrCommonPassword) {
		return false
	}
	msg := passwords.ValidationMessage(err)
	apiresponse.ErrorWithDetails(w, http.StatusBadRequest, "weak_password", msg, map[string]interface{}{
		"password": msg,
	})
	return true
}

func writeRegistrationAccepted(w http.ResponseWriter) {
	apiresponse.JSON(w, http.StatusAccepted, map[string]string{
		"message": registrationAcceptedMessage,
	})
}

func toUserResponse(user models.User) UserResponse {
	twoFactorEnabled, _ := services.IsTwoFactorEnabled(user.ID)
	twoFactorRequired := services.GetSettings().TwoFactorRequiredForRole(user.Role)
	return UserResponse{
		ID:                 user.ID,
		Email:              user.Email,
		Name:               user.Name,
		Role:               user.Role,
		IsVerified:         user.IsVerified,
		IsApproved:         user.IsApproved,
		IsActive:           user.IsActive,
		MustChangePassword: user.MustChangePassword,
		TwoFactorEnabled:   twoFactorEnabled,
		TwoFactorRequired:  twoFactorRequired,
		Permissions:        middleware.PermissionsForRole(user.Role),
		UILocale:           user.UILocale,
		AvatarURL:          user.AvatarURL,
		Bio:                user.Bio,
	}
}
