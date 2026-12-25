// Package agentauth is the OAuth 2.1 authorization server that connects AI
// apps to the MCP server. It supports exactly what MCP clients need: the
// authorization code grant with PKCE (S256), rotating refresh tokens, and
// Client ID Metadata Documents (CIMD) for client identity. Dynamic client
// registration is intentionally not offered.
package agentauth

import (
	"slices"
	"strings"
)

// Scopes are what a user can tick on the consent screen. A scope never adds
// power: each tool also checks the user's current role on the site.
const (
	ScopeContentRead       = "content:read"
	ScopeSchemaRead        = "schema:read"
	ScopeAssetsRead        = "assets:read"
	ScopeContentWrite      = "content:write"
	ScopeAssetsWrite       = "assets:write"
	ScopeContentTransition = "content:transition"
	ScopeContentPublish    = "content:publish"
)

type ScopeInfo struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

var scopeCatalog = []ScopeInfo{
	{ScopeContentRead, "Read content", "Search and read entries, their versions, and taxonomy terms."},
	{ScopeSchemaRead, "Read site structure", "Read content types, fields, taxonomies, and workflows."},
	{ScopeAssetsRead, "Read media", "Search the media library."},
	{ScopeContentWrite, "Write drafts", "Create and edit drafts and taxonomy terms."},
	{ScopeAssetsWrite, "Upload media", "Add files to the media library."},
	{ScopeContentTransition, "Move through workflow", "Run workflow steps such as sending an entry to review."},
	{ScopeContentPublish, "Publish", "Publish and schedule entries, on sites where an admin allows agents to publish."},
}

func Scopes() []ScopeInfo {
	return slices.Clone(scopeCatalog)
}

func ScopeKeys() []string {
	keys := make([]string, 0, len(scopeCatalog))
	for _, scope := range scopeCatalog {
		keys = append(keys, scope.Key)
	}
	return keys
}

func IsScope(key string) bool {
	for _, scope := range scopeCatalog {
		if scope.Key == key {
			return true
		}
	}
	return false
}

// ParseScopes splits a space-separated OAuth scope string, keeps supported
// scopes, and returns them deduplicated in catalog order. Unknown scopes are
// dropped rather than rejected, as RFC 6749 lets the server narrow a request.
func ParseScopes(raw string) []string {
	return NormalizeScopes(strings.Fields(raw))
}

func NormalizeScopes(values []string) []string {
	requested := map[string]bool{}
	for _, value := range values {
		requested[strings.TrimSpace(value)] = true
	}
	result := make([]string, 0, len(requested))
	for _, scope := range scopeCatalog {
		if requested[scope.Key] {
			result = append(result, scope.Key)
		}
	}
	return result
}
