package middleware

import (
	"strings"
	"testing"
)

func TestPermissionCatalogDropsLegacyAndIncludesAudit(t *testing.T) {
	keys := AllPermissionKeys()
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		seen[key] = true
		if strings.HasPrefix(key, "posts:") ||
			strings.HasPrefix(key, "categories:") ||
			strings.HasPrefix(key, "tags:") {
			t.Fatalf("legacy permission still in catalog: %s", key)
		}
	}
	for _, key := range []string{
		string(PermViewOwnAudit),
		string(PermViewAllAudit),
	} {
		if !seen[key] {
			t.Fatalf("expected %s in permission catalog", key)
		}
	}

	for role, perms := range defaultRolePermissions {
		hasOwn := false
		hasAll := false
		for _, perm := range perms {
			if perm == PermViewOwnAudit {
				hasOwn = true
			}
			if perm == PermViewAllAudit {
				hasAll = true
			}
		}
		switch role {
		case RoleSuperAdmin, RoleAdmin:
			if !hasOwn || !hasAll {
				t.Fatalf("%s should default to both audit view permissions", role)
			}
		case RoleEditor, RoleAuthor, RoleViewer:
			if !hasOwn || hasAll {
				t.Fatalf("%s should default to audit:view_own only", role)
			}
		}
	}
}
