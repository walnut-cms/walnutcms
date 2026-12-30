package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/walnut-cms/walnutcms/internal/database"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/walnut-cms/walnutcms/internal/handlers/admin"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func requestWithCookie(t *testing.T, env *testsupport.TestEnv, method, path string, body interface{}, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return requestWithCookieProofMode(t, env, method, path, body, true, cookies...)
}

func requestWithCookieWithoutProof(t *testing.T, env *testsupport.TestEnv, method, path string, body interface{}, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return requestWithCookieProofMode(t, env, method, path, body, false, cookies...)
}

func requestWithCookieProofMode(t *testing.T, env *testsupport.TestEnv, method, path string, body interface{}, withProof bool, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()

	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			t.Fatalf("encode request body: %v", err)
		}
	}

	req := httptest.NewRequest(method, path, &payload)
	req.Header.Set("Content-Type", "application/json")
	for _, cookie := range cookies {
		if cookie != nil {
			req.AddCookie(cookie)
		}
	}
	if withProof {
		testsupport.AddStoredDeviceProof(t, req, cookies...)
	}

	rr := httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	testsupport.AssertOpenAPIResponse(t, req, rr)
	testsupport.CaptureRotatedAuthCookie(t, req, rr)
	return rr
}

func TestAuthRegisterLoginLogoutAndMe(t *testing.T) {
	env, fixtures := setupSeed(t)
	restoreEmail := admin.SetEmailServiceFactoryForTests(func() admin.EmailAvailability {
		return &fakeEmailService{}
	})
	defer restoreEmail()

	register := env.Request(t, http.MethodPost, "/api/auth/register", map[string]string{
		"email":    "new@example.com",
		"password": "correct-horse-battery",
		"name":     "New User",
	}, nil)
	if register.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", register.Code, register.Body.String())
	}

	login := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email":    fixtures.Admin.Email,
		"password": "correct-horse-battery",
	}, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", login.Code, login.Body.String())
	}
	assertOpenAPIResponseSchema(t, "LoginSuccess", login.Body.Bytes())

	if cookie := login.Header().Get("Set-Cookie"); cookie == "" {
		t.Fatalf("expected auth cookie on login")
	}

	me := env.Request(t, http.MethodGet, "/api/auth/me", nil, &fixtures.Admin)
	if me.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", me.Code, me.Body.String())
	}

	var meBody struct {
		ID    string `json:"id"`
		Email string `json:"email"`
	}
	testsupport.DecodeJSON(t, me, &meBody)
	if meBody.ID != fixtures.Admin.ID || meBody.Email != fixtures.Admin.Email {
		t.Fatalf("unexpected me response: %+v", meBody)
	}

	changePassword := env.Request(t, http.MethodPost, "/api/auth/change-password", map[string]string{
		"current_password": "correct-horse-battery",
		"new_password":     "correct-horse-battery-new",
	}, &fixtures.Admin)
	if changePassword.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", changePassword.Code, changePassword.Body.String())
	}

	loginWithNewPassword := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email":    fixtures.Admin.Email,
		"password": "correct-horse-battery-new",
	}, nil)
	if loginWithNewPassword.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", loginWithNewPassword.Code, loginWithNewPassword.Body.String())
	}

	logout := requestWithCookie(t, env, http.MethodPost, "/api/auth/logout", nil, loginWithNewPassword.Result().Cookies()...)
	if logout.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", logout.Code, logout.Body.String())
	}
}

func TestAuthHonorsVerificationApprovalResetAndVerifyFlows(t *testing.T) {
	env, fixtures := setupSeed(t)
	restoreEmail := admin.SetEmailServiceFactoryForTests(func() admin.EmailAvailability {
		return &fakeEmailService{}
	})
	defer restoreEmail()

	testsupport.SetSetting(t, "require_email_verification", true)
	unverifiedLogin := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email":    fixtures.UnverifiedUser.Email,
		"password": "correct-horse-battery",
	}, nil)
	if unverifiedLogin.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", unverifiedLogin.Code, unverifiedLogin.Body.String())
	}

	testsupport.SetSetting(t, "require_email_verification", false)
	testsupport.SetSetting(t, "require_admin_approval", true)
	pendingLogin := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email":    fixtures.PendingUser.Email,
		"password": "correct-horse-battery",
	}, nil)
	if pendingLogin.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", pendingLogin.Code, pendingLogin.Body.String())
	}

	testsupport.SetSetting(t, "require_admin_approval", false)
	disabledLogin := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email":    fixtures.DisabledUser.Email,
		"password": "correct-horse-battery",
	}, nil)
	if disabledLogin.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", disabledLogin.Code, disabledLogin.Body.String())
	}

	_, resetToken, err := services.CreatePasswordResetToken(fixtures.Author.ID)
	if err != nil {
		t.Fatalf("create reset token: %v", err)
	}

	resetPassword := env.Request(t, http.MethodPost, "/api/auth/reset-password", map[string]string{
		"token":    resetToken,
		"password": "correct-horse-battery-reset",
	}, nil)
	if resetPassword.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resetPassword.Code, resetPassword.Body.String())
	}

	loginAfterReset := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email":    fixtures.Author.Email,
		"password": "correct-horse-battery-reset",
	}, nil)
	if loginAfterReset.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", loginAfterReset.Code, loginAfterReset.Body.String())
	}

	_, verifyToken, err := services.CreateEmailVerificationToken(fixtures.UnverifiedUser.ID)
	if err != nil {
		t.Fatalf("create verify token: %v", err)
	}

	verifyEmail := env.Request(t, http.MethodPost, "/api/auth/verify-email", map[string]string{
		"token": verifyToken,
	}, nil)
	if verifyEmail.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", verifyEmail.Code, verifyEmail.Body.String())
	}

	var verified models.User
	if err := env.DB.First(&verified, "id = ?", fixtures.UnverifiedUser.ID).Error; err != nil {
		t.Fatalf("load verified user: %v", err)
	}
	if !verified.IsVerified {
		t.Fatalf("expected user to be verified")
	}

	forgotPassword := env.Request(t, http.MethodPost, "/api/auth/forgot-password", map[string]string{
		"email": "missing@example.com",
	}, nil)
	if forgotPassword.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", forgotPassword.Code, forgotPassword.Body.String())
	}
}

func TestConcurrentRegistrationCannotClaimFirstSuperAdmin(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	users := []*models.User{
		{Email: "first-a@example.com", Name: "First A", Role: string(models.RoleAuthor), IsActive: true},
		{Email: "first-b@example.com", Name: "First B", Role: string(models.RoleAuthor), IsActive: true},
	}
	for _, user := range users {
		if err := user.SetPassword("correct-horse-battery"); err != nil {
			t.Fatalf("set password: %v", err)
		}
	}

	start := make(chan struct{})
	results := make(chan error, len(users))
	var wg sync.WaitGroup
	for _, user := range users {
		wg.Add(1)
		go func(user *models.User) {
			defer wg.Done()
			<-start
			results <- services.CreateRegisteredUser(user, true)
		}(user)
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		if !errors.Is(err, services.ErrAdminBootstrapRequired) {
			t.Fatalf("expected setup requirement, got %v", err)
		}
	}

	var usersCreated int64
	if err := env.DB.Model(&models.User{}).Count(&usersCreated).Error; err != nil {
		t.Fatalf("count users: %v", err)
	}
	if usersCreated != 0 {
		t.Fatalf("expected registration to create no users, got %d", usersCreated)
	}
}

