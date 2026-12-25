package integration

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func assignSite(t *testing.T, env *testsupport.TestEnv, actor *models.User, userID string, siteID string, role string) (int, string) {
	t.Helper()
	response := env.Request(t, http.MethodPost, "/api/admin/users/"+userID+"/sites", map[string]string{
		"site_id": siteID,
		"role":    role,
	}, actor)
	return response.Code, response.Body.String()
}

func requireSingleSiteLimit(t *testing.T, action string, code int, body string) {
	t.Helper()
	if code != http.StatusConflict || !strings.Contains(body, `"code":"single_site_limit"`) {
		t.Fatalf("expected %s to be blocked by single_site_limit, got %d: %s", action, code, body)
	}
}

func TestOneSitePerPersonLimitsNewAssignments(t *testing.T) {
	env, fixtures := setupSeed(t)
	super := &fixtures.SuperAdmin

	testsupport.SetSetting(t, "restrict_users_to_single_site", true)

	code, body := assignSite(t, env, super, fixtures.Editor.ID, fixtures.SecondarySite.ID, string(models.RoleEditor))
	requireSingleSiteLimit(t, "adding a second site to an editor", code, body)

	if code, body := assignSite(t, env, super, fixtures.Editor.ID, fixtures.Site.ID, string(models.RoleAuthor)); code != http.StatusOK {
		t.Fatalf("expected changing the role on an existing membership to succeed, got %d: %s", code, body)
	}
	// The author already belonged to two sites before the setting was turned on.
	if code, body := assignSite(t, env, super, fixtures.Author.ID, fixtures.SecondarySite.ID, string(models.RoleEditor)); code != http.StatusOK {
		t.Fatalf("expected existing memberships to stay editable, got %d: %s", code, body)
	}

	if code, body := assignSite(t, env, super, fixtures.Admin.ID, fixtures.SecondarySite.ID, string(models.RoleAdmin)); code != http.StatusOK {
		t.Fatalf("expected an admin to join a second site, got %d: %s", code, body)
	}
	demote := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.Admin.ID, map[string]string{
		"role": string(models.RoleEditor),
	}, super)
	requireSingleSiteLimit(t, "demoting a multi-site admin", demote.Code, demote.Body.String())

	testsupport.SetSetting(t, "restrict_users_to_single_site", false)
	if code, body := assignSite(t, env, super, fixtures.Editor.ID, fixtures.SecondarySite.ID, string(models.RoleEditor)); code != http.StatusOK {
		t.Fatalf("expected assignment to succeed with the setting off, got %d: %s", code, body)
	}
}

func TestOneSitePerPersonHoldsUnderConcurrentAssignments(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "restrict_users_to_single_site", true)

	user := models.User{
		Email: "unassigned@example.com", Name: "Unassigned", Role: string(models.RoleAuthor),
		IsVerified: true, IsApproved: true, IsActive: true,
	}
	if err := user.SetPassword("correct-horse-battery"); err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	siteIDs := []string{fixtures.Site.ID, fixtures.SecondarySite.ID}
	codes := make([]int, len(siteIDs))
	var wg sync.WaitGroup
	for index, siteID := range siteIDs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[index], _ = assignSite(t, env, &fixtures.SuperAdmin, user.ID, siteID, string(models.RoleAuthor))
		}()
	}
	wg.Wait()

	var memberships int64
	if err := env.DB.Model(&models.UserSite{}).Where("user_id = ?", user.ID).Count(&memberships).Error; err != nil {
		t.Fatalf("count memberships: %v", err)
	}
	if memberships != 1 {
		t.Fatalf("expected exactly one membership after concurrent assignments, got %d (responses %v)", memberships, codes)
	}
	if !((codes[0] == http.StatusOK && codes[1] == http.StatusConflict) || (codes[0] == http.StatusConflict && codes[1] == http.StatusOK)) {
		t.Fatalf("expected one assignment to succeed and one to conflict, got %v", codes)
	}
}

// Another replica may enable the limit after this process cached the
// settings. Membership checks read the committed value through their
// transaction, so a stale cache cannot admit a second site.
func TestOneSitePerPersonIgnoresStaleSettingsCache(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, "restrict_users_to_single_site", false)

	enabled := models.Setting{Key: "restrict_users_to_single_site", Value: models.JSONValue{Data: true}}
	if err := env.DB.Save(&enabled).Error; err != nil {
		t.Fatalf("enable setting without refreshing the cache: %v", err)
	}

	code, body := assignSite(t, env, &fixtures.SuperAdmin, fixtures.Editor.ID, fixtures.SecondarySite.ID, string(models.RoleEditor))
	requireSingleSiteLimit(t, "adding a second site with a stale settings cache", code, body)
}
