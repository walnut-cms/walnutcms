package admin

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
)

type roleResponse struct {
	ID          string   `json:"id"`
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	IsSystem    bool     `json:"is_system"`
	Permissions []string `json:"permissions"`
	MemberCount int64    `json:"member_count"`
}

type listRolesResponse struct {
	Roles             []roleResponse               `json:"roles"`
	PermissionCatalog []middleware.PermissionGroup `json:"permission_catalog"`
}

type roleRequest struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
}

func slugifyRoleKey(name string) string {
	var b strings.Builder
	prevDash := false
	for _, c := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'):
			b.WriteRune(c)
			prevDash = false
		case c == ' ' || c == '-' || c == '_':
			if !prevDash && b.Len() > 0 {
				b.WriteRune('_')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "_")
}

// validatePermissions keeps only keys present in the fixed catalog and reports
// the first invalid one (if any) so callers can reject bad input.
func validatePermissions(perms []string) ([]string, string) {
	seen := map[string]bool{}
	out := make([]string, 0, len(perms))
	for _, p := range perms {
		if !middleware.IsValidPermission(p) {
			return nil, p
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, ""
}

func permissionsSubsetOfActor(r *http.Request, perms []string) bool {
	actor := middleware.GetUser(r.Context())
	if actor == nil {
		return false
	}
	if actor.Role == string(models.RoleSuperAdmin) {
		return true
	}

	actorPerms := make(map[string]bool)
	for _, p := range middleware.PermissionsForRole(actor.Role) {
		actorPerms[p] = true
	}
	for _, p := range perms {
		if !actorPerms[p] {
			return false
		}
	}
	return true
}

func (h *Handler) memberCounts() map[string]int64 {
	type row struct {
		Role  string
		Count int64
	}
	var rows []row
	h.db.Model(&models.User{}).
		Select("role, COUNT(*) as count").
		Group("role").
		Scan(&rows)
	counts := make(map[string]int64, len(rows))
	for _, r := range rows {
		counts[r.Role] = r.Count
	}
	return counts
}

func toRoleResponse(role models.Role, counts map[string]int64) roleResponse {
	perms := make([]string, 0, len(role.Permissions))
	for _, p := range role.Permissions {
		perms = append(perms, p.Permission)
	}
	return roleResponse{
		ID:          role.ID.String(),
		Key:         role.Key,
		Name:        role.Name,
		Description: role.Description,
		IsSystem:    role.IsSystem,
		Permissions: perms,
		MemberCount: counts[role.Key],
	}
}

func (h *Handler) ListRoles(w http.ResponseWriter, r *http.Request) {
	var roles []models.Role
	if err := h.db.Preload("Permissions").Order("is_system DESC, name ASC").Find(&roles).Error; err != nil {
		response.InternalError(w, "Failed to fetch roles")
		return
	}

	counts := h.memberCounts()
	out := make([]roleResponse, 0, len(roles))
	for _, role := range roles {
		out = append(out, toRoleResponse(role, counts))
	}

	response.JSON(w, http.StatusOK, listRolesResponse{
		Roles:             out,
		PermissionCatalog: middleware.AllPermissions(),
	})
}

func (h *Handler) CreateRole(w http.ResponseWriter, r *http.Request) {
	var req roleRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		response.Error(w, http.StatusBadRequest, "invalid_request", "Role name is required")
		return
	}

	key := slugifyRoleKey(req.Key)
	if key == "" {
		key = slugifyRoleKey(req.Name)
	}
	if key == "" {
		response.Error(w, http.StatusBadRequest, "invalid_request", "Could not derive a valid role key")
		return
	}

	var existing int64
	h.db.Model(&models.Role{}).Where("key = ?", key).Count(&existing)
	if existing > 0 {
		response.Error(w, http.StatusConflict, "role_exists", "A role with this key already exists")
		return
	}

	perms, invalid := validatePermissions(req.Permissions)
	if invalid != "" {
		response.Error(w, http.StatusBadRequest, "invalid_permission", "Unknown permission: "+invalid)
		return
	}
	if !permissionsSubsetOfActor(r, perms) {
		response.Forbidden(w, "You don't have permission to grant one or more permissions on this role")
		return
	}

	role := models.Role{
		Key:         key,
		Name:        req.Name,
		Description: strings.TrimSpace(req.Description),
		IsSystem:    false,
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&role).Error; err != nil {
			return err
		}
		if len(perms) == 0 {
			return nil
		}
		rows := make([]models.RolePermission, 0, len(perms))
		for _, p := range perms {
			rows = append(rows, models.RolePermission{RoleID: role.ID, Permission: p})
		}
		return tx.Create(&rows).Error
	}); err != nil {
		response.InternalError(w, "Failed to create role")
		return
	}

	middleware.InvalidatePermissionCache()
	auditLog(r, models.AuditActionCreate, "role", role.ID.String(), "", nil, map[string]interface{}{"key": role.Key, "name": role.Name})

	role.Permissions = nil
	for _, p := range perms {
		role.Permissions = append(role.Permissions, models.RolePermission{RoleID: role.ID, Permission: p})
	}
	response.JSON(w, http.StatusCreated, toRoleResponse(role, h.memberCounts()))
}

