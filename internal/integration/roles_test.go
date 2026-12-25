package integration

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/testsupport"

	"github.com/google/uuid"
)

func TestCustomRoleAssignableThroughUserAPI(t *testing.T) {
	env, fixtures := setupSeed(t)

	create := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]interface{}{
		"name":        "Translator",
		"permissions": []string{"content:view", "content:edit"},
	}, &fixtures.SuperAdmin)
	if create.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating role, got %d: %s", create.Code, create.Body.String())
	}

	upd := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.Author.ID, map[string]interface{}{
		"role": "translator",
	}, &fixtures.SuperAdmin)
	if upd.Code != http.StatusOK {
		t.Fatalf("expected 200 assigning custom role to user, got %d: %s", upd.Code, upd.Body.String())
	}

	siteRole := env.Request(t, http.MethodPost, "/api/admin/users/"+fixtures.Author.ID+"/sites", map[string]interface{}{
		"site_id": "site-1",
		"role":    "translator",
	}, &fixtures.SuperAdmin)
	if siteRole.Code != http.StatusOK && siteRole.Code != http.StatusCreated {
		t.Fatalf("expected success assigning custom site role, got %d: %s", siteRole.Code, siteRole.Body.String())
	}

	bad := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.Author.ID, map[string]interface{}{
		"role": "not_a_real_role",
	}, &fixtures.SuperAdmin)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown role, got %d: %s", bad.Code, bad.Body.String())
	}
}

func TestPermissionCacheRefreshesChangesFromAnotherReplica(t *testing.T) {
	env, _ := setupSeed(t)
	now := time.Now().UTC()
	restoreClock := middleware.SetPermissionCacheClockForTests(func() time.Time { return now })
	defer restoreClock()

	if !middleware.HasPermission(string(middleware.RoleEditor), middleware.PermViewContent) {
		t.Fatal("expected editor permission to be loaded into the local cache")
	}

	var editor models.Role
	if err := env.DB.Where("key = ?", string(middleware.RoleEditor)).First(&editor).Error; err != nil {
		t.Fatalf("load editor role: %v", err)
	}
	if err := env.DB.Where("role_id = ? AND permission = ?", editor.ID, string(middleware.PermViewContent)).
		Delete(&models.RolePermission{}).Error; err != nil {
		t.Fatalf("simulate permission revocation on another replica: %v", err)
	}

	if !middleware.HasPermission(string(middleware.RoleEditor), middleware.PermViewContent) {
		t.Fatal("expected the unexpired process-local cache to remain populated")
	}
	now = now.Add(time.Minute)
	if middleware.HasPermission(string(middleware.RoleEditor), middleware.PermViewContent) {
		t.Fatal("expected bounded cache refresh to observe the remote revocation")
	}
}

func TestRoleAssignmentBlocksPrivilegeEscalation(t *testing.T) {
	env, fixtures := setupSeed(t)

	// A user-manager role: can manage users and assign roles, but has no content
	// permissions.
	if c := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]interface{}{
		"name":        "User Manager",
		"permissions": []string{"users:view", "users:manage", "users:assign_roles"},
	}, &fixtures.SuperAdmin); c.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating usermgr role, got %d: %s", c.Code, c.Body.String())
	}
	// A weaker view-only role whose permissions are a subset of user-manager's.
	if c := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]interface{}{
		"name":        "User Viewer",
		"permissions": []string{"users:view"},
	}, &fixtures.SuperAdmin); c.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating viewonly role, got %d: %s", c.Code, c.Body.String())
	}

	manager := models.User{
		ID:         uuid.NewString(),
		Email:      "usermgr@example.com",
		Name:       "User Manager",
		Role:       "user_manager",
		IsVerified: true,
		IsApproved: true,
		IsActive:   true,
	}
	if err := manager.SetPassword("correct-horse-battery"); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if err := env.DB.Create(&manager).Error; err != nil {
		t.Fatalf("create manager: %v", err)
	}

	// Escalation attempt: assign 'editor' (which has content perms the manager
	// lacks) — must be rejected even though the manager has users:manage.
	esc := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.Author.ID, map[string]interface{}{
		"role": "editor",
	}, &manager)
	if esc.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for escalation, got %d: %s", esc.Code, esc.Body.String())
	}

	ok := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.Author.ID, map[string]interface{}{
		"role": "user_viewer",
	}, &manager)
	if ok.Code != http.StatusOK {
		t.Fatalf("expected 200 assigning subset role, got %d: %s", ok.Code, ok.Body.String())
	}

	// A user manager without users:assign_roles may not assign even a subset role.
	if c := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]interface{}{
		"name":        "User Operator",
		"permissions": []string{"users:view", "users:manage"},
	}, &fixtures.SuperAdmin); c.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating operator role, got %d: %s", c.Code, c.Body.String())
	}
	operator := models.User{
		ID:         uuid.NewString(),
		Email:      "operator@example.com",
		Name:       "User Operator",
		Role:       "user_operator",
		IsVerified: true,
		IsApproved: true,
		IsActive:   true,
	}
	if err := operator.SetPassword("correct-horse-battery"); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if err := env.DB.Create(&operator).Error; err != nil {
		t.Fatalf("create operator: %v", err)
	}
	noAssign := env.Request(t, http.MethodPut, "/api/admin/users/"+fixtures.Author.ID, map[string]interface{}{
		"role": "user_operator",
	}, &operator)
	if noAssign.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without users:assign_roles, got %d: %s", noAssign.Code, noAssign.Body.String())
	}
}

