package admin

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/security/clientip"
	"github.com/walnut-cms/walnutcms/internal/services"
)

type confirmTOTPRequest struct {
	EnrollmentToken string `json:"enrollment_token"`
	Code            string `json:"code"`
}

func (h *Handler) GetTwoFactorStatus(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		response.Unauthorized(w, "Authentication required")
		return
	}
	status, err := services.GetTwoFactorStatus(user.ID)
	if err != nil {
		response.InternalError(w, "Failed to load two-factor authentication status")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, http.StatusOK, status)
}

func (h *Handler) BeginTOTPEnrollment(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		response.Unauthorized(w, "Authentication required")
		return
	}
	if user.MustChangePassword {
		response.Error(w, http.StatusForbidden, "password_change_required", "Change your password before enabling two-factor authentication")
		return
	}

	enrollment, err := services.BeginTOTPEnrollment(
		user.ID,
		services.GetSettings().GetSiteName(),
		user.Email,
	)
	if err != nil {
		response.InternalError(w, "Failed to start authenticator setup")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, http.StatusOK, enrollment)
}

func (h *Handler) ConfirmTOTPEnrollment(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		response.Unauthorized(w, "Authentication required")
		return
	}
	var req confirmTOTPRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.EnrollmentToken) == "" ||
		strings.TrimSpace(req.Code) == "" {
		response.BadRequest(w, "Enrollment token and authentication code are required")
		return
	}

	codes, replaced, err := services.ConfirmTOTPEnrollment(
		user.ID,
		req.EnrollmentToken,
		req.Code,
		user.SessionID,
	)
	if err != nil {
		writeTwoFactorError(w, err)
		return
	}
	action := "two_factor_enabled"
	if replaced {
		action = "two_factor_replaced"
	}
	logTwoFactorEvent(r, user.ID, action, user.ID, map[string]interface{}{
		"other_sessions_revoked": true,
		"recovery_code_count":    len(codes),
	})
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, http.StatusOK, map[string]interface{}{
		"enabled":        true,
		"replaced":       replaced,
		"recovery_codes": codes,
	})
}

func (h *Handler) RegenerateTwoFactorRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		response.Unauthorized(w, "Authentication required")
		return
	}
	codes, err := services.RegenerateRecoveryCodes(user.ID)
	if err != nil {
		writeTwoFactorError(w, err)
		return
	}
	logTwoFactorEvent(r, user.ID, "two_factor_recovery_codes_regenerated", user.ID, map[string]interface{}{
		"recovery_code_count": len(codes),
	})
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, http.StatusOK, map[string]interface{}{"recovery_codes": codes})
}

func (h *Handler) DisableTwoFactor(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r.Context())
	if user == nil {
		response.Unauthorized(w, "Authentication required")
		return
	}
	if services.GetSettings().TwoFactorRequiredForRole(user.Role) {
		response.Error(w, http.StatusConflict, "two_factor_required", "Two-factor authentication is required for your account and cannot be disabled")
		return
	}
	if err := services.DisableTwoFactor(user.ID, user.SessionID); err != nil {
		writeTwoFactorError(w, err)
		return
	}
	logTwoFactorEvent(r, user.ID, "two_factor_disabled", user.ID, map[string]interface{}{
		"other_sessions_revoked": true,
	})
	response.NoContent(w)
}

func (h *Handler) AdminResetTwoFactor(w http.ResponseWriter, r *http.Request) {
	actor := middleware.GetUser(r.Context())
	if actor == nil {
		response.Unauthorized(w, "Authentication required")
		return
	}
	targetID := chi.URLParam(r, "id")
	if targetID == actor.ID {
		response.Error(w, http.StatusBadRequest, "self_two_factor_reset_forbidden", "Use Account Security to manage your own two-factor authentication")
		return
	}
	var target models.User
	if err := h.db.First(&target, "id = ?", targetID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(w, "User")
			return
		}
		response.InternalError(w, "Failed to load user")
		return
	}
	if err := services.AdminResetTwoFactor(targetID); err != nil {
		writeTwoFactorError(w, err)
		return
	}
	logTwoFactorEvent(r, actor.ID, "two_factor_admin_reset", targetID, map[string]interface{}{
		"all_sessions_revoked": true,
	})
	response.NoContent(w)
}

func logTwoFactorEvent(r *http.Request, actorID, action, targetID string, values map[string]interface{}) {
	_ = services.NewAuditService().Log(
		actorID,
		action,
		"user",
		targetID,
		"",
		nil,
		values,
		clientip.FromRequest(r),
		r.UserAgent(),
	)
}