func TestRegistrationServiceCanRequireExplicitAdminBootstrap(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)
	user := &models.User{Email: "first@example.com", Name: "First", Role: string(models.RoleAuthor), IsActive: true}
	if err := user.SetPassword("correct-horse-battery"); err != nil {
		t.Fatalf("set password: %v", err)
	}

	err := services.CreateRegisteredUser(user, true)
	if !errors.Is(err, services.ErrAdminBootstrapRequired) {
		t.Fatalf("expected explicit bootstrap requirement, got %v", err)
	}
	var count int64
	if err := env.DB.Model(&models.User{}).Count(&count).Error; err != nil {
		t.Fatalf("count users: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected rejected registration to create no users, got %d", count)
	}
}

func TestPasswordResetTokenIsSingleUseAndRevokesExistingSessions(t *testing.T) {
	env, fixtures := setupSeed(t)

	oldDevice := testsupport.NewTestDeviceKey(t)
	oldDeviceSession, err := services.CreateUserSessionWithDB(database.GetDB(),
		fixtures.Author.ID,
		string(oldDevice.PublicJWK),
		oldDevice.Thumbprint,
		"old browser",
		"192.0.2.1",
	)
	if err != nil {
		t.Fatalf("create old session: %v", err)
	}
	oldJWT, err := middleware.GenerateToken(&fixtures.Author, oldDeviceSession)
	if err != nil {
		t.Fatalf("generate old session: %v", err)
	}
	_, resetToken, err := services.CreatePasswordResetToken(fixtures.Author.ID)
	if err != nil {
		t.Fatalf("create reset token: %v", err)
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := services.ResetPasswordWithToken(resetToken, "replacement-password-123")
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	succeeded, rejected := 0, 0
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, services.ErrInvalidPasswordResetToken):
			rejected++
		default:
			t.Fatalf("unexpected reset error: %v", err)
		}
	}
	if succeeded != 1 || rejected != 1 {
		t.Fatalf("expected one successful and one rejected reset, got success=%d rejected=%d", succeeded, rejected)
	}

	oldSession := requestWithCookieWithoutProof(t, env, http.MethodGet, "/api/auth/me", nil, &http.Cookie{
		Name:  middleware.AuthCookieName,
		Value: oldJWT,
		Path:  "/",
	})
	if oldSession.Code != http.StatusUnauthorized {
		t.Fatalf("expected old session to be revoked, got %d: %s", oldSession.Code, oldSession.Body.String())
	}
}

func TestLoginDoesNotLeakAccountStateWithInvalidPassword(t *testing.T) {
	env, fixtures := setupSeed(t)

	testsupport.SetSetting(t, "require_email_verification", true)
	testsupport.SetSetting(t, "require_admin_approval", true)

	cases := []string{
		fixtures.UnverifiedUser.Email,
		fixtures.PendingUser.Email,
		fixtures.DisabledUser.Email,
	}
	for _, email := range cases {
		login := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
			"email":    email,
			"password": "wrong-password",
		}, nil)
		if login.Code != http.StatusUnauthorized || !strings.Contains(login.Body.String(), "invalid_credentials") {
			t.Fatalf("expected generic invalid credentials for %s, got %d: %s", email, login.Code, login.Body.String())
		}
	}

	missing := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email":    "missing@example.com",
		"password": "wrong-password",
	}, nil)
	if missing.Code != http.StatusUnauthorized || !strings.Contains(missing.Body.String(), "invalid_credentials") {
		t.Fatalf("expected generic invalid credentials for missing user, got %d: %s", missing.Code, missing.Body.String())
	}
}

func TestAuthCookieUsesProductionAliasesForSecureFlag(t *testing.T) {
	env, fixtures := setupSeed(t)
	cfg := services.GetConfig()
	if cfg == nil {
		t.Fatalf("expected test config")
	}
	originalEnv := cfg.Env
	cfg.Env = "prod"
	defer func() {
		cfg.Env = originalEnv
	}()

	login := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email":    fixtures.Admin.Email,
		"password": "correct-horse-battery",
	}, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", login.Code, login.Body.String())
	}
	if cookie := login.Header().Get("Set-Cookie"); !strings.Contains(cookie, "Secure") {
		t.Fatalf("expected Secure cookie for ENV=prod, got %q", cookie)
	}
}

func TestAuthCreatesVerificationTokenOnRegisterWhenVerificationIsRequired(t *testing.T) {
	env, _ := setupSeed(t)
	restoreEmail := admin.SetEmailServiceFactoryForTests(func() admin.EmailAvailability {
		return &fakeEmailService{}
	})
	defer restoreEmail()
	testsupport.SetSetting(t, "require_email_verification", true)

	register := env.Request(t, http.MethodPost, "/api/auth/register", map[string]string{
		"email":    "verifyme@example.com",
		"password": "correct-horse-battery",
		"name":     "Verify Me",
	}, nil)
	if register.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", register.Code, register.Body.String())
	}

	var user models.User
	if err := env.DB.First(&user, "email = ?", "verifyme@example.com").Error; err != nil {
		t.Fatalf("load new user: %v", err)
	}

	var token models.EmailVerificationToken
	if err := env.DB.First(&token, "user_id = ?", user.ID).Error; err != nil {
		t.Fatalf("expected verification token: %v", err)
	}
	if token.UserID != user.ID {
		t.Fatalf("unexpected verification token user")
	}

	if err := env.DB.First(&models.PasswordResetToken{}, "user_id = ?", user.ID).Error; err == nil || !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("did not expect password reset token for registration")
	}
}

