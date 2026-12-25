package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestInstanceSetupTokenLifecycle(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	status, err := services.GetInstanceSetupStatus(env.DB, time.Now())
	if err != nil {
		t.Fatalf("get initial setup status: %v", err)
	}
	if status.State != services.InstanceSetupTokenRequired {
		t.Fatalf("expected token_required, got %s", status.State)
	}

	stored, raw, err := services.CreateInstanceSetupToken(env.DB, time.Hour, false)
	if err != nil {
		t.Fatalf("create setup token: %v", err)
	}
	if !strings.HasPrefix(raw, services.SetupTokenPrefix) {
		t.Fatalf("setup token has unexpected prefix")
	}
	hash := sha256.Sum256([]byte(raw))
	if stored.TokenHash != hex.EncodeToString(hash[:]) || stored.TokenHash == raw {
		t.Fatalf("setup token was not stored as its SHA-256 hash")
	}
	if _, _, err := services.CreateInstanceSetupToken(env.DB, time.Hour, false); !errors.Is(err, services.ErrActiveSetupTokenExists) {
		t.Fatalf("expected active token conflict, got %v", err)
	}

	status, err = services.GetInstanceSetupStatus(env.DB, time.Now())
	if err != nil {
		t.Fatalf("get claim-ready status: %v", err)
	}
	if status.State != services.InstanceSetupClaimReady || status.TokenExpiresAt == nil {
		t.Fatalf("expected claim_ready with expiry, got %#v", status)
	}

	_, rotatedRaw, err := services.CreateInstanceSetupToken(env.DB, time.Hour, true)
	if err != nil {
		t.Fatalf("rotate setup token: %v", err)
	}
	oldUser := setupTestUser(t, "old-token@example.com")
	if err := services.ClaimInstanceSetupToken(env.DB, raw, oldUser, nil); !errors.Is(err, services.ErrInvalidSetupToken) {
		t.Fatalf("expected rotated token to be rejected, got %v", err)
	}

	owner := setupTestUser(t, "owner@example.com")
	if err := services.ClaimInstanceSetupToken(env.DB, rotatedRaw, owner, nil); err != nil {
		t.Fatalf("claim setup token: %v", err)
	}
	if owner.Role != string(models.RoleSuperAdmin) || !owner.IsVerified || !owner.IsApproved || !owner.IsActive {
		t.Fatalf("first owner does not have the required account state: %#v", owner)
	}

	status, err = services.GetInstanceSetupStatus(env.DB, time.Now())
	if err != nil {
		t.Fatalf("get initialized status: %v", err)
	}
	if status.State != services.InstanceSetupInitialized || status.TokenExpiresAt != nil {
		t.Fatalf("expected initialized without token metadata, got %#v", status)
	}
	if _, _, err := services.CreateInstanceSetupToken(env.DB, time.Hour, true); !errors.Is(err, services.ErrInstanceAlreadyInitialized) {
		t.Fatalf("expected initialized instance to reject token creation, got %v", err)
	}
}

func TestInstanceSetupTokenCanOnlyBeClaimedOnceConcurrently(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)
	_, raw, err := services.CreateInstanceSetupToken(env.DB, time.Hour, false)
	if err != nil {
		t.Fatalf("create setup token: %v", err)
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	users := []*models.User{
		setupTestUser(t, "owner-a@example.com"),
		setupTestUser(t, "owner-b@example.com"),
	}
	for _, user := range users {
		wg.Add(1)
		go func(user *models.User) {
			defer wg.Done()
			<-start
			results <- services.ClaimInstanceSetupToken(env.DB, raw, user, nil)
		}(user)
	}
	close(start)
	wg.Wait()
	close(results)

	var successes int
	for claimErr := range results {
		if claimErr == nil {
			successes++
			continue
		}
		if !errors.Is(claimErr, services.ErrInstanceAlreadyInitialized) && !errors.Is(claimErr, services.ErrInvalidSetupToken) {
			t.Fatalf("unexpected concurrent claim error: %v", claimErr)
		}
	}
	if successes != 1 {
		t.Fatalf("expected one successful claim, got %d", successes)
	}
	var userCount int64
	if err := env.DB.Model(&models.User{}).Count(&userCount).Error; err != nil {
		t.Fatalf("count users: %v", err)
	}
	if userCount != 1 {
		t.Fatalf("expected one first owner, got %d", userCount)
	}
}

