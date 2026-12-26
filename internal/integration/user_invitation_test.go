package integration

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

type createdUser struct {
	ID             string `json:"id"`
	InvitationSent bool   `json:"invitation_sent"`
}

func createUserAs(t *testing.T, env *testsupport.TestEnv, actor *models.User, body map[string]string) createdUser {
	t.Helper()
	response := env.Request(t, http.MethodPost, "/api/admin/users", body, actor)
	if response.Code != http.StatusCreated {
		t.Fatalf("create user: %d %s", response.Code, response.Body.String())
	}
	var payload struct {
		Data createdUser `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode created user: %v", err)
	}
	return payload.Data
}

func resetPasswordStatus(t *testing.T, env *testsupport.TestEnv, token, password string) int {
	t.Helper()
	return env.Request(t, http.MethodPost, "/api/auth/reset-password", map[string]string{"token": token, "password": password}, nil).Code
}

func TestCreatedUserSetsPasswordThroughInvitation(t *testing.T) {
	env, fixtures := setupSeed(t)
	useConfiguredEmail(t)

	created := createUserAs(t, env, &fixtures.SuperAdmin, map[string]string{
		"email": "invited@example.com", "name": "Invited", "role": "editor", "site_id": fixtures.Site.ID,
	})
	if !created.InvitationSent {
		t.Fatal("expected the response to report the invitation")
	}
	message := singleDeliveredEmail(t, env, "invited@example.com")
	if message.Subject != "You've Been Invited to "+fixtures.Site.Name {
		t.Fatalf("unexpected subject %q", message.Subject)
	}
	first := emailToken(t, message)

	invite := func() int {
		t.Helper()
		return env.Request(t, http.MethodPost, "/api/admin/users/"+created.ID+"/invitation", nil, &fixtures.SuperAdmin).Code
	}
	if code := invite(); code != http.StatusOK {
		t.Fatalf("resend invitation: %d", code)
	}
	second := emailToken(t, singleDeliveredEmail(t, env, "invited@example.com"))
	if code := resetPasswordStatus(t, env, first, "correct-horse-battery-first"); code != http.StatusBadRequest {
		t.Fatalf("expected the replaced link to stop working, got %d", code)
	}
	if code := resetPasswordStatus(t, env, second, "correct-horse-battery-second"); code != http.StatusOK {
		t.Fatalf("accept invitation: %d", code)
	}

	var user models.User
	if err := env.DB.First(&user, "id = ?", created.ID).Error; err != nil {
		t.Fatalf("load user: %v", err)
	}
	if user.MustChangePassword || !user.CheckPassword("correct-horse-battery-second") {
		t.Fatalf("expected the invited user to own their password, got %+v", user)
	}
	if code := invite(); code != http.StatusConflict {
		t.Fatalf("expected no invitation after the password is set, got %d", code)
	}
}

func TestInvitationsNeedEmailAndPermission(t *testing.T) {
	env, fixtures := setupSeed(t)
	body := map[string]string{"email": "manual@example.com", "name": "Manual", "role": "editor", "site_id": fixtures.Site.ID}

	if response := env.Request(t, http.MethodPost, "/api/admin/users", body, &fixtures.SuperAdmin); response.Code != http.StatusBadRequest {
		t.Fatalf("expected a password to be required without email, got %d", response.Code)
	}
	body["password"] = "correct-horse-battery"
	created := createUserAs(t, env, &fixtures.SuperAdmin, body)
	if created.InvitationSent {
		t.Fatal("reported an invitation without email")
	}
	path := "/api/admin/users/" + created.ID + "/invitation"
	if response := env.Request(t, http.MethodPost, path, nil, &fixtures.SuperAdmin); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 without email, got %d", response.Code)
	}
	if sent := deliverQueuedEmails(t, env); len(sent) != 0 {
		t.Fatalf("expected no email, got %#v", sent)
	}

	useConfiguredEmail(t)
	if response := env.Request(t, http.MethodPost, path, nil, &fixtures.Editor); response.Code != http.StatusForbidden {
		t.Fatalf("expected an editor to be refused, got %d", response.Code)
	}
	// A user created before email was set up can still be invited.
	if response := env.Request(t, http.MethodPost, path, nil, &fixtures.SuperAdmin); response.Code != http.StatusOK {
		t.Fatalf("invite existing user: %d %s", response.Code, response.Body.String())
	}
	singleDeliveredEmail(t, env, "manual@example.com")

	if err := env.DB.Model(&models.User{}).Where("id = ?", created.ID).Update("is_active", false).Error; err != nil {
		t.Fatalf("disable user: %v", err)
	}
	if response := env.Request(t, http.MethodPost, path, nil, &fixtures.SuperAdmin); response.Code != http.StatusConflict {
		t.Fatalf("expected a disabled user not to be invited, got %d", response.Code)
	}
}

func TestInvitedSuperAdminWithoutPasswordIsNotUsable(t *testing.T) {
	env, fixtures := setupSeed(t)
	useConfiguredEmail(t)

	createUserAs(t, env, &fixtures.SuperAdmin, map[string]string{
		"email": "owner@example.com", "name": "Owner", "role": string(models.RoleSuperAdmin),
	})
	message := singleDeliveredEmail(t, env, "owner@example.com")
	if message.Subject != "You've Been Invited to WalnutCMS" {
		t.Fatalf("expected the instance name in the subject, got %q", message.Subject)
	}

	demote := func() int {
		t.Helper()
		return env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.SuperAdmin.ID, map[string]string{"role": "admin"}, &fixtures.SuperAdmin).Code
	}
	if code := demote(); code != http.StatusForbidden {
		t.Fatalf("expected the only super admin with a password to be protected, got %d", code)
	}
	if code := resetPasswordStatus(t, env, emailToken(t, message), "correct-horse-battery-owner"); code != http.StatusOK {
		t.Fatalf("accept invitation: %d", code)
	}
	if code := demote(); code != http.StatusOK {
		t.Fatalf("expected demotion once another super admin can sign in, got %d", code)
	}
}

func TestAddingUserToSiteQueuesOneAccessEmail(t *testing.T) {
	env, fixtures := setupSeed(t)
	useConfiguredEmail(t)

	for _, role := range []string{"editor", "author"} {
		if code, body := assignSite(t, env, &fixtures.SuperAdmin, fixtures.Editor.ID, fixtures.SecondarySite.ID, role); code != http.StatusOK {
			t.Fatalf("assign site as %s: %d %s", role, code, body)
		}
	}
	message := singleDeliveredEmail(t, env, fixtures.Editor.Email)
	if message.Subject != "You Now Have Access to "+fixtures.SecondarySite.Name || !strings.HasSuffix(emailLink(t, message), "/login") {
		t.Fatalf("unexpected access email %#v", message)
	}

	if code, body := assignSite(t, env, &fixtures.SuperAdmin, fixtures.DisabledUser.ID, fixtures.SecondarySite.ID, "editor"); code != http.StatusOK {
		t.Fatalf("assign disabled user: %d %s", code, body)
	}
	if sent := deliverQueuedEmails(t, env); len(sent) != 0 {
		t.Fatalf("expected no email to a disabled account, got %#v", sent)
	}
}

func TestPasswordResetLinkStopsWorkingAfterPasswordChange(t *testing.T) {
	env, fixtures := setupSeed(t)
	_, token, err := services.CreatePasswordResetToken(fixtures.Author.ID)
	if err != nil {
		t.Fatalf("create reset token: %v", err)
	}
	change := env.Request(t, http.MethodPost, "/api/auth/change-password", map[string]string{
		"current_password": "correct-horse-battery", "new_password": "correct-horse-battery-changed",
	}, &fixtures.Author)
	if change.Code != http.StatusOK {
		t.Fatalf("change password: %d %s", change.Code, change.Body.String())
	}
	if code := resetPasswordStatus(t, env, token, "correct-horse-battery-stolen"); code != http.StatusBadRequest {
		t.Fatalf("expected the older link to stop working, got %d", code)
	}
}
