package middleware

import (
	"errors"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/models"
)

type Permission string

const (
	PermViewContentTypes   Permission = "content_types:view"
	PermManageContentTypes Permission = "content_types:manage"

	PermViewContent    Permission = "content:view"
	PermCreateContent  Permission = "content:create"
	PermEditContent    Permission = "content:edit"
	PermDeleteContent  Permission = "content:delete"
	PermPublishContent Permission = "content:publish"
	PermArchiveContent Permission = "content:archive"
	// PermDeleteUsedContent allows deleting an entry that other entries point
	// at. It adds to PermDeleteContent and grants nothing by itself.
	PermDeleteUsedContent Permission = "content:delete_in_use"

	PermViewTaxonomies   Permission = "taxonomies:view"
	PermManageTaxonomies Permission = "taxonomies:manage"

	PermViewWorkflows   Permission = "workflows:view"
	PermManageWorkflows Permission = "workflows:manage"

	PermViewAssets   Permission = "assets:view"
	PermUploadAssets Permission = "assets:upload"
	PermDeleteAssets Permission = "assets:delete"
	// PermDeleteUsedAssets allows deleting an asset that content uses. It adds
	// to PermDeleteAssets and grants nothing by itself.
	PermDeleteUsedAssets Permission = "assets:delete_in_use"

	PermViewUsers   Permission = "users:view"
	PermManageUsers Permission = "users:manage"
	PermAssignRoles Permission = "users:assign_roles"

	PermViewSites   Permission = "sites:view"
	PermManageSites Permission = "sites:manage"

	PermViewSettings   Permission = "settings:view"
	PermManageSettings Permission = "settings:manage"

	PermViewForms   Permission = "forms:view"
	PermManageForms Permission = "forms:manage"

	PermViewWebhooks         Permission = "webhooks:view"
	PermManageWebhooks       Permission = "webhooks:manage"
	PermViewWebhookPayloads  Permission = "webhooks:view_payloads"
	PermReplayWebhooks       Permission = "webhooks:replay"
	PermRotateWebhookSecrets Permission = "webhooks:rotate_secret"

	PermViewOwnAudit Permission = "audit:view_own"
	PermViewAllAudit Permission = "audit:view_all"

	PermViewAnalytics Permission = "analytics:view"

	// PermConnectAgents lets a role connect AI apps through the MCP server.
	// What a connected app may do is still limited by the role's other
	// permissions.
	PermConnectAgents Permission = "agents:connect"
)

type PermissionInfo struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

type PermissionGroup struct {
	Resource    string           `json:"resource"`
	Permissions []PermissionInfo `json:"permissions"`
}

// permissionCatalog is the fixed set of permissions the code enforces, grouped
// for display. Custom roles may toggle any subset of these; they cannot invent
// new permission types because the gates are compiled in.
var permissionCatalog = []PermissionGroup{
	{"Content types", []PermissionInfo{
		{string(PermViewContentTypes), "View"}, {string(PermManageContentTypes), "Manage"},
	}},
	{"Content", []PermissionInfo{
		{string(PermViewContent), "View"}, {string(PermCreateContent), "Create"}, {string(PermEditContent), "Edit"}, {string(PermDeleteContent), "Delete"}, {string(PermDeleteUsedContent), "Delete when in use"}, {string(PermPublishContent), "Publish"}, {string(PermArchiveContent), "Archive"},
	}},
	{"Taxonomies", []PermissionInfo{
		{string(PermViewTaxonomies), "View"}, {string(PermManageTaxonomies), "Manage"},
	}},
	{"Workflows", []PermissionInfo{
		{string(PermViewWorkflows), "View"}, {string(PermManageWorkflows), "Manage"},
	}},
	{"Assets", []PermissionInfo{
		{string(PermViewAssets), "View"}, {string(PermUploadAssets), "Upload"}, {string(PermDeleteAssets), "Delete"}, {string(PermDeleteUsedAssets), "Delete when in use"},
	}},
	{"Users", []PermissionInfo{
		{string(PermViewUsers), "View"}, {string(PermManageUsers), "Manage"}, {string(PermAssignRoles), "Assign roles"},
	}},
	{"Sites", []PermissionInfo{
		{string(PermViewSites), "View"}, {string(PermManageSites), "Manage"},
	}},
	{"Settings", []PermissionInfo{
		{string(PermViewSettings), "View"}, {string(PermManageSettings), "Manage"},
	}},
	{"Forms", []PermissionInfo{
		{string(PermViewForms), "View"}, {string(PermManageForms), "Manage"},
	}},
	{"Webhooks", []PermissionInfo{
		{string(PermViewWebhooks), "View"},
		{string(PermManageWebhooks), "Manage"},
		{string(PermViewWebhookPayloads), "View payloads"},
		{string(PermReplayWebhooks), "Replay deliveries"},
		{string(PermRotateWebhookSecrets), "Rotate secrets"},
	}},
	{"Audit", []PermissionInfo{
		{string(PermViewOwnAudit), "View own"}, {string(PermViewAllAudit), "View all"},
	}},
	{"Analytics", []PermissionInfo{
		{string(PermViewAnalytics), "View"},
	}},
	{"AI agents", []PermissionInfo{
		{string(PermConnectAgents), "Connect AI apps"},
	}},
}

