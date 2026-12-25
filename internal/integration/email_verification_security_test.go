package integration

import (
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
	"github.com/pquerna/otp/totp"
)

func TestEmailVerificationDoesNotAuthenticate(t *testing.T) {
	env, fixtures := setupSeed(t)
	_, token, err := services.CreateEmailVerificationToken(fixtures.UnverifiedUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	response := env.Request(t, http.MethodPost, "/api/auth/verify-email", map[string]string{"token": token}, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("verify email: %d %s", response.Code, response.Body.String())
	}
	if len(response.Result().Cookies()) != 0 {
		t.Fatal("verification issued an authentication cookie")
	}
	var payload map[string]interface{}
	testsupport.DecodeJSON(t, response, &payload)
	for _, key := range []string{"token", "session", "user"} {
		if _, exists := payload[key]; exists {
			t.Fatalf("verification returned authentication data: %s", key)
		}
	}
	assertNoVerificationSession(t, env, fixtures.UnverifiedUser.ID)
	if again := env.Request(t, http.MethodPost, "/api/auth/verify-email", map[string]string{"token": token}, nil); again.Code != http.StatusBadRequest {
		t.Fatalf("reused token accepted: %d", again.Code)
	}
}

func TestEmailVerificationCannotBypassMFAAfterManualVerification(t *testing.T) {
	env, fixtures := setupSeed(t)
	stored, token, err := services.CreateEmailVerificationToken(fixtures.UnverifiedUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	updated := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.UnverifiedUser.ID, map[string]bool{
		"is_verified": true, "is_approved": true,
	}, &fixtures.SuperAdmin)
	if updated.Code != http.StatusOK {
		t.Fatalf("manual verification: %d %s", updated.Code, updated.Body.String())
	}
	var consumed models.EmailVerificationToken
	if err := env.DB.First(&consumed, "id = ?", stored.ID).Error; err != nil || consumed.UsedAt == nil {
		t.Fatalf("manual verification did not invalidate outstanding link: %v", err)
	}
	enrollVerificationTestMFA(t, fixtures.UnverifiedUser)
	// Simulate a legacy outstanding token to test the consumer's state check,
	// independently of the proactive invalidation above.
	if err := env.DB.Model(stored).Update("used_at", nil).Error; err != nil {
		t.Fatal(err)
	}
	response := env.Request(t, http.MethodPost, "/api/auth/verify-email", map[string]string{"token": token}, nil)
	if response.Code != http.StatusBadRequest || len(response.Result().Cookies()) != 0 {
		t.Fatalf("stale verification authenticated MFA account: %d %s", response.Code, response.Body.String())
	}
	assertNoVerificationSession(t, env, fixtures.UnverifiedUser.ID)
	login := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email": fixtures.UnverifiedUser.Email, "password": "correct-horse-battery",
	}, nil)
	if login.Code != http.StatusAccepted {
		t.Fatalf("normal login did not require MFA: %d %s", login.Code, login.Body.String())
	}
}

func TestOptionalEmailVerificationStillRequiresMFALogin(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "require_email_verification", false)
	stored, oldToken, err := services.CreateEmailVerificationToken(fixtures.UnverifiedUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	enrollVerificationTestMFA(t, fixtures.UnverifiedUser)
	var consumed models.EmailVerificationToken
	if err := env.DB.First(&consumed, "id = ?", stored.ID).Error; err != nil || consumed.UsedAt == nil {
		t.Fatalf("MFA enrollment did not invalidate link: %v", err)
	}
	if err := services.ConsumeEmailVerificationToken(oldToken); !errors.Is(err, services.ErrInvalidEmailVerificationToken) {
		t.Fatalf("old token remains usable after MFA enrollment: %v", err)
	}
	_, token, err := services.CreateEmailVerificationToken(fixtures.UnverifiedUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	response := env.Request(t, http.MethodPost, "/api/auth/verify-email", map[string]string{"token": token}, nil)
	if response.Code != http.StatusOK || len(response.Result().Cookies()) != 0 {
		t.Fatalf("verification should succeed without authentication: %d %s", response.Code, response.Body.String())
	}
	assertNoVerificationSession(t, env, fixtures.UnverifiedUser.ID)
	login := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email": fixtures.UnverifiedUser.Email, "password": "correct-horse-battery",
	}, nil)
	if login.Code != http.StatusAccepted {
		t.Fatalf("login did not require MFA: %d %s", login.Code, login.Body.String())
	}
}

func TestEmailVerificationRejectsExpiredAndDisabledAccounts(t *testing.T) {
	for _, scenario := range []string{"expired", "disabled"} {
		t.Run(scenario, func(t *testing.T) {
			env, fixtures := setupSeed(t)
			stored, token, err := services.CreateEmailVerificationToken(fixtures.UnverifiedUser.ID)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "expired" {
				err = env.DB.Model(stored).Update("expires_at", time.Now().Add(-time.Minute)).Error
			} else {
				err = env.DB.Model(&fixtures.UnverifiedUser).Update("is_active", false).Error
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := services.ConsumeEmailVerificationToken(token); !errors.Is(err, services.ErrInvalidEmailVerificationToken) {
				t.Fatalf("invalid verification accepted: %v", err)
			}
		})
	}
}

func TestEmailVerificationTokenIsSingleUseUnderConcurrency(t *testing.T) {
	_, fixtures := setupSeed(t)
	_, token, err := services.CreateEmailVerificationToken(fixtures.UnverifiedUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	var requests sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		requests.Go(func() { results <- services.ConsumeEmailVerificationToken(token) })
	}
	requests.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, services.ErrInvalidEmailVerificationToken) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("expected one successful verification, got %d", successes)
	}
}

func enrollVerificationTestMFA(t *testing.T, user models.User) {
	t.Helper()
	enrollment, err := services.BeginTOTPEnrollment(user.ID, "WalnutCMS Test", user.Email)
	if err != nil {
		t.Fatal(err)
	}
	code, err := totp.GenerateCode(enrollment.ManualKey, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := services.ConfirmTOTPEnrollment(user.ID, enrollment.EnrollmentToken, code, ""); err != nil {
		t.Fatal(err)
	}
}

func assertNoVerificationSession(t *testing.T, env *testsupport.TestEnv, userID string) {
	t.Helper()
	var count int64
	if err := env.DB.Model(&models.UserSession{}).Where("user_id = ?", userID).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("verification created %d authenticated sessions", count)
	}
}