func TestRoleDefinitionBlocksPrivilegeEscalation(t *testing.T) {
	env, fixtures := setupSeed(t)

	if c := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]interface{}{
		"name":        "User Manager",
		"permissions": []string{"users:view", "users:manage", "users:assign_roles"},
	}, &fixtures.SuperAdmin); c.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating user manager role, got %d: %s", c.Code, c.Body.String())
	}

	manager := models.User{
		ID:         uuid.NewString(),
		Email:      "role-definition-manager@example.com",
		Name:       "Role Definition Manager",
		Role:       "user_manager",
		IsVerified: true,
		IsApproved: true,
		IsActive:   true,
	}
	if err := manager.SetPassword("correct-horse-battery"); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if err := env.DB.Create(&manager).Error; err != nil {
		t.Fatalf("create manager: %v", err)
	}

	escalatedCreate := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]interface{}{
		"name":        "Escalated Role",
		"permissions": []string{"users:view", "settings:manage"},
	}, &manager)
	if escalatedCreate.Code != http.StatusForbidden {
		t.Fatalf("expected 403 creating role with permissions outside actor subset, got %d: %s", escalatedCreate.Code, escalatedCreate.Body.String())
	}

	subsetCreate := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]interface{}{
		"name":        "Subset Role",
		"permissions": []string{"users:view"},
	}, &manager)
	if subsetCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating subset role, got %d: %s", subsetCreate.Code, subsetCreate.Body.String())
	}

	escalatedUpdate := env.Request(t, http.MethodPut, "/api/admin/roles/subset_role", map[string]interface{}{
		"name":        "Subset Role",
		"permissions": []string{"users:view", "settings:manage"},
	}, &manager)
	if escalatedUpdate.Code != http.StatusForbidden {
		t.Fatalf("expected 403 updating role with permissions outside actor subset, got %d: %s", escalatedUpdate.Code, escalatedUpdate.Body.String())
	}

	systemRoleUpdate := env.Request(t, http.MethodPut, "/api/admin/roles/editor", map[string]interface{}{
		"name":        "Editor",
		"permissions": []string{"users:view"},
	}, &manager)
	if systemRoleUpdate.Code != http.StatusForbidden {
		t.Fatalf("expected 403 modifying a role outside actor authority, got %d: %s", systemRoleUpdate.Code, systemRoleUpdate.Body.String())
	}
}