func AllPermissions() []PermissionGroup {
	return permissionCatalog
}

func AllPermissionKeys() []string {
	keys := make([]string, 0, 40)
	for _, group := range permissionCatalog {
		for _, p := range group.Permissions {
			keys = append(keys, p.Key)
		}
	}
	return keys
}

func IsValidPermission(key string) bool {
	for _, group := range permissionCatalog {
		for _, p := range group.Permissions {
			if p.Key == key {
				return true
			}
		}
	}
	return false
}

type Role string

const (
	RoleSuperAdmin Role = "super_admin"
	RoleAdmin      Role = "admin"
	RoleEditor     Role = "editor"
	RoleAuthor     Role = "author"
	RoleViewer     Role = "viewer"
)

// defaultRolePermissions is the canonical permission set for the built-in system
// roles. It is used only to seed the roles tables (EnsureSystemRoles); runtime
// authorization always comes from a successful database load.
var defaultRolePermissions = map[Role][]Permission{
	RoleSuperAdmin: {
		PermViewContentTypes, PermManageContentTypes,
		PermViewContent, PermCreateContent, PermEditContent, PermDeleteContent, PermDeleteUsedContent, PermPublishContent, PermArchiveContent,
		PermViewTaxonomies, PermManageTaxonomies,
		PermViewWorkflows, PermManageWorkflows,
		PermViewAssets, PermUploadAssets, PermDeleteAssets, PermDeleteUsedAssets,
		PermViewUsers, PermManageUsers, PermAssignRoles,
		PermViewSites, PermManageSites,
		PermViewSettings, PermManageSettings,
		PermViewForms, PermManageForms,
		PermViewWebhooks, PermManageWebhooks, PermViewWebhookPayloads, PermReplayWebhooks, PermRotateWebhookSecrets,
		PermViewOwnAudit, PermViewAllAudit,

		PermViewAnalytics,
		PermConnectAgents,
	},
	RoleAdmin: {
		PermViewContentTypes, PermManageContentTypes,
		PermViewContent, PermCreateContent, PermEditContent, PermDeleteContent, PermDeleteUsedContent, PermPublishContent, PermArchiveContent,
		PermViewTaxonomies, PermManageTaxonomies,
		PermViewWorkflows, PermManageWorkflows,
		PermViewAssets, PermUploadAssets, PermDeleteAssets, PermDeleteUsedAssets,
		PermViewUsers, PermManageUsers,
		PermViewSites,
		PermViewSettings, PermManageSettings,
		PermViewForms, PermManageForms,
		PermViewOwnAudit, PermViewAllAudit,

		PermViewAnalytics,
		PermConnectAgents,
	},
	RoleEditor: {
		PermViewContentTypes,
		PermViewContent, PermCreateContent, PermEditContent, PermPublishContent, PermArchiveContent,
		PermViewTaxonomies, PermManageTaxonomies,
		PermViewWorkflows,
		PermViewAssets, PermUploadAssets,
		PermViewSites,
		PermViewForms, PermManageForms,
		PermViewOwnAudit,
		PermConnectAgents,
	},
	RoleAuthor: {
		PermViewContentTypes,
		PermViewContent, PermCreateContent, PermEditContent,
		PermViewTaxonomies,
		PermViewWorkflows,
		PermViewAssets, PermUploadAssets,
		PermViewSites,
		PermViewForms,
		PermViewOwnAudit,
		PermConnectAgents,
	},
	RoleViewer: {
		PermViewContentTypes,
		PermViewContent,
		PermViewTaxonomies,
		PermViewWorkflows,
		PermViewAssets,
		PermViewSites,
		PermViewForms,
		PermViewOwnAudit,
		PermConnectAgents,
	},
}