func TestExpiredInstanceSetupTokenIsRejected(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)
	token, raw, err := services.CreateInstanceSetupToken(env.DB, time.Hour, false)
	if err != nil {
		t.Fatalf("create setup token: %v", err)
	}
	if err := env.DB.Model(token).Update("expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatalf("expire setup token: %v", err)
	}
	if err := services.ClaimInstanceSetupToken(env.DB, raw, setupTestUser(t, "late@example.com"), nil); !errors.Is(err, services.ErrInvalidSetupToken) {
		t.Fatalf("expected expired token rejection, got %v", err)
	}
}

func TestInstanceSetupHTTPClaimCreatesDeviceSession(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	status := env.Request(t, http.MethodGet, "/api/setup/status", nil, nil)
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"state":"token_required"`) {
		t.Fatalf("expected token-required status, got %d: %s", status.Code, status.Body.String())
	}
	_, raw, err := services.CreateInstanceSetupToken(env.DB, time.Hour, false)
	if err != nil {
		t.Fatalf("create setup token: %v", err)
	}
	device := testsupport.NewTestDeviceKey(t)
	claim := env.Request(t, http.MethodPost, "/api/setup/claim", map[string]interface{}{
		"token": raw, "email": "http-owner@example.com", "password": "correct-horse-battery", "name": "HTTP Owner",
		"device_name": "integration test", "device_public_key": json.RawMessage(device.PublicJWK),
	}, nil)
	if claim.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", claim.Code, claim.Body.String())
	}
	if len(claim.Result().Cookies()) == 0 {
		t.Fatalf("expected setup claim to create an authentication cookie")
	}
	var sessions int64
	if err := env.DB.Model(&models.UserSession{}).Count(&sessions).Error; err != nil {
		t.Fatalf("count setup sessions: %v", err)
	}
	if sessions != 1 {
		t.Fatalf("expected one device session, got %d", sessions)
	}

	replayed := env.Request(t, http.MethodPost, "/api/setup/claim", map[string]interface{}{
		"token": raw, "email": "attacker@example.com", "password": "correct-horse-battery",
		"device_public_key": json.RawMessage(device.PublicJWK),
	}, nil)
	if replayed.Code != http.StatusConflict || !strings.Contains(replayed.Body.String(), "already_initialized") {
		t.Fatalf("expected initialized conflict, got %d: %s", replayed.Code, replayed.Body.String())
	}
}

func TestInstanceSetupHTTPVerifyDoesNotConsumeToken(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	stored, raw, err := services.CreateInstanceSetupToken(env.DB, time.Hour, false)
	if err != nil {
		t.Fatalf("create setup token: %v", err)
	}

	for _, token := range []string{"not-a-setup-token", services.SetupTokenPrefix + "wrong"} {
		rejected := env.Request(t, http.MethodPost, "/api/setup/token/verify", map[string]interface{}{"token": token}, nil)
		if rejected.Code != http.StatusUnauthorized || !strings.Contains(rejected.Body.String(), "invalid_or_expired_setup_token") {
			t.Fatalf("expected %q to be rejected, got %d: %s", token, rejected.Code, rejected.Body.String())
		}
	}

	accepted := env.Request(t, http.MethodPost, "/api/setup/token/verify", map[string]interface{}{"token": raw}, nil)
	if accepted.Code != http.StatusOK || !strings.Contains(accepted.Body.String(), `"valid":true`) {
		t.Fatalf("expected the active token to verify, got %d: %s", accepted.Code, accepted.Body.String())
	}
	var token models.InstanceSetupToken
	if err := env.DB.First(&token, "id = ?", stored.ID).Error; err != nil {
		t.Fatalf("reload setup token: %v", err)
	}
	if token.UsedAt != nil || token.RevokedAt != nil {
		t.Fatalf("verifying must not consume or revoke the token: %#v", token)
	}

	if err := env.DB.Model(stored).Update("expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatalf("expire setup token: %v", err)
	}
	if err := services.VerifyInstanceSetupToken(env.DB, raw, time.Now()); !errors.Is(err, services.ErrInvalidSetupToken) {
		t.Fatalf("expected expired token rejection, got %v", err)
	}

	if err := env.DB.Create(setupTestUser(t, "existing@example.com")).Error; err != nil {
		t.Fatalf("create existing user: %v", err)
	}
	initialized := env.Request(t, http.MethodPost, "/api/setup/token/verify", map[string]interface{}{"token": raw}, nil)
	if initialized.Code != http.StatusConflict || !strings.Contains(initialized.Body.String(), "already_initialized") {
		t.Fatalf("expected initialized conflict, got %d: %s", initialized.Code, initialized.Body.String())
	}
}

func setupTestUser(t *testing.T, email string) *models.User {
	t.Helper()
	user := &models.User{Email: email, Name: "Owner"}
	if err := user.SetPassword("correct-horse-battery"); err != nil {
		t.Fatalf("set setup owner password: %v", err)
	}
	return user
}