func TestSystemRoleEditsSurviveReseed(t *testing.T) {
	env, fixtures := setupSeed(t)

	upd := env.Request(t, http.MethodPut, "/api/admin/roles/editor", map[string]interface{}{
		"name":        "Editor",
		"permissions": []string{"content:view"},
	}, &fixtures.SuperAdmin)
	if upd.Code != http.StatusOK {
		t.Fatalf("expected 200 editing editor role, got %d: %s", upd.Code, upd.Body.String())
	}

	// Simulate a reboot: EnsureSystemRoles runs at startup. It must NOT clobber
	// the edit (create-only for existing roles).
	if err := middleware.EnsureSystemRoles(env.DB); err != nil {
		t.Fatalf("ensure system roles: %v", err)
	}

	list := env.Request(t, http.MethodGet, "/api/admin/roles", nil, &fixtures.SuperAdmin)
	var payload struct {
		Data struct {
			Roles []struct {
				Key         string   `json:"key"`
				Permissions []string `json:"permissions"`
			} `json:"roles"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, list, &payload)

	var editorPerms []string
	for _, role := range payload.Data.Roles {
		if role.Key == "editor" {
			editorPerms = role.Permissions
		}
	}
	if len(editorPerms) != 1 || editorPerms[0] != "content:view" {
		t.Fatalf("expected editor edit to persist as [content:view], got %v", editorPerms)
	}

	// super_admin is always reconciled to the full catalog on reseed.
	if !middleware.HasPermission("super_admin", middleware.PermManageSettings) {
		t.Fatalf("expected super_admin to retain full permissions after reseed")
	}
}

func TestEnsureSystemRolesPrunesStaleAndPreservesRoleEdits(t *testing.T) {
	env, _ := setupSeed(t)

	var editor models.Role
	if err := env.DB.Where("key = ?", string(middleware.RoleEditor)).First(&editor).Error; err != nil {
		t.Fatalf("load editor role: %v", err)
	}
	if err := env.DB.Create(&models.RolePermission{
		RoleID:     editor.ID,
		Permission: "posts:view",
	}).Error; err != nil {
		t.Fatalf("insert stale permission: %v", err)
	}
	if err := env.DB.Where("role_id = ? AND permission = ?", editor.ID, string(middleware.PermViewOwnAudit)).
		Delete(&models.RolePermission{}).Error; err != nil {
		t.Fatalf("remove audit default: %v", err)
	}

	if err := middleware.EnsureSystemRoles(env.DB); err != nil {
		t.Fatalf("ensure system roles: %v", err)
	}

	var staleCount int64
	if err := env.DB.Model(&models.RolePermission{}).
		Where("permission = ?", "posts:view").
		Count(&staleCount).Error; err != nil {
		t.Fatalf("count stale permissions: %v", err)
	}
	if staleCount != 0 {
		t.Fatalf("expected stale posts:view grants to be pruned, got %d", staleCount)
	}
	if middleware.HasPermission(string(middleware.RoleEditor), middleware.PermViewOwnAudit) {
		t.Fatal("expected editor audit permission removal to survive reseed")
	}
	if middleware.HasPermission(string(middleware.RoleEditor), middleware.PermViewAllAudit) {
		t.Fatal("expected editor not to receive audit:view_all")
	}
	if !middleware.HasPermission(string(middleware.RoleAdmin), middleware.PermViewAllAudit) {
		t.Fatal("expected admin to hold audit:view_all")
	}
}

func TestRolesCRUDAndEnforcement(t *testing.T) {
	env, fixtures := setupSeed(t)

	list := env.Request(t, http.MethodGet, "/api/admin/roles", nil, &fixtures.SuperAdmin)
	if list.Code != http.StatusOK {
		t.Fatalf("expected 200 listing roles, got %d: %s", list.Code, list.Body.String())
	}
	body := list.Body.String()
	if !strings.Contains(body, `"key":"super_admin"`) || !strings.Contains(body, "permission_catalog") || !strings.Contains(body, "users:assign_roles") {
		t.Fatalf("unexpected roles list payload: %s", body)
	}

	if forbidden := env.Request(t, http.MethodGet, "/api/admin/roles", nil, &fixtures.Editor); forbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for editor listing roles, got %d", forbidden.Code)
	}

	if locked := env.Request(t, http.MethodPut, "/api/admin/roles/super_admin", map[string]interface{}{
		"permissions": []string{"users:view"},
	}, &fixtures.SuperAdmin); locked.Code != http.StatusForbidden {
		t.Fatalf("expected 403 editing super_admin, got %d: %s", locked.Code, locked.Body.String())
	}

	create := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]interface{}{
		"name":        "User Manager",
		"description": "Can view users only",
		"permissions": []string{"users:view"},
	}, &fixtures.SuperAdmin)
	if create.Code != http.StatusCreated || !strings.Contains(create.Body.String(), `"key":"user_manager"`) {
		t.Fatalf("expected 201 with key user_manager, got %d: %s", create.Code, create.Body.String())
	}

	if bad := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]interface{}{
		"name":        "Bogus",
		"permissions": []string{"does:not_exist"},
	}, &fixtures.SuperAdmin); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown permission, got %d", bad.Code)
	}

	// A user holding the custom role is accepted (CHECK constraint dropped) and the
	// permission cache reflects the new role immediately.
	managerID := uuid.NewString()
	manager := models.User{
		ID:         managerID,
		Email:      "manager@example.com",
		Name:       "Manager",
		Role:       "user_manager",
		IsVerified: true,
		IsApproved: true,
		IsActive:   true,
	}
	if err := manager.SetPassword("correct-horse-battery"); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if err := env.DB.Create(&manager).Error; err != nil {
		t.Fatalf("create manager user: %v", err)
	}

	// The custom role grants users:view, so the user can list users and read the
	// role catalogue (needed to populate role pickers)...
	if ok := env.Request(t, http.MethodGet, "/api/admin/users", nil, &manager); ok.Code != http.StatusOK {
		t.Fatalf("expected 200 for user_manager listing users, got %d: %s", ok.Code, ok.Body.String())
	}
	if ok := env.Request(t, http.MethodGet, "/api/admin/roles", nil, &manager); ok.Code != http.StatusOK {
		t.Fatalf("expected 200 for user_manager listing roles, got %d: %s", ok.Code, ok.Body.String())
	}
	// ...but it lacks users:assign_roles, so it cannot create or edit role
	// definitions.
	if forbidden := env.Request(t, http.MethodPost, "/api/admin/roles", map[string]interface{}{
		"name": "Sneaky", "permissions": []string{"users:view"},
	}, &manager); forbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for user_manager creating a role, got %d: %s", forbidden.Code, forbidden.Body.String())
	}

	// The role is in use, so deletion is refused until the user is removed.
	if conflict := env.Request(t, http.MethodDelete, "/api/admin/roles/user_manager", nil, &fixtures.SuperAdmin); conflict.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting in-use role, got %d: %s", conflict.Code, conflict.Body.String())
	}

	if err := env.DB.Delete(&manager).Error; err != nil {
		t.Fatalf("delete manager user: %v", err)
	}

	if del := env.Request(t, http.MethodDelete, "/api/admin/roles/user_manager", nil, &fixtures.SuperAdmin); del.Code != http.StatusNoContent {
		t.Fatalf("expected 204 deleting role, got %d: %s", del.Code, del.Body.String())
	}
}