func TestRegisterRetainsActiveVerificationAndResendsAfterExpiry(t *testing.T) {
	env, _ := setupSeed(t)
	restoreEmail := admin.SetEmailServiceFactoryForTests(func() admin.EmailAvailability {
		return &fakeEmailService{}
	})
	defer restoreEmail()
	testsupport.SetSetting(t, "require_email_verification", true)

	request := map[string]string{
		"email":    "resend-verification@example.com",
		"password": "correct-horse-battery",
		"name":     "Pending Verification",
	}
	first := env.Request(t, http.MethodPost, "/api/auth/register", request, nil)
	if first.Code != http.StatusAccepted {
		t.Fatalf("expected initial 202, got %d: %s", first.Code, first.Body.String())
	}

	var user models.User
	if err := env.DB.First(&user, "email = ?", request["email"]).Error; err != nil {
		t.Fatalf("load pending user: %v", err)
	}
	var firstToken models.EmailVerificationToken
	if err := env.DB.Where("user_id = ? AND used_at IS NULL", user.ID).First(&firstToken).Error; err != nil {
		t.Fatalf("load initial verification token: %v", err)
	}
	initialURL := emailLink(t, singleDeliveredEmail(t, env, request["email"]))

	duplicate := env.Request(t, http.MethodPost, "/api/auth/register", request, nil)
	if duplicate.Code != http.StatusAccepted || duplicate.Body.String() != first.Body.String() {
		t.Fatalf("expected identical accepted response, first=%d %s duplicate=%d %s", first.Code, first.Body.String(), duplicate.Code, duplicate.Body.String())
	}

	var retained models.EmailVerificationToken
	if err := env.DB.First(&retained, "id = ?", firstToken.ID).Error; err != nil {
		t.Fatalf("reload initial token: %v", err)
	}
	if retained.UsedAt != nil {
		t.Fatal("expected an active verification token to remain valid")
	}
	var activeTokens []models.EmailVerificationToken
	if err := env.DB.Where("user_id = ? AND used_at IS NULL", user.ID).Find(&activeTokens).Error; err != nil {
		t.Fatalf("load active verification tokens: %v", err)
	}
	if len(activeTokens) != 1 || activeTokens[0].ID != firstToken.ID {
		t.Fatalf("expected the original token to remain the only active token, got %#v", activeTokens)
	}
	if sent := deliverQueuedEmails(t, env); len(sent) != 0 {
		t.Fatalf("did not expect an active token retry to send another message: %#v", sent)
	}

	if err := env.DB.Model(&models.EmailVerificationToken{}).
		Where("id = ?", firstToken.ID).
		Update("expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatalf("expire initial verification token: %v", err)
	}

	expiredDuplicate := env.Request(t, http.MethodPost, "/api/auth/register", request, nil)
	if expiredDuplicate.Code != http.StatusAccepted || expiredDuplicate.Body.String() != first.Body.String() {
		t.Fatalf("expected identical accepted response after expiry, first=%d %s duplicate=%d %s", first.Code, first.Body.String(), expiredDuplicate.Code, expiredDuplicate.Body.String())
	}

	var replaced models.EmailVerificationToken
	if err := env.DB.First(&replaced, "id = ?", firstToken.ID).Error; err != nil {
		t.Fatalf("reload expired token: %v", err)
	}
	if replaced.UsedAt == nil {
		t.Fatal("expected the expired verification token to be invalidated")
	}
	activeTokens = nil
	if err := env.DB.Where("user_id = ? AND used_at IS NULL", user.ID).Find(&activeTokens).Error; err != nil {
		t.Fatalf("load replacement verification token: %v", err)
	}
	if len(activeTokens) != 1 || activeTokens[0].ID == firstToken.ID {
		t.Fatalf("expected one fresh token after expiry, got %#v", activeTokens)
	}

	if replacementURL := emailLink(t, singleDeliveredEmail(t, env, request["email"])); replacementURL == initialURL {
		t.Fatal("expected the replacement message to contain a fresh token")
	}
}

func TestAdminCreatedUserMustChangePasswordBeforeAccessingAdminRoutes(t *testing.T) {
	env, fixtures := setupSeed(t)
	restoreEmail := admin.SetEmailServiceFactoryForTests(func() admin.EmailAvailability {
		return &fakeEmailService{}
	})
	defer restoreEmail()

	// A regular admin must not be able to mint an elevated (admin) account, as
	// that would be a privilege-escalation path.
	escalation := env.Request(t, http.MethodPost, "/api/admin/users", map[string]string{
		"email":    "escalation@example.com",
		"name":     "Escalation Attempt",
		"password": "correct-horse-battery",
		"role":     "admin",
	}, &fixtures.Admin)
	if escalation.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when admin creates an admin, got %d: %s", escalation.Code, escalation.Body.String())
	}

	// Admins need a site membership, so creating one without a site is rejected.
	missingSite := env.Request(t, http.MethodPost, "/api/admin/users", map[string]string{
		"email":    "managed@example.com",
		"name":     "Managed User",
		"password": "correct-horse-battery",
		"role":     "admin",
	}, &fixtures.SuperAdmin)
	if missingSite.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when creating an admin without a site, got %d: %s", missingSite.Code, missingSite.Body.String())
	}

	createUser := env.Request(t, http.MethodPost, "/api/admin/users", map[string]string{
		"email":    "managed@example.com",
		"name":     "Managed User",
		"password": "correct-horse-battery",
		"role":     "admin",
		"site_id":  fixtures.Site.ID,
	}, &fixtures.SuperAdmin)
	if createUser.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", createUser.Code, createUser.Body.String())
	}

	var createdBody struct {
		ID                 string `json:"id"`
		Email              string `json:"email"`
		MustChangePassword bool   `json:"must_change_password"`
	}
	testsupport.DecodeJSON(t, createUser, &createdBody)
	if !createdBody.MustChangePassword {
		t.Fatalf("expected admin-created user to require password change")
	}

	login := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email":    "managed@example.com",
		"password": "correct-horse-battery",
	}, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", login.Code, login.Body.String())
	}

	var loginBody struct {
		User struct {
			MustChangePassword bool `json:"must_change_password"`
		} `json:"user"`
	}
	testsupport.DecodeJSON(t, login, &loginBody)
	if !loginBody.User.MustChangePassword {
		t.Fatalf("expected login response to require password change")
	}

	cookies := login.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected auth cookie after login")
	}

	me := requestWithCookie(t, env, http.MethodGet, "/api/auth/me", nil, cookies...)
	if me.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", me.Code, me.Body.String())
	}

	var meBody struct {
		MustChangePassword bool `json:"must_change_password"`
	}
	testsupport.DecodeJSON(t, me, &meBody)
	if !meBody.MustChangePassword {
		t.Fatalf("expected me response to require password change")
	}

	adminSitesBlocked := requestWithCookie(t, env, http.MethodGet, "/api/admin/sites", nil, cookies...)
	if adminSitesBlocked.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", adminSitesBlocked.Code, adminSitesBlocked.Body.String())
	}

	changePassword := requestWithCookie(t, env, http.MethodPost, "/api/auth/change-password", map[string]string{
		"current_password": "correct-horse-battery",
		"new_password":     "correct-horse-battery-new",
	}, cookies...)
	if changePassword.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", changePassword.Code, changePassword.Body.String())
	}

	// Changing the password rotates the credentials fingerprint, so the old
	// cookie is no longer valid; use the refreshed cookie like a browser would.
	refreshed := changePassword.Result().Cookies()
	if len(refreshed) == 0 {
		t.Fatalf("expected refreshed auth cookie after password change")
	}

	adminSitesAllowed := requestWithCookie(t, env, http.MethodGet, "/api/admin/sites", nil, refreshed...)
	if adminSitesAllowed.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", adminSitesAllowed.Code, adminSitesAllowed.Body.String())
	}

	// The new admin can open the site chosen at creation, and only that site.
	assignedSite := requestWithCookie(t, env, http.MethodGet, "/api/admin/"+fixtures.Site.ID+"/content-types", nil, refreshed...)
	if assignedSite.Code != http.StatusOK {
		t.Fatalf("expected the new admin to open their assigned site, got %d: %s", assignedSite.Code, assignedSite.Body.String())
	}
	otherSite := requestWithCookie(t, env, http.MethodGet, "/api/admin/"+fixtures.SecondarySite.ID+"/content-types", nil, refreshed...)
	if otherSite.Code != http.StatusForbidden {
		t.Fatalf("expected the new admin to be kept out of other sites, got %d: %s", otherSite.Code, otherSite.Body.String())
	}
}