func (h *Handler) UpdateRole(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")

	if key == string(middleware.RoleSuperAdmin) {
		response.Error(w, http.StatusForbidden, "locked", "The super admin role cannot be modified")
		return
	}

	var role models.Role
	if err := h.db.Where("key = ?", key).First(&role).Error; err != nil {
		response.NotFound(w, "Role")
		return
	}

	var req roleRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	perms, invalid := validatePermissions(req.Permissions)
	if invalid != "" {
		response.Error(w, http.StatusBadRequest, "invalid_permission", "Unknown permission: "+invalid)
		return
	}
	if !permissionsSubsetOfActor(r, middleware.PermissionsForRole(role.Key)) || !permissionsSubsetOfActor(r, perms) {
		response.Forbidden(w, "You don't have permission to modify this role's permissions")
		return
	}

	updates := map[string]interface{}{}
	if name := strings.TrimSpace(req.Name); name != "" {
		updates["name"] = name
	}
	updates["description"] = strings.TrimSpace(req.Description)

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&role).Updates(updates).Error; err != nil {
			return err
		}
		if err := tx.Where("role_id = ?", role.ID).Delete(&models.RolePermission{}).Error; err != nil {
			return err
		}
		if len(perms) == 0 {
			return nil
		}
		rows := make([]models.RolePermission, 0, len(perms))
		for _, p := range perms {
			rows = append(rows, models.RolePermission{RoleID: role.ID, Permission: p})
		}
		return tx.Create(&rows).Error
	}); err != nil {
		response.InternalError(w, "Failed to update role")
		return
	}

	middleware.InvalidatePermissionCache()
	auditLog(r, models.AuditActionUpdate, "role", role.ID.String(), "", nil, map[string]interface{}{"key": role.Key, "permissions": perms})

	var updated models.Role
	h.db.Preload("Permissions").Where("id = ?", role.ID).First(&updated)
	response.JSON(w, http.StatusOK, toRoleResponse(updated, h.memberCounts()))
}

func (h *Handler) DeleteRole(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")

	var role models.Role
	if err := h.db.Where("key = ?", key).First(&role).Error; err != nil {
		response.NotFound(w, "Role")
		return
	}

	if role.IsSystem {
		response.Error(w, http.StatusForbidden, "locked", "System roles cannot be deleted")
		return
	}
	if !permissionsSubsetOfActor(r, middleware.PermissionsForRole(role.Key)) {
		response.Forbidden(w, "You don't have permission to delete this role")
		return
	}

	// Refuse to delete a role that users still depend on, either as a global role
	// or a per-site role.
	var globalRefs, siteRefs int64
	h.db.Model(&models.User{}).Where("role = ?", key).Count(&globalRefs)
	h.db.Model(&models.UserSite{}).Where("role = ?", key).Count(&siteRefs)
	if globalRefs+siteRefs > 0 {
		response.Error(w, http.StatusConflict, "role_in_use", "This role is assigned to one or more users")
		return
	}

	if err := h.db.Delete(&role).Error; err != nil {
		response.InternalError(w, "Failed to delete role")
		return
	}

	middleware.InvalidatePermissionCache()
	auditLog(r, models.AuditActionDelete, "role", role.ID.String(), "", map[string]interface{}{"key": role.Key}, nil)
	w.WriteHeader(http.StatusNoContent)
}
