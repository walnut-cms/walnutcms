package mcpserver

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerTools adds every tool. Annotations are hints for clients; the
// server enforces access itself on every call.
func (s *Server) registerTools() {
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)}
	additive := &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(false)}

	addTool(s, &mcp.Tool{
		Name:        "list_sites",
		Title:       "List sites",
		Description: "List the sites this connection can use, your role on each, and what this app may do there. Call this first.",
		Annotations: readOnly,
	}, s.listSites)
	addTool(s, &mcp.Tool{
		Name:        "get_site_schema",
		Title:       "Get site schema",
		Description: "Describe a site's locales, its content types with their fields (and which are localized), the taxonomies, and the workflows with the transitions you may run.",
		Annotations: readOnly,
	}, s.getSiteSchema)
	addTool(s, &mcp.Tool{
		Name:        "search_entries",
		Title:       "Search entries",
		Description: "List entries of one content type, newest first, optionally filtered by workflow stage, locale, or a title/slug search.",
		Annotations: readOnly,
	}, s.searchEntries)
	addTool(s, &mcp.Tool{
		Name:        "get_entry",
		Title:       "Get entry",
		Description: "Read one entry: its fields (rich text as Markdown), taxonomy terms, stage, the draft version id needed for updates, and the transitions you can run next.",
		Annotations: readOnly,
	}, s.getEntry)
	addTool(s, &mcp.Tool{
		Name:        "list_versions",
		Title:       "List versions",
		Description: "List an entry's version history, newest first, including which app wrote each version.",
		Annotations: readOnly,
	}, s.listVersions)
	addTool(s, &mcp.Tool{
		Name:        "compare_versions",
		Title:       "Compare versions",
		Description: "Compare two versions of an entry and list the fields and taxonomies that differ.",
		Annotations: readOnly,
	}, s.compareVersions)
	addTool(s, &mcp.Tool{
		Name:        "create_draft",
		Title:       "Create draft",
		Description: "Create a new entry as a draft. Rich text fields take Markdown unless rich_text_format is html. Pass an idempotency_key so a retry never creates a duplicate.",
		Annotations: additive,
	}, s.createDraft)
	addTool(s, &mcp.Tool{
		Name:        "create_translation",
		Title:       "Create translation",
		Description: "Add a locale to an entry of a localized content type: translate the source entry's text yourself and pass it as fields. The new draft starts from the source entry, so fields you leave out keep the source text. Fields that are the same in every language come from the other translations; values you pass for them are ignored and listed in ignored_shared_fields. Pass an idempotency_key so a retry never creates a duplicate.",
		Annotations: additive,
	}, s.createTranslation)
	addTool(s, &mcp.Tool{
		Name:        "update_draft",
		Title:       "Update draft",
		Description: "Change fields of an entry's draft. Only the fields you pass change. base_version_id must be the draft_version_id from get_entry; if someone saved since, the update is refused so their work is never overwritten.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), IdempotentHint: true, OpenWorldHint: boolPtr(false)},
	}, s.updateDraft)
	addTool(s, &mcp.Tool{
		Name:        "transition_entry",
		Title:       "Run workflow transition",
		Description: "Move an entry through its workflow, such as sending it to review. base_version_id must be the draft_version_id from get_entry; if someone saved since, the transition is refused so nothing unreviewed goes out. Transitions that publish or schedule need the site's permission for agents to publish, the publish permission on this connection, and a role that can publish.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(false)},
	}, s.transitionEntry)
	addTool(s, &mcp.Tool{
		Name:        "list_taxonomy_terms",
		Title:       "List taxonomy terms",
		Description: "List the terms of one taxonomy, for example the site's categories or tags.",
		Annotations: readOnly,
	}, s.listTaxonomyTerms)
	addTool(s, &mcp.Tool{
		Name:        "create_taxonomy_term",
		Title:       "Create taxonomy term",
		Description: "Add a term to a taxonomy.",
		Annotations: additive,
	}, s.createTaxonomyTerm)
	addTool(s, &mcp.Tool{
		Name:        "search_assets",
		Title:       "Search media",
		Description: "Search the site's media library by file name or alt text.",
		Annotations: readOnly,
	}, s.searchAssets)
	addTool(s, &mcp.Tool{
		Name:        "upload_asset",
		Title:       "Upload media",
		Description: "Add an image or document to the media library from a public URL or base64 data. Pass an idempotency_key so a retry never uploads twice.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(true)},
	}, s.uploadAsset)
}

// addTool registers a typed tool and contains any panic inside it, so one
// failing tool call cannot take down the request or the CMS.
func addTool[In, Out any](s *Server, tool *mcp.Tool, handler func(context.Context, *mcp.CallToolRequest, In) (Out, error)) {
	mcp.AddTool(s.mcp, tool, func(ctx context.Context, req *mcp.CallToolRequest, input In) (result *mcp.CallToolResult, output Out, err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				slog.ErrorContext(ctx, "MCP tool panicked", "event", "mcp_tool_panic", "tool", tool.Name, "panic", fmt.Sprint(recovered))
				var zero Out
				result, output, err = nil, zero, fmt.Errorf("the %s tool failed because of a server error", tool.Name)
			}
		}()
		output, err = handler(ctx, req, input)
		return nil, output, err
	})
}

func boolPtr(value bool) *bool {
	return &value
}