func TestSuperAdminAccountProtections(t *testing.T) {
	env, fixtures := setupSeed(t)

	secondSuper := models.User{
		ID:         "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
		Email:      "second-super@example.com",
		Name:       "Second Super",
		Role:       string(models.RoleSuperAdmin),
		IsVerified: true,
		IsApproved: true,
		IsActive:   true,
	}
	if err := secondSuper.SetPassword("correct-horse-battery"); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if err := env.DB.Create(&secondSuper).Error; err != nil {
		t.Fatalf("create second super admin: %v", err)
	}

	adminDelete := env.Request(t, http.MethodDelete, "/api/admin/users/"+secondSuper.ID, nil, &fixtures.Admin)
	if adminDelete.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when admin deletes a super admin, got %d: %s", adminDelete.Code, adminDelete.Body.String())
	}

	superDelete := env.Request(t, http.MethodDelete, "/api/admin/users/"+secondSuper.ID, nil, &fixtures.SuperAdmin)
	if superDelete.Code != http.StatusOK {
		t.Fatalf("expected super admin to delete a second super admin, got %d: %s", superDelete.Code, superDelete.Body.String())
	}

	demoteLast := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.SuperAdmin.ID, map[string]string{
		"role": "admin",
	}, &fixtures.SuperAdmin)
	if demoteLast.Code != http.StatusForbidden {
		t.Fatalf("expected 403 demoting the last active super admin, got %d: %s", demoteLast.Code, demoteLast.Body.String())
	}

	deactivateLast := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.SuperAdmin.ID, map[string]bool{
		"is_active": false,
	}, &fixtures.SuperAdmin)
	if deactivateLast.Code != http.StatusForbidden {
		t.Fatalf("expected 403 deactivating the last active super admin, got %d: %s", deactivateLast.Code, deactivateLast.Body.String())
	}
}

// The last super admin guard counts only accounts that can sign in under the
// current verification and approval settings, the same rules the session
// middleware applies.
func TestLastSuperAdminGuardFollowsAccountAccessPolicy(t *testing.T) {
	env, fixtures := setupSeed(t)

	if err := env.DB.Model(&models.Setting{}).Where("key = ?", "require_admin_approval").
		Update("value", models.JSONValue{Data: true}).Error; err != nil {
		t.Fatalf("require admin approval: %v", err)
	}
	if err := services.GetSettings().Reload(); err != nil {
		t.Fatalf("reload settings: %v", err)
	}

	withdrawApproval := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.SuperAdmin.ID, map[string]bool{
		"is_approved": false,
	}, &fixtures.SuperAdmin)
	if withdrawApproval.Code != http.StatusForbidden {
		t.Fatalf("expected 403 withdrawing approval from the last usable super admin, got %d: %s", withdrawApproval.Code, withdrawApproval.Body.String())
	}

	// An active but unapproved super admin cannot sign in, so it does not keep
	// the approved one replaceable.
	pendingSuper := models.User{
		ID:         "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb",
		Email:      "pending-super@example.com",
		Name:       "Pending Super",
		Role:       string(models.RoleSuperAdmin),
		IsVerified: true,
		IsApproved: false,
		IsActive:   true,
	}
	if err := pendingSuper.SetPassword("correct-horse-battery"); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if err := env.DB.Create(&pendingSuper).Error; err != nil {
		t.Fatalf("create pending super admin: %v", err)
	}
	demote := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.SuperAdmin.ID, map[string]string{
		"role": "admin",
	}, &fixtures.SuperAdmin)
	if demote.Code != http.StatusForbidden {
		t.Fatalf("expected 403 demoting the last usable super admin, got %d: %s", demote.Code, demote.Body.String())
	}

	approve := env.Request(t, http.MethodPut, "/api/admin/users/"+pendingSuper.ID, map[string]bool{
		"is_approved": true,
	}, &fixtures.SuperAdmin)
	if approve.Code != http.StatusOK {
		t.Fatalf("expected 200 approving the second super admin, got %d: %s", approve.Code, approve.Body.String())
	}
	withdrawWithBackup := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.SuperAdmin.ID, map[string]bool{
		"is_approved": false,
	}, &fixtures.SuperAdmin)
	if withdrawWithBackup.Code != http.StatusOK {
		t.Fatalf("expected 200 once another super admin can sign in, got %d: %s", withdrawWithBackup.Code, withdrawWithBackup.Body.String())
	}
}

// Turning on approval must not lock out every super admin who can sign in now.
func TestAccessSettingsKeepUsableSuperAdmin(t *testing.T) {
	env, fixtures := setupSeed(t)

	if err := env.DB.Model(&models.User{}).Where("id = ?", fixtures.SuperAdmin.ID).
		Update("is_approved", false).Error; err != nil {
		t.Fatalf("unapprove super admin: %v", err)
	}

	blocked := env.Request(t, http.MethodPut, "/api/admin/settings/require_admin_approval", map[string]bool{
		"value": true,
	}, &fixtures.SuperAdmin)
	if blocked.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 when approval would lock out every super admin, got %d: %s", blocked.Code, blocked.Body.String())
	}
	if services.GetSettings().RequireAdminApproval() {
		t.Fatalf("expected the rejected setting to stay off")
	}

	if err := env.DB.Model(&models.User{}).Where("id = ?", fixtures.SuperAdmin.ID).
		Update("is_approved", true).Error; err != nil {
		t.Fatalf("approve super admin: %v", err)
	}
	allowed := env.Request(t, http.MethodPut, "/api/admin/settings", map[string]bool{
		"require_admin_approval": true,
	}, &fixtures.SuperAdmin)
	if allowed.Code != http.StatusOK {
		t.Fatalf("expected 200 once a super admin is approved, got %d: %s", allowed.Code, allowed.Body.String())
	}
}

func TestDeleteUserCascadesSiteMemberships(t *testing.T) {
	env, fixtures := setupSeed(t)

	membership := models.UserSite{
		UserID: fixtures.DisabledUser.ID,
		SiteID: fixtures.Site.ID,
		Role:   string(models.RoleAuthor),
	}
	if err := env.DB.Create(&membership).Error; err != nil {
		t.Fatalf("create site membership: %v", err)
	}

	deleted := env.Request(t, http.MethodDelete, "/api/admin/users/"+fixtures.DisabledUser.ID, nil, &fixtures.SuperAdmin)
	if deleted.Code != http.StatusOK {
		t.Fatalf("expected user deletion to succeed, got %d: %s", deleted.Code, deleted.Body.String())
	}

	var memberships int64
	if err := env.DB.Model(&models.UserSite{}).Where("user_id = ?", fixtures.DisabledUser.ID).Count(&memberships).Error; err != nil {
		t.Fatalf("count deleted user's site memberships: %v", err)
	}
	if memberships != 0 {
		t.Fatalf("expected site memberships to cascade, found %d", memberships)
	}
}

