package middleware

import (
	"log/slog"
	"net/http"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/services"
)

// RequireTwoFactorEnrollment blocks the admin API for accounts that the
// two_factor_requirement setting covers until they enroll an authenticator.
// Enrollment itself lives under /api/auth, outside this gate. Accounts the
// setting does not cover pay no extra query, and enrolled accounts are cached
// briefly so polling and parallel requests do not each query.
func RequireTwoFactorEnrollment(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := GetUser(r.Context())
		if user == nil {
			response.Unauthorized(w, "Authentication required")
			return
		}

		required, err := services.TwoFactorEnrollmentRequired(user.ID, user.Role)
		if err != nil {
			slog.Error("Two-factor enrollment check failed", "error", err)
			response.Error(w, http.StatusServiceUnavailable, "two_factor_status_unavailable", "Two-factor status is temporarily unavailable")
			return
		}
		if required {
			response.Error(w, http.StatusForbidden, "two_factor_setup_required", "Set up two-factor authentication to continue")
			return
		}

		next.ServeHTTP(w, r)
	})
}