// systemRoleMeta carries the display name/description used when seeding the
// built-in roles. Ordering also defines their display order.
var systemRoleMeta = []struct {
	Key         Role
	Name        string
	Description string
}{
	{RoleSuperAdmin, "Super admin", "Full access to every resource and setting."},
	{RoleAdmin, "Admin", "Manage content, users, settings, and integrations."},
	{RoleEditor, "Editor", "Create, edit, publish, and archive content."},
	{RoleAuthor, "Author", "Create and edit drafts."},
	{RoleViewer, "Viewer", "Read-only access across the workspace."},
}

var (
	permCacheMu        sync.RWMutex
	permCache          map[string]map[string]bool
	permCacheLoaded    bool
	permCacheExpiresAt time.Time
	permissionCacheNow = time.Now
)

const permissionCacheTTL = 5 * time.Second

func ensurePermCache() (map[string]map[string]bool, error) {
	permCacheMu.RLock()
	if permCacheLoaded && permissionCacheNow().Before(permCacheExpiresAt) {
		c := permCache
		permCacheMu.RUnlock()
		return c, nil
	}
	permCacheMu.RUnlock()

	permCacheMu.Lock()
	defer permCacheMu.Unlock()
	if permCacheLoaded && permissionCacheNow().Before(permCacheExpiresAt) {
		return permCache, nil
	}

	if database.DB == nil {
		return nil, errors.New("permission database is unavailable")
	}
	cache := map[string]map[string]bool{}
	var roles []models.Role
	if err := database.DB.Preload("Permissions").Find(&roles).Error; err != nil {
		return nil, err
	}
	for _, role := range roles {
		set := make(map[string]bool, len(role.Permissions))
		for _, p := range role.Permissions {
			set[p.Permission] = true
		}
		cache[role.Key] = set
	}
	permCache = cache
	permCacheLoaded = true
	permCacheExpiresAt = permissionCacheNow().Add(permissionCacheTTL)
	return cache, nil
}

// InvalidatePermissionCache forces the next permission lookup to reload from the
// database. Call this after any role or role-permission mutation.
func InvalidatePermissionCache() {
	permCacheMu.Lock()
	permCache = nil
	permCacheLoaded = false
	permCacheExpiresAt = time.Time{}
	permCacheMu.Unlock()
}

// SetPermissionCacheClockForTests controls cache expiry without adding sleeps
// to integration tests. The returned function restores the production clock.
func SetPermissionCacheClockForTests(clock func() time.Time) func() {
	permCacheMu.Lock()
	previous := permissionCacheNow
	if clock != nil {
		permissionCacheNow = clock
	}
	permCache = nil
	permCacheLoaded = false
	permCacheExpiresAt = time.Time{}
	permCacheMu.Unlock()
	return func() {
		permCacheMu.Lock()
		permissionCacheNow = previous
		permCache = nil
		permCacheLoaded = false
		permCacheExpiresAt = time.Time{}
		permCacheMu.Unlock()
	}
}

func HasPermission(role string, perm Permission) bool {
	allowed, _ := checkPermission(role, perm)
	return allowed
}

// CheckPermission reports whether role holds perm. Unlike HasPermission it
// returns the error when the permission store is unavailable, so callers
// outside the HTTP middleware chain can fail closed with a clear status.
func CheckPermission(role string, perm Permission) (bool, error) {
	return checkPermission(role, perm)
}

func checkPermission(role string, perm Permission) (bool, error) {
	// super_admin is always omnipotent, independent of DB state, so a misconfigured
	// or empty roles table can never lock the workspace's owner out.
	if role == string(RoleSuperAdmin) {
		return true, nil
	}

	cache, err := ensurePermCache()
	if err != nil {
		return false, err
	}
	if set, ok := cache[role]; ok {
		return set[string(perm)], nil
	}
	return false, nil
}