func TestDeleteUserKeepsTheirWork(t *testing.T) {
	env, fixtures := setupSeed(t)
	author := fixtures.Author.ID
	// Give the account one of everything that names it.
	endpoint := models.WebhookEndpoint{SiteID: fixtures.Site.ID, Name: "Deploy", URL: "https://hooks.example.com", CreatedBy: &author, UpdatedBy: &author}
	_, token, err := services.CreatePasswordResetToken(author)
	if err != nil || token == "" {
		t.Fatalf("issue reset token: %q %v", token, err)
	}
	for _, change := range []struct {
		name string
		run  func() error
	}{
		{"asset", func() error {
			return env.DB.Model(&fixtures.Asset).Update("uploader_id", author).Error
		}},
		{"api key", func() error {
			return env.DB.Model(&fixtures.APIKey).Update("created_by", author).Error
		}},
		{"setting", func() error {
			return env.DB.Model(&models.Setting{}).Where("key = ?", "site_name").Update("updated_by", author).Error
		}},
		{"webhook", func() error { return env.DB.Create(&endpoint).Error }},
	} {
		if err := change.run(); err != nil {
			t.Fatalf("%s: %v", change.name, err)
		}
	}

	if rr := env.Request(t, http.MethodDelete, "/api/admin/users/"+author, nil, &fixtures.SuperAdmin); rr.Code != http.StatusOK {
		t.Fatalf("delete user: %d %s", rr.Code, rr.Body.String())
	}

	var entry models.ContentEntry
	if err := env.DB.Preload("PublishedVersion").First(&entry, "id = ?", fixtures.ArticleEntry.ID).Error; err != nil {
		t.Fatalf("the user's entry must stay: %v", err)
	}
	if entry.AuthorID != nil || entry.CreatedBy != nil || entry.PublishedVersion == nil || entry.PublishedVersion.AuthorID != nil {
		t.Errorf("entry still names the deleted user: %+v", entry)
	}
	var asset models.Asset
	if err := env.DB.First(&asset, "id = ?", fixtures.Asset.ID).Error; err != nil || asset.UploaderID != nil {
		t.Errorf("asset = %+v, %v", asset, err)
	}
	var key models.SiteAPIKey
	if err := env.DB.First(&key, "id = ?", fixtures.APIKey.ID).Error; err != nil || key.CreatedBy != nil {
		t.Errorf("api key = %+v, %v", key, err)
	}
	if err := env.DB.First(&endpoint, "id = ?", endpoint.ID).Error; err != nil {
		t.Errorf("webhook must stay: %v", err)
	}
	if rr := publicGet(t, env, "/api/v1/site-1/content/article/hello-world?include=author", fixtures.APIKeySecret, ""); rr.Code != http.StatusOK {
		t.Errorf("the published entry must stay readable: %d %s", rr.Code, rr.Body.String())
	}
}

func TestAccountWithoutPasswordCannotSignInUntilItSetsOne(t *testing.T) {
	env, fixtures := setupSeed(t)
	if err := env.DB.Model(&fixtures.Editor).Update("password_hash", nil).Error; err != nil {
		t.Fatalf("an account may have no password: %v", err)
	}
	signIn := func(password string) int {
		return env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{"email": fixtures.Editor.Email, "password": password}, nil).Code
	}
	for _, password := range []string{"password123", ""} {
		if code := signIn(password); code == http.StatusOK {
			t.Fatalf("signed in with %q and no password set", password)
		}
	}
	_, token, err := services.CreatePasswordResetToken(fixtures.Editor.ID)
	if err != nil {
		t.Fatalf("issue reset token: %v", err)
	}
	if rr := env.Request(t, http.MethodPost, "/api/auth/reset-password", map[string]string{"token": token, "password": "correct-horse-battery"}, nil); rr.Code != http.StatusOK {
		t.Fatalf("reset password: %d %s", rr.Code, rr.Body.String())
	}
	if code := signIn("correct-horse-battery"); code != http.StatusOK {
		t.Fatalf("sign in after setting a password = %d", code)
	}
}

func TestSelfRegisteredUsersAreNotForcedToChangePassword(t *testing.T) {
	env, _ := setupSeed(t)
	restoreEmail := admin.SetEmailServiceFactoryForTests(func() admin.EmailAvailability {
		return &fakeEmailService{}
	})
	defer restoreEmail()

	register := env.Request(t, http.MethodPost, "/api/auth/register", map[string]string{
		"email":    "selfserve@example.com",
		"password": "correct-horse-battery",
		"name":     "Self Serve",
	}, nil)
	if register.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", register.Code, register.Body.String())
	}

	login := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email":    "selfserve@example.com",
		"password": "correct-horse-battery",
	}, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", login.Code, login.Body.String())
	}

	var loginBody struct {
		User struct {
			MustChangePassword bool `json:"must_change_password"`
		} `json:"user"`
	}
	testsupport.DecodeJSON(t, login, &loginBody)
	if loginBody.User.MustChangePassword {
		t.Fatalf("did not expect self-registered users to be forced to change password")
	}
}

func TestDeviceSessionRequiresBrowserProofAndRevokesIndependently(t *testing.T) {
	env, fixtures := setupSeed(t)

	login := func() []*http.Cookie {
		result := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
			"email": fixtures.Admin.Email, "password": "correct-horse-battery",
		}, nil)
		if result.Code != http.StatusOK {
			t.Fatalf("login: %d: %s", result.Code, result.Body.String())
		}
		if !strings.Contains(result.Body.String(), `"data"`) {
			t.Fatalf("expected normalized response envelope, got %s", result.Body.String())
		}
		return result.Result().Cookies()
	}

	first := login()
	second := login()
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("expected one HttpOnly authentication cookie per login")
	}

	var authOnly *http.Cookie
	for _, cookie := range first {
		if cookie.Name == middleware.AuthCookieName {
			authOnly = cookie
		}
	}
	if authOnly == nil {
		t.Fatalf("missing auth cookie")
	}
	copiedJWT := requestWithCookieWithoutProof(t, env, http.MethodGet, "/api/auth/me", nil, authOnly)
	if copiedJWT.Code != http.StatusUnauthorized {
		t.Fatalf("expected copied JWT without device proof to fail, got %d", copiedJWT.Code)
	}

	firstMe := requestWithCookie(t, env, http.MethodGet, "/api/auth/me", nil, first...)
	if firstMe.Code != http.StatusOK {
		t.Fatalf("expected first device session to work, got %d: %s", firstMe.Code, firstMe.Body.String())
	}

	logoutFirst := requestWithCookie(t, env, http.MethodPost, "/api/auth/logout", nil, first...)
	if logoutFirst.Code != http.StatusOK {
		t.Fatalf("logout first device: %d: %s", logoutFirst.Code, logoutFirst.Body.String())
	}
	firstAfterLogout := requestWithCookie(t, env, http.MethodGet, "/api/auth/me", nil, first...)
	if firstAfterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("expected logged-out device to be revoked, got %d", firstAfterLogout.Code)
	}
	secondAfterLogout := requestWithCookie(t, env, http.MethodGet, "/api/auth/me", nil, second...)
	if secondAfterLogout.Code != http.StatusOK {
		t.Fatalf("expected other device to remain active, got %d: %s", secondAfterLogout.Code, secondAfterLogout.Body.String())
	}
}

