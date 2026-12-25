package integration

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	cmscrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
	"github.com/pquerna/otp/totp"
	"gorm.io/gorm"
)

const changedPassword = "a-fresh-password-for-verification"

func passwordChangeFixture(t *testing.T, mfa bool) (*testsupport.TestEnv, testsupport.Fixtures, []*http.Cookie, string, string) {
	t.Helper()
	env, fixtures := setupSeed(t)
	login := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{"email": fixtures.Admin.Email, "password": "correct-horse-battery"}, nil)
	requirePasswordStatus(t, login, http.StatusOK)
	var result struct {
		Session struct {
			ID string `json:"id"`
		} `json:"session"`
	}
	testsupport.DecodeJSON(t, login, &result)
	if err := env.DB.Model(&models.UserSession{}).Where("id = ?", result.Session.ID).Update("reauthenticated_at", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	secret := ""
	if mfa {
		key, err := totp.Generate(totp.GenerateOpts{Issuer: "Password change test", AccountName: fixtures.Admin.Email})
		if err != nil {
			t.Fatal(err)
		}
		secret = key.Secret()
		now := time.Now()
		if err := env.DB.Create(&models.UserTOTPCredential{UserID: fixtures.Admin.ID, Secret: secret, EnabledAt: &now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	return env, fixtures, login.Result().Cookies(), result.Session.ID, secret
}

func requirePasswordStatus(t *testing.T, response *httptest.ResponseRecorder, status int) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("expected %d, got %d: %s", status, response.Code, response.Body.String())
	}
}

func stagePassword(t *testing.T, env *testsupport.TestEnv, cookies []*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	response := requestWithCookie(t, env, http.MethodPost, "/api/auth/change-password", map[string]string{"current_password": "correct-horse-battery", "new_password": changedPassword}, cookies...)
	requirePasswordStatus(t, response, http.StatusAccepted)
	assertOpenAPIResponseSchema(t, "PasswordChangePendingSuccess", response.Body.Bytes())
	return response
}

func freshPasswordCode(t *testing.T, secret string) string {
	t.Helper()
	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func TestPendingPasswordRequiresFreshTOTPAndGatesOnlyInitiatingSession(t *testing.T) {
	env, fixtures, cookies, sessionID, secret := passwordChangeFixture(t, true)
	if err := env.DB.Model(&fixtures.Admin).Update("must_change_password", true).Error; err != nil {
		t.Fatal(err)
	}
	other, err := services.CreateUserSessionWithDB(env.DB, fixtures.Admin.ID, "{}", "other-device", "Other", "")
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	stage := stagePassword(t, env, cookies)
	var status struct {
		RequiresTwoFactor bool      `json:"requires_two_factor"`
		ExpiresAt         time.Time `json:"expires_at"`
	}
	testsupport.DecodeJSON(t, stage, &status)
	if !status.RequiresTwoFactor || status.ExpiresAt.Before(before.Add(30*time.Minute)) || status.ExpiresAt.After(time.Now().Add(30*time.Minute)) {
		t.Fatalf("invalid deadline: %+v", status)
	}
	var session models.UserSession
	env.DB.First(&session, "id = ?", sessionID)
	if services.IsRecentlyReauthenticated(&session, time.Now()) {
		t.Fatal("staging granted recent reauthentication")
	}
	if session.PendingPasswordHash == nil || strings.Contains(*session.PendingPasswordHash, changedPassword) {
		t.Fatal("pending hash missing or plaintext stored")
	}
	var user models.User
	env.DB.First(&user, "id = ?", fixtures.Admin.ID)
	if !user.CheckPassword("correct-horse-battery") || user.CheckPassword(changedPassword) || !user.MustChangePassword {
		t.Fatal("staging changed active credentials")
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/admin/sites"}, {http.MethodGet, "/api/auth/sessions"},
		{http.MethodPost, "/api/auth/reauthenticate"}, {http.MethodDelete, "/api/auth/two-factor"},
		{http.MethodPost, "/api/auth/change-password"},
	} {
		response := requestWithCookie(t, env, route.method, route.path, map[string]string{"password": "correct-horse-battery"}, cookies...)
		requirePasswordStatus(t, response, http.StatusForbidden)
		if !strings.Contains(response.Body.String(), "password_change_pending") {
			t.Fatal(response.Body.String())
		}
	}
	for _, path := range []string{"/api/auth/me", "/api/auth/change-password"} {
		response := requestWithCookie(t, env, http.MethodGet, path, nil, cookies...)
		requirePasswordStatus(t, response, http.StatusOK)
		if path == "/api/auth/change-password" {
			assertOpenAPIResponseSchema(t, "PasswordChangeStatusSuccess", response.Body.Bytes())
		}
		if !strings.Contains(response.Body.String(), `"pending":true`) || strings.Contains(response.Body.String(), "pending_password_hash") {
			t.Fatal(response.Body.String())
		}
	}
	if _, err := services.ValidateUserSession(other.ID, fixtures.Admin.ID); err != nil {
		t.Fatalf("other session blocked: %v", err)
	}
	// A different device can still use authenticated endpoints while this one
	// awaits verification, even for an account with a forced password change.
	requirePasswordStatus(t, env.Request(t, http.MethodGet, "/api/auth/sessions", nil, &fixtures.Admin), http.StatusOK)
	env.DB.First(&session, "id = ?", sessionID)
	if !session.PendingPasswordExpiresAt.Equal(status.ExpiresAt) {
		t.Fatal("retry extended expiry")
	}
	confirmed := requestWithCookie(t, env, http.MethodPost, "/api/auth/change-password/confirm", map[string]string{"code": freshPasswordCode(t, secret)}, cookies...)
	requirePasswordStatus(t, confirmed, http.StatusOK)
	user = models.User{}
	env.DB.First(&user, "id = ?", fixtures.Admin.ID)
	if user.CheckPassword("correct-horse-battery") || !user.CheckPassword(changedPassword) || user.MustChangePassword {
		t.Fatal("verified password was not applied")
	}
	session = models.UserSession{}
	env.DB.First(&session, "id = ?", sessionID)
	if session.PendingPasswordHash != nil || !services.IsRecentlyReauthenticated(&session, time.Now()) {
		t.Fatal("confirmation left invalid session state")
	}
	if _, err := services.ValidateUserSession(other.ID, fixtures.Admin.ID); err == nil {
		t.Fatal("other session survived password change")
	}
	requirePasswordStatus(t, requestWithCookie(t, env, http.MethodGet, "/api/admin/sites", nil, confirmed.Result().Cookies()...), http.StatusOK)
	requirePasswordStatus(t, requestWithCookie(t, env, http.MethodPost, "/api/auth/change-password/confirm", map[string]string{"code": freshPasswordCode(t, secret)}, confirmed.Result().Cookies()...), http.StatusGone)
}

func TestPendingPasswordRejectsRecoveryReplayAndLockedCodes(t *testing.T) {
	env, fixtures, cookies, _, secret := passwordChangeFixture(t, true)
	stagePassword(t, env, cookies)
	recovery := models.UserRecoveryCode{UserID: fixtures.Admin.ID, CodeHash: cmscrypto.HashSHA256Hex("abcdefghijklmnop")}
	if err := env.DB.Create(&recovery).Error; err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"", "abcdef", "abcd-efgh-ijkl-mnop"} {
		requirePasswordStatus(t, requestWithCookie(t, env, http.MethodPost, "/api/auth/change-password/confirm", map[string]string{"code": code}, cookies...), http.StatusUnauthorized)
	}
	if err := env.DB.First(&recovery, "id = ?", recovery.ID).Error; err != nil {
		t.Fatal(err)
	}
	if recovery.UsedAt != nil {
		t.Fatal("recovery code consumed by TOTP-only flow")
	}
	step := time.Now().Unix() / 30
	env.DB.Model(&models.UserTOTPCredential{}).Where("user_id = ?", fixtures.Admin.ID).Update("last_used_step", step)
	requirePasswordStatus(t, requestWithCookie(t, env, http.MethodPost, "/api/auth/change-password/confirm", map[string]string{"code": freshPasswordCode(t, secret)}, cookies...), http.StatusUnauthorized)
	env.DB.Model(&models.UserTOTPCredential{}).Where("user_id = ?", fixtures.Admin.ID).Update("failed_attempts", services.TwoFactorMaxAttempts-1)
	requirePasswordStatus(t, requestWithCookie(t, env, http.MethodPost, "/api/auth/change-password/confirm", map[string]string{"code": "invalid"}, cookies...), http.StatusUnauthorized)
	requirePasswordStatus(t, requestWithCookie(t, env, http.MethodPost, "/api/auth/change-password/confirm", map[string]string{"code": freshPasswordCode(t, secret)}, cookies...), http.StatusTooManyRequests)
}

func TestPendingPasswordExpiryLogoutAndStaleState(t *testing.T) {
	for _, scenario := range []string{"expiry", "logout", "revocation", "credentials", "mfa"} {
		t.Run(scenario, func(t *testing.T) {
			env, fixtures, cookies, sessionID, secret := passwordChangeFixture(t, true)
			stagePassword(t, env, cookies)
			switch scenario {
			case "expiry":
				env.DB.Model(&models.UserSession{}).Where("id = ?", sessionID).Update("pending_password_expires_at", time.Now().Add(-time.Second))
				status := requestWithCookie(t, env, http.MethodGet, "/api/auth/change-password", nil, cookies...)
				requirePasswordStatus(t, status, http.StatusOK)
				if !strings.Contains(status.Body.String(), `"pending":false`) {
					t.Fatal("expiry depended on background cleanup")
				}
				requirePasswordStatus(t, requestWithCookie(t, env, http.MethodPost, "/api/auth/change-password/confirm", map[string]string{"code": freshPasswordCode(t, secret)}, cookies...), http.StatusGone)
				requirePasswordStatus(t, requestWithCookie(t, env, http.MethodGet, "/api/admin/sites", nil, cookies...), http.StatusOK)
			case "logout":
				requirePasswordStatus(t, requestWithCookie(t, env, http.MethodPost, "/api/auth/logout", nil, cookies...), http.StatusOK)
			case "revocation":
				if err := services.RevokeSessionsForUser(env.DB, fixtures.Admin.ID); err != nil {
					t.Fatal(err)
				}
			case "credentials":
				if err := fixtures.Admin.SetPassword("another-password-changed-elsewhere"); err != nil {
					t.Fatal(err)
				}
				if err := env.DB.Model(&fixtures.Admin).Update("password_hash", fixtures.Admin.PasswordHash).Error; err != nil {
					t.Fatal(err)
				}
				if _, err := services.ConfirmPasswordChange(fixtures.Admin.ID, sessionID, freshPasswordCode(t, secret)); !errors.Is(err, services.ErrPasswordChangeStale) {
					t.Fatalf("expected stale credentials, got %v", err)
				}
			case "mfa":
				env.DB.Model(&models.UserTOTPCredential{}).Where("user_id = ?", fixtures.Admin.ID).Update("enabled_at", time.Now().Add(-time.Hour))
				requirePasswordStatus(t, requestWithCookie(t, env, http.MethodPost, "/api/auth/change-password/confirm", map[string]string{"code": freshPasswordCode(t, secret)}, cookies...), http.StatusConflict)
			}
			var session models.UserSession
			env.DB.First(&session, "id = ?", sessionID)
			if session.PendingPasswordHash != nil {
				t.Fatal("pending hash was not discarded")
			}
			var user models.User
			env.DB.First(&user, "id = ?", fixtures.Admin.ID)
			if user.CheckPassword(changedPassword) {
				t.Fatal("unverified password became active")
			}
		})
	}
}

func TestPasswordConfirmationRollsBackAndIsSingleUse(t *testing.T) {
	env, fixtures, cookies, sessionID, secret := passwordChangeFixture(t, true)
	stagePassword(t, env, cookies)
	callback := "test:password_change_failure"
	if err := env.DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" {
			tx.AddError(errors.New("injected password write failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	code := freshPasswordCode(t, secret)
	_, err := services.ConfirmPasswordChange(fixtures.Admin.ID, sessionID, code)
	env.DB.Callback().Update().Remove(callback)
	if err == nil {
		t.Fatal("expected database failure")
	}
	var credential models.UserTOTPCredential
	env.DB.First(&credential, "user_id = ?", fixtures.Admin.ID)
	if credential.LastUsedStep != nil {
		t.Fatal("failed transaction consumed OTP")
	}
	var session models.UserSession
	env.DB.First(&session, "id = ?", sessionID)
	if session.PendingPasswordHash == nil {
		t.Fatal("failed transaction discarded pending password")
	}
	var group sync.WaitGroup
	errorsByCall := make([]error, 2)
	for i := range errorsByCall {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			_, errorsByCall[i] = services.ConfirmPasswordChange(fixtures.Admin.ID, sessionID, code)
		}(i)
	}
	group.Wait()
	succeeded := 0
	for _, err := range errorsByCall {
		if err == nil {
			succeeded++
		} else if !errors.Is(err, services.ErrPasswordChangeExpired) {
			t.Fatal(err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("expected one successful confirmation, got %d", succeeded)
	}
}

func TestPasswordChangeWithoutMFADoesNotGrantRecentReauthentication(t *testing.T) {
	env, fixtures, cookies, sessionID, _ := passwordChangeFixture(t, false)
	response := requestWithCookie(t, env, http.MethodPost, "/api/auth/change-password", map[string]string{"current_password": "correct-horse-battery", "new_password": changedPassword}, cookies...)
	requirePasswordStatus(t, response, http.StatusOK)
	var session models.UserSession
	env.DB.First(&session, "id = ?", sessionID)
	if services.IsRecentlyReauthenticated(&session, time.Now()) {
		t.Fatal("password write granted recent authentication")
	}
	var user models.User
	env.DB.First(&user, "id = ?", fixtures.Admin.ID)
	if !user.CheckPassword(changedPassword) {
		t.Fatal("password not updated")
	}
}

func TestPendingPasswordCleanupAndConcurrentStart(t *testing.T) {
	env, fixtures, _, sessionID, _ := passwordChangeFixture(t, true)
	var group sync.WaitGroup
	results := make([]error, 2)
	for i := range results {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			_, _, results[i] = services.StartPasswordChange(fixtures.Admin.ID, sessionID, "correct-horse-battery", changedPassword)
		}(i)
	}
	group.Wait()
	succeeded := 0
	for _, err := range results {
		if err == nil {
			succeeded++
		} else if !errors.Is(err, services.ErrPasswordChangePending) {
			t.Fatal(err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("concurrent starts created %d changes", succeeded)
	}
	other, err := services.CreateUserSessionWithDB(env.DB, fixtures.Admin.ID, "{}", "other-device", "Other", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := services.StartPasswordChange(fixtures.Admin.ID, other.ID, "correct-horse-battery", changedPassword); err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Model(&models.UserSession{}).Where("id = ?", sessionID).Update("pending_password_expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if err := services.CleanupExpiredPasswordChanges(context.Background(), env.DB, time.Now()); err != nil {
		t.Fatal(err)
	}
	var expired, active models.UserSession
	if err := env.DB.First(&expired, "id = ?", sessionID).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.First(&active, "id = ?", other.ID).Error; err != nil {
		t.Fatal(err)
	}
	if expired.PendingPasswordHash != nil || active.PendingPasswordHash == nil {
		t.Fatal("cleanup did not preserve active pending changes")
	}
}