func PermissionsForRole(role string) []string {
	if role == string(RoleSuperAdmin) {
		return AllPermissionKeys()
	}

	cache, err := ensurePermCache()
	if err != nil {
		return []string{}
	}
	if set, ok := cache[role]; ok {
		result := make([]string, 0, len(set))
		for p := range set {
			result = append(result, p)
		}
		sort.Strings(result)
		return result
	}

	return []string{}
}

// EnsureSystemRoles seeds the built-in roles and their permissions from
// defaultRolePermissions. Existing roles are left untouched, so administrator
// edits persist across reboots. The exception is super_admin, which is locked
// from editing and always reconciled to the full catalog.
//
// Grants whose key is not in the catalog are deleted. New permissions are not
// added to an existing role, because their absence may be an administrator's
// choice.
func EnsureSystemRoles(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	for _, meta := range systemRoleMeta {
		var role models.Role
		err := db.Where("key = ?", string(meta.Key)).First(&role).Error
		if err == nil {
			// Keep administrator edits, except on super_admin.
			if meta.Key == RoleSuperAdmin {
				if e := reconcileSuperAdminPermissions(db, role.ID); e != nil {
					return e
				}
			}
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		role = models.Role{
			Key:         string(meta.Key),
			Name:        meta.Name,
			Description: meta.Description,
			IsSystem:    true,
		}
		if err := db.Create(&role).Error; err != nil {
			return err
		}
		perms := defaultRolePermissions[meta.Key]
		rows := make([]models.RolePermission, 0, len(perms))
		for _, p := range perms {
			rows = append(rows, models.RolePermission{RoleID: role.ID, Permission: string(p)})
		}
		if len(rows) > 0 {
			if err := db.Create(&rows).Error; err != nil {
				return err
			}
		}
	}
	if err := pruneStaleRolePermissions(db); err != nil {
		return err
	}
	InvalidatePermissionCache()
	return nil
}

// pruneStaleRolePermissions deletes role_permissions rows whose permission key
// is no longer part of the compiled catalog.
func pruneStaleRolePermissions(db *gorm.DB) error {
	keys := AllPermissionKeys()
	if len(keys) == 0 {
		return nil
	}
	return db.Where("permission NOT IN ?", keys).Delete(&models.RolePermission{}).Error
}

func reconcileSuperAdminPermissions(db *gorm.DB, roleID uuid.UUID) error {
	if err := db.Where("role_id = ?", roleID).Delete(&models.RolePermission{}).Error; err != nil {
		return err
	}
	keys := AllPermissionKeys()
	rows := make([]models.RolePermission, 0, len(keys))
	for _, k := range keys {
		rows = append(rows, models.RolePermission{RoleID: roleID, Permission: k})
	}
	return db.Create(&rows).Error
}

func RequirePermission(perm Permission) func(http.Handler) http.Handler {
	return RequireAnyPermission(perm)
}

// RequireAnyPermission admits a role that holds at least one of perms.
func RequireAnyPermission(perms ...Permission) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user := GetUser(r.Context())
			if user == nil {
				response.Unauthorized(w, "Authentication required")
				return
			}

			role := user.Role
			if siteAccess := GetSiteAccess(r.Context()); siteAccess != nil && siteAccess.Role != "" {
				role = siteAccess.Role
			}

			allowed := false
			for _, perm := range perms {
				held, err := checkPermission(role, perm)
				if err != nil {
					response.Error(w, http.StatusServiceUnavailable, "permission_backend_unavailable", "Permission service is temporarily unavailable")
					return
				}
				if held {
					allowed = true
					break
				}
			}
			if !allowed {
				response.Forbidden(w, "You don't have permission to perform this action")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user := GetUser(r.Context())
			if user == nil {
				response.Unauthorized(w, "Authentication required")
				return
			}

			allowed := false
			for _, role := range roles {
				if user.Role == role {
					allowed = true
					break
				}
			}

			if !allowed {
				response.Forbidden(w, "You don't have permission to perform this action")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func RequireSuperAdmin(next http.Handler) http.Handler {
	return RequireRole(string(RoleSuperAdmin))(next)
}