func TestDeviceProofRejectsReplayAndRequestSubstitution(t *testing.T) {
	env, fixtures := setupSeed(t)
	device := testsupport.NewTestDeviceKey(t)
	session, err := services.CreateUserSessionWithDB(database.GetDB(),
		fixtures.Admin.ID,
		string(device.PublicJWK),
		device.Thumbprint,
		"proof test",
		"192.0.2.1",
	)
	if err != nil {
		t.Fatalf("create device session: %v", err)
	}
	token, err := middleware.GenerateToken(&fixtures.Admin, session)
	if err != nil {
		t.Fatalf("generate session token: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	req.AddCookie(&http.Cookie{Name: middleware.AuthCookieName, Value: token})
	testsupport.AddDeviceProof(t, req, device, session.ID, "")
	first := httptest.NewRecorder()
	env.Router.ServeHTTP(first, req)
	if first.Code != http.StatusOK {
		t.Fatalf("expected valid device proof, got %d: %s", first.Code, first.Body.String())
	}

	replay := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	replay.AddCookie(&http.Cookie{Name: middleware.AuthCookieName, Value: token})
	replay.Header.Set(middleware.DeviceProofHeaderName, req.Header.Get(middleware.DeviceProofHeaderName))
	replayed := httptest.NewRecorder()
	env.Router.ServeHTTP(replayed, replay)
	if replayed.Code != http.StatusUnauthorized {
		t.Fatalf("expected proof replay to fail, got %d: %s", replayed.Code, replayed.Body.String())
	}

	substituted := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	substituted.AddCookie(&http.Cookie{Name: middleware.AuthCookieName, Value: token})
	testsupport.AddDeviceProof(t, substituted, device, session.ID, "")
	substituted.URL.Path = "/api/auth/sessions"
	mismatch := httptest.NewRecorder()
	env.Router.ServeHTTP(mismatch, substituted)
	if mismatch.Code != http.StatusUnauthorized {
		t.Fatalf("expected request-target substitution to fail, got %d: %s", mismatch.Code, mismatch.Body.String())
	}
}

func TestDeviceProofReplayIsAtomicAcrossDatabaseClients(t *testing.T) {
	env, fixtures := setupSeed(t)
	device := testsupport.NewTestDeviceKey(t)
	session, err := services.CreateUserSessionWithDB(database.GetDB(),
		fixtures.Admin.ID,
		string(device.PublicJWK),
		device.Thumbprint,
		"replica proof test",
		"192.0.2.1",
	)
	if err != nil {
		t.Fatalf("create device session: %v", err)
	}

	const clients = 12
	results := make(chan bool, clients)
	errors := make(chan error, clients)
	var wg sync.WaitGroup
	for range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			accepted, recordErr := services.RecordDeviceProofWithDB(
				env.DB.Session(&gorm.Session{NewDB: true}),
				session.ID,
				"captured-proof-id",
				time.Now().UTC(),
			)
			if recordErr != nil {
				errors <- recordErr
				return
			}
			results <- accepted
		}()
	}
	wg.Wait()
	close(results)
	close(errors)
	for recordErr := range errors {
		t.Fatalf("record device proof: %v", recordErr)
	}
	accepted := 0
	for result := range results {
		if result {
			accepted++
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted proof %d times across database clients, want exactly once", accepted)
	}
}

func TestAuthorizationTokenRequiresBoundProofAndTokenHash(t *testing.T) {
	env, fixtures := setupSeed(t)
	device := testsupport.NewTestDeviceKey(t)
	session, err := services.CreateUserSessionWithDB(database.GetDB(),
		fixtures.Admin.ID,
		string(device.PublicJWK),
		device.Thumbprint,
		"API client",
		"192.0.2.1",
	)
	if err != nil {
		t.Fatalf("create API session: %v", err)
	}
	token, err := middleware.GenerateToken(&fixtures.Admin, session)
	if err != nil {
		t.Fatalf("generate API token: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	testsupport.AddDeviceProof(t, req, device, session.ID, token)
	valid := httptest.NewRecorder()
	env.Router.ServeHTTP(valid, req)
	if valid.Code != http.StatusOK {
		t.Fatalf("expected token-mode proof to work, got %d: %s", valid.Code, valid.Body.String())
	}

	wrongHash := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	wrongHash.Header.Set("Authorization", "Bearer "+token)
	testsupport.AddDeviceProof(t, wrongHash, device, session.ID, "different-token")
	rejected := httptest.NewRecorder()
	env.Router.ServeHTTP(rejected, wrongHash)
	if rejected.Code != http.StatusUnauthorized {
		t.Fatalf("expected mismatched token hash to fail, got %d: %s", rejected.Code, rejected.Body.String())
	}
}

func TestSensitiveMutationRequiresRecentPasswordConfirmation(t *testing.T) {
	env, fixtures := setupSeed(t)
	login := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email": fixtures.Admin.Email, "password": "correct-horse-battery",
	}, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("login: %d: %s", login.Code, login.Body.String())
	}
	cookies := login.Result().Cookies()

	old := time.Now().Add(-services.RecentReauthenticationTTL - time.Minute)
	if err := env.DB.Model(&models.UserSession{}).
		Where("user_id = ? AND revoked_at IS NULL", fixtures.Admin.ID).
		Update("reauthenticated_at", old).Error; err != nil {
		t.Fatalf("expire reauthentication: %v", err)
	}

	updatePath := "/api/admin/users/" + fixtures.Author.ID
	blocked := requestWithCookie(t, env, http.MethodPut, updatePath, map[string]string{
		"name": "Blocked update",
	}, cookies...)
	if blocked.Code != http.StatusForbidden || !strings.Contains(blocked.Body.String(), "reauthentication_required") {
		t.Fatalf("expected step-up challenge, got %d: %s", blocked.Code, blocked.Body.String())
	}

	confirmed := requestWithCookie(t, env, http.MethodPost, "/api/auth/reauthenticate", map[string]string{
		"password": "correct-horse-battery",
	}, cookies...)
	if confirmed.Code != http.StatusOK {
		t.Fatalf("reauthenticate: %d: %s", confirmed.Code, confirmed.Body.String())
	}

	allowed := requestWithCookie(t, env, http.MethodPut, updatePath, map[string]string{
		"name": "Confirmed update",
	}, cookies...)
	if allowed.Code != http.StatusOK {
		t.Fatalf("expected confirmed sensitive action, got %d: %s", allowed.Code, allowed.Body.String())
	}
}

func TestTwoFactorLoginCreatesSessionOnlyAfterValidCode(t *testing.T) {
	env, fixtures := setupSeed(t)
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      "WalnutCMS Test",
		AccountName: fixtures.Admin.Email,
	})
	if err != nil {
		t.Fatalf("generate TOTP key: %v", err)
	}
	now := time.Now()
	credential := models.UserTOTPCredential{
		UserID:    fixtures.Admin.ID,
		Secret:    key.Secret(),
		EnabledAt: &now,
	}
	if err := env.DB.Save(&credential).Error; err != nil {
		t.Fatalf("enable TOTP: %v", err)
	}

	var storedSecret string
	if err := env.DB.Raw(
		"SELECT secret_ciphertext FROM user_totp_credentials WHERE user_id = ?",
		fixtures.Admin.ID,
	).Scan(&storedSecret).Error; err != nil {
		t.Fatalf("read stored secret: %v", err)
	}
	if !strings.HasPrefix(storedSecret, "enc::") || strings.Contains(storedSecret, key.Secret()) {
		t.Fatalf("expected encrypted TOTP secret, got %q", storedSecret)
	}

	var sessionsBefore int64
	env.DB.Model(&models.UserSession{}).
		Where("user_id = ? AND revoked_at IS NULL", fixtures.Admin.ID).
		Count(&sessionsBefore)

	login := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email": fixtures.Admin.Email, "password": "correct-horse-battery",
	}, nil)
	if login.Code != http.StatusAccepted {
		t.Fatalf("expected two-factor challenge, got %d: %s", login.Code, login.Body.String())
	}
	for _, cookie := range login.Result().Cookies() {
		if cookie.Name == middleware.AuthCookieName && cookie.Value != "" {
			t.Fatal("password stage must not issue an authentication cookie")
		}
	}
	var challenge struct {
		Data struct {
			ChallengeToken string `json:"challenge_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(login.Body.Bytes(), &challenge); err != nil ||
		challenge.Data.ChallengeToken == "" {
		t.Fatalf("decode challenge: %v: %s", err, login.Body.String())
	}

	var sessionsDuring int64
	env.DB.Model(&models.UserSession{}).
		Where("user_id = ? AND revoked_at IS NULL", fixtures.Admin.ID).
		Count(&sessionsDuring)
	if sessionsDuring != sessionsBefore {
		t.Fatalf("password stage created a session: before=%d after=%d", sessionsBefore, sessionsDuring)
	}

	code, err := totp.GenerateCode(key.Secret(), time.Now())
	if err != nil {
		t.Fatalf("generate current code: %v", err)
	}
	verified := env.Request(t, http.MethodPost, "/api/auth/two-factor/verify", map[string]string{
		"challenge_token": challenge.Data.ChallengeToken,
		"code":            code,
	}, nil)
	if verified.Code != http.StatusOK {
		t.Fatalf("verify code: %d: %s", verified.Code, verified.Body.String())
	}
	var authCookie *http.Cookie
	for _, cookie := range verified.Result().Cookies() {
		if cookie.Name == middleware.AuthCookieName && cookie.Value != "" {
			authCookie = cookie
		}
	}
	if authCookie == nil {
		t.Fatal("verified login did not issue an authentication cookie")
	}

	replayed := env.Request(t, http.MethodPost, "/api/auth/two-factor/verify", map[string]string{
		"challenge_token": challenge.Data.ChallengeToken,
		"code":            code,
	}, nil)
	if replayed.Code != http.StatusUnauthorized {
		t.Fatalf("expected consumed challenge rejection, got %d: %s", replayed.Code, replayed.Body.String())
	}

	secondLogin := env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
		"email": fixtures.Admin.Email, "password": "correct-horse-battery",
	}, nil)
	var secondChallenge struct {
		Data struct {
			ChallengeToken string `json:"challenge_token"`
		} `json:"data"`
	}
	if secondLogin.Code != http.StatusAccepted ||
		json.Unmarshal(secondLogin.Body.Bytes(), &secondChallenge) != nil {
		t.Fatalf("start second challenge: %d: %s", secondLogin.Code, secondLogin.Body.String())
	}
	reusedCode := env.Request(t, http.MethodPost, "/api/auth/two-factor/verify", map[string]string{
		"challenge_token": secondChallenge.Data.ChallengeToken,
		"code":            code,
	}, nil)
	if reusedCode.Code != http.StatusUnauthorized ||
		!strings.Contains(reusedCode.Body.String(), "invalid_two_factor_code") {
		t.Fatalf("expected TOTP replay rejection, got %d: %s", reusedCode.Code, reusedCode.Body.String())
	}
}

func TestMultipleUsersCanConfirmTOTPEnrollment(t *testing.T) {
	env, fixtures := setupSeed(t)
	users := []models.User{fixtures.Admin, fixtures.Editor}

	for _, user := range users {
		enrollment, err := services.BeginTOTPEnrollment(user.ID, "WalnutCMS Test", user.Email)
		if err != nil {
			t.Fatalf("begin TOTP enrollment for %s: %v", user.Email, err)
		}
		code, err := totp.GenerateCode(enrollment.ManualKey, time.Now())
		if err != nil {
			t.Fatalf("generate TOTP code for %s: %v", user.Email, err)
		}
		recoveryCodes, _, err := services.ConfirmTOTPEnrollment(
			user.ID,
			enrollment.EnrollmentToken,
			code,
			"",
		)
		if err != nil {
			t.Fatalf("confirm TOTP enrollment for %s: %v", user.Email, err)
		}
		if len(recoveryCodes) != services.RecoveryCodeCount {
			t.Fatalf(
				"expected %d recovery codes for %s, got %d",
				services.RecoveryCodeCount,
				user.Email,
				len(recoveryCodes),
			)
		}
	}

	var clearedTokens int64
	if err := env.DB.Model(&models.UserTOTPCredential{}).
		Where("user_id IN ? AND enabled_at IS NOT NULL AND pending_token_hash IS NULL",
			[]string{fixtures.Admin.ID, fixtures.Editor.ID}).
		Count(&clearedTokens).Error; err != nil {
		t.Fatalf("count cleared enrollment tokens: %v", err)
	}
	if clearedTokens != int64(len(users)) {
		t.Fatalf("expected %d nullable cleared enrollment tokens, got %d", len(users), clearedTokens)
	}
}

func TestTwoFactorCompletionFailureRollsBackChallengeAndCode(t *testing.T) {
	env, fixtures := setupSeed(t)
	enrollment, err := services.BeginTOTPEnrollment(
		fixtures.Admin.ID,
		"WalnutCMS Test",
		fixtures.Admin.Email,
	)
	if err != nil {
		t.Fatalf("begin TOTP enrollment: %v", err)
	}
	code, err := totp.GenerateCode(enrollment.ManualKey, time.Now())
	if err != nil {
		t.Fatalf("generate enrollment code: %v", err)
	}
	recoveryCodes, _, err := services.ConfirmTOTPEnrollment(
		fixtures.Admin.ID,
		enrollment.EnrollmentToken,
		code,
		"",
	)
	if err != nil {
		t.Fatalf("confirm TOTP enrollment: %v", err)
	}
	challenge, err := services.CreateTwoFactorLoginChallenge(services.LoginChallengeInput{
		UserID:                 fixtures.Admin.ID,
		CredentialsFingerprint: fixtures.Admin.CredentialsFingerprint(),
		PublicKeyJWK:           `{"kty":"EC"}`,
		PublicKeyThumbprint:    "test-thumbprint",
		DeviceName:             "Test device",
		IPAddress:              "127.0.0.1",
		ResponseMode:           "cookie",
	})
	if err != nil {
		t.Fatalf("create login challenge: %v", err)
	}

	completionErr := errors.New("session issuance failed")
	_, _, err = services.CompleteTwoFactorLoginChallenge(
		challenge.Token,
		recoveryCodes[0],
		func(*gorm.DB, *models.UserLoginChallenge, services.SecondFactorResult) error {
			return completionErr
		},
	)
	if !errors.Is(err, completionErr) {
		t.Fatalf("expected completion failure, got %v", err)
	}

	var storedChallenge models.UserLoginChallenge
	if err := env.DB.First(&storedChallenge, "token_hash IS NOT NULL AND user_id = ?", fixtures.Admin.ID).Error; err != nil {
		t.Fatalf("reload login challenge: %v", err)
	}
	if storedChallenge.ConsumedAt != nil {
		t.Fatal("completion failure consumed the login challenge")
	}
	var unusedRecoveryCodes int64
	if err := env.DB.Model(&models.UserRecoveryCode{}).
		Where("user_id = ? AND used_at IS NULL", fixtures.Admin.ID).
		Count(&unusedRecoveryCodes).Error; err != nil {
		t.Fatalf("count unused recovery codes: %v", err)
	}
	if unusedRecoveryCodes != services.RecoveryCodeCount {
		t.Fatalf(
			"completion failure consumed a recovery code: got %d unused",
			unusedRecoveryCodes,
		)
	}
}

func TestPasswordHashStorage(t *testing.T) {
	env, _ := setupSeed(t)

	store := func(name string, hash *string) error {
		return env.DB.Create(&models.User{
			Email:        name + "@example.com",
			Name:         name,
			PasswordHash: hash,
			Role:         "author",
			IsVerified:   true,
			IsApproved:   true,
			IsActive:     true,
		}).Error
	}
	bcrypt, plaintext := "$2b$12$legacy-hash", "correct-horse-battery"
	if err := store("bcrypt", &bcrypt); err == nil {
		t.Fatal("the database accepted a bcrypt hash")
	}
	if err := store("plaintext", &plaintext); err == nil {
		t.Fatal("the database accepted a plaintext password")
	}
	// A raised cost must not need a schema change.
	stronger := "$argon2id$v=19$m=65536,t=3,p=2$salt$hash"
	if err := store("stronger", &stronger); err != nil {
		t.Fatalf("store a hash with another cost: %v", err)
	}
	if err := store("no-password", nil); err != nil {
		t.Fatalf("store an account without a password: %v", err)
	}
	var account models.User
	if err := env.DB.First(&account, "email = ?", "no-password@example.com").Error; err != nil {
		t.Fatalf("reload the account: %v", err)
	}
	if account.CheckPassword("") || account.CheckPassword("correct-horse-battery") {
		t.Fatal("an account without a password accepted one")
	}
}

func TestRegisterDoesNotRevealExistingAccounts(t *testing.T) {
	env, fixtures := setupSeed(t)
	restoreEmail := admin.SetEmailServiceFactoryForTests(func() admin.EmailAvailability {
		return &fakeEmailService{}
	})
	defer restoreEmail()

	existing := env.Request(t, http.MethodPost, "/api/auth/register", map[string]string{
		"email":    fixtures.Admin.Email,
		"password": "correct-horse-battery",
		"name":     "Duplicate",
	}, nil)
	fresh := env.Request(t, http.MethodPost, "/api/auth/register", map[string]string{
		"email":    "brand-new-register@example.com",
		"password": "correct-horse-battery",
		"name":     "Brand New",
	}, nil)

	if existing.Code != http.StatusAccepted || fresh.Code != http.StatusAccepted {
		t.Fatalf("expected 202 for both paths, got existing=%d fresh=%d", existing.Code, fresh.Code)
	}
	if existing.Body.String() != fresh.Body.String() {
		t.Fatalf("expected identical bodies\nexisting=%s\nfresh=%s", existing.Body.String(), fresh.Body.String())
	}
	assertOpenAPIResponseSchema(t, "RegistrationAccepted", existing.Body.Bytes())
	assertOpenAPIResponseSchema(t, "RegistrationAccepted", fresh.Body.Bytes())
}

func TestRegistrationRequiresAdminApprovalBeforeFirstLogin(t *testing.T) {
	env, fixtures := setupSeed(t)
	restoreEmail := admin.SetEmailServiceFactoryForTests(func() admin.EmailAvailability {
		return &fakeEmailService{}
	})
	defer restoreEmail()
	testsupport.SetSetting(t, "require_email_verification", false)
	testsupport.SetSetting(t, "require_admin_approval", true)

	register := env.Request(t, http.MethodPost, "/api/auth/register", map[string]string{
		"email":    "awaiting-approval@example.com",
		"password": "correct-horse-battery",
		"name":     "Awaiting Approval",
	}, nil)
	if register.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", register.Code, register.Body.String())
	}

	var user models.User
	if err := env.DB.First(&user, "email = ?", "awaiting-approval@example.com").Error; err != nil {
		t.Fatalf("load registered user: %v", err)
	}
	if user.IsApproved {
		t.Fatalf("registration stored an approved account while admin approval is required")
	}

	login := func() *httptest.ResponseRecorder {
		return env.Request(t, http.MethodPost, "/api/auth/login", map[string]string{
			"email":    "awaiting-approval@example.com",
			"password": "correct-horse-battery",
		}, nil)
	}
	if pending := login(); pending.Code != http.StatusUnauthorized {
		t.Fatalf("expected pending account login to fail with 401, got %d: %s", pending.Code, pending.Body.String())
	}

	approve := env.Request(t, http.MethodPut, "/api/admin/users/"+user.ID, map[string]bool{
		"is_approved": true,
	}, &fixtures.Admin)
	if approve.Code != http.StatusOK {
		t.Fatalf("expected approval to succeed, got %d: %s", approve.Code, approve.Body.String())
	}

	if approved := login(); approved.Code != http.StatusOK {
		t.Fatalf("expected approved account login to succeed, got %d: %s", approved.Code, approved.Body.String())
	}
}

func TestPasswordResetLinkFromTheServer(t *testing.T) {
	env, fixtures := setupSeed(t)

	link, expiresAt, err := services.CreatePasswordResetLink(" "+strings.ToUpper(fixtures.SuperAdmin.Email)+" ", "https://cms.example.com/")
	if err != nil {
		t.Fatal(err)
	}
	token, found := strings.CutPrefix(link, "https://cms.example.com/reset-password?token=")
	if !found || !expiresAt.After(time.Now()) {
		t.Fatalf("link = %q, expires %s", link, expiresAt)
	}
	body := map[string]string{"token": token, "password": "replacement-password-123"}
	if response := env.Request(t, http.MethodPost, "/api/auth/reset-password", body, nil); response.Code != http.StatusOK {
		t.Fatalf("first use: %d %s", response.Code, response.Body.String())
	}
	if response := env.Request(t, http.MethodPost, "/api/auth/reset-password", body, nil); response.Code != http.StatusBadRequest {
		t.Fatalf("second use: %d %s", response.Code, response.Body.String())
	}

	if _, _, err := services.CreatePasswordResetLink("nobody@example.com", "https://cms.example.com"); err == nil || !strings.Contains(err.Error(), fixtures.SuperAdmin.Email) {
		t.Fatalf("an unknown address should name the super admins: %v", err)
	}
	if _, _, err := services.CreatePasswordResetLink(fixtures.DisabledUser.Email, "https://cms.example.com"); err == nil || !strings.Contains(err.Error(), "deactivated") {
		t.Fatalf("a deactivated account: %v", err)
	}
	if err := env.DB.Model(&models.User{}).Where("role = ?", models.RoleSuperAdmin).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := services.CreatePasswordResetLink("nobody@example.com", "https://cms.example.com"); err == nil || !strings.Contains(err.Error(), "no active super admin") {
		t.Fatalf("an unknown address without a super admin: %v", err)
	}
}
