package pluginmanifest

import (
	"fmt"
	"slices"
	"strings"
)

// Permission identifiers a sidecar manifest may request. Each one maps to a
// set of plugin API routes or, for network permissions, to the egress proxy.
// A super admin approves the full requested set before the plugin can run,
// and every run token carries exactly the approved set.
const (
	PermissionContentImport = "content:import"
	PermissionMediaImport   = "media:import"
	PermissionNetworkPublic = "network:public"
)

// ScopeRuntime is granted to every run token. It covers the plugin's own run
// context, heartbeats, and the jobs assigned to it. It is not a permission
// the admin approves because a plugin cannot run without it.
const ScopeRuntime = "runtime"

// PermissionRisk tells the admin how much a permission exposes.
type PermissionRisk string

const (
	RiskLow    PermissionRisk = "low"
	RiskMedium PermissionRisk = "medium"
	RiskHigh   PermissionRisk = "high"
)

// Permission describes one approvable capability. Title and Description are
// shown to the admin in the approval dialog, so they stay short and plain.
type Permission struct {
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Risk        PermissionRisk `json:"risk"`
}

// registry is the single source of truth for approvable permissions. Adding a
// permission here is the only change needed before routes can require it.
var registry = []Permission{
	{
		ID:          PermissionContentImport,
		Title:       "Import content",
		Description: "Create and update entries and taxonomy terms in its site, and read its own import history.",
		Risk:        RiskMedium,
	},
	{
		ID:          PermissionMediaImport,
		Title:       "Import media",
		Description: "Upload files into its site's media library.",
		Risk:        RiskMedium,
	},
	{
		ID:          PermissionNetworkPublic,
		Title:       "Access the internet",
		Description: "Download from public internet addresses through the CMS egress proxy. Private and internal addresses stay blocked.",
		Risk:        RiskHigh,
	},
}

func Permissions() []Permission {
	return slices.Clone(registry)
}

func LookupPermission(id string) (Permission, bool) {
	for _, permission := range registry {
		if permission.ID == id {
			return permission, true
		}
	}
	return Permission{}, false
}

// DescribePermissions resolves ids to registry entries, keeping the order of
// ids. Unknown ids are described by their id so stale data stays visible.
func DescribePermissions(ids []string) []Permission {
	described := make([]Permission, 0, len(ids))
	for _, id := range ids {
		if permission, ok := LookupPermission(id); ok {
			described = append(described, permission)
			continue
		}
		described = append(described, Permission{ID: id, Title: id, Description: "Unknown permission.", Risk: RiskHigh})
	}
	return described
}

// NormalizePermissions validates ids against the registry, removes
// duplicates, and returns them in registry order so stored sets compare
// stably.
func NormalizePermissions(ids []string) ([]string, error) {
	requested := map[string]bool{}
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if _, ok := LookupPermission(id); !ok {
			return nil, fmt.Errorf("unsupported permission %q", raw)
		}
		requested[id] = true
	}
	normalized := make([]string, 0, len(requested))
	for _, permission := range registry {
		if requested[permission.ID] {
			normalized = append(normalized, permission.ID)
		}
	}
	return normalized, nil
}

func IsSubset(requested, granted []string) bool {
	for _, id := range requested {
		if !slices.Contains(granted, id) {
			return false
		}
	}
	return true
}

func TokenScopes(granted []string) []string {
	scopes := make([]string, 0, len(granted)+1)
	scopes = append(scopes, ScopeRuntime)
	scopes = append(scopes, granted...)
	return scopes
}
