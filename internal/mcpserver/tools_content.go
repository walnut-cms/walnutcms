package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/walnut-cms/walnutcms/internal/agentaccess"
	"github.com/walnut-cms/walnutcms/internal/agentauth"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
)

func pageBounds(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = defaultPageSize
	}
	if limit > maxPageSize {
		limit = maxPageSize
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func formatTime(value *time.Time) string {
	if value == nil || value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}

type listSitesInput struct{}

type siteSummary struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Role       string   `json:"role"`
	Scopes     []string `json:"scopes" jsonschema:"what this app may do on the site: the granted scopes your role still allows"`
	CanPublish bool     `json:"can_publish"`
}

type listSitesOutput struct {
	Sites []siteSummary `json:"sites"`
}

func (s *Server) listSites(ctx context.Context, req *mcp.CallToolRequest, _ listSitesInput) (listSitesOutput, error) {
	principal := principalFrom(req.Extra.TokenInfo)
	if principal == nil {
		return listSitesOutput{}, errors.New("authentication required")
	}
	output := listSitesOutput{Sites: []siteSummary{}}
	siteIDs := principal.siteIDs()
	if len(siteIDs) == 0 {
		return output, nil
	}
	var sites []models.Site
	if err := s.db.WithContext(ctx).Where("id IN ? AND is_active = ? AND agent_access_enabled = ?", siteIDs, true, true).
		Order("name ASC").Find(&sites).Error; err != nil {
		return output, toolError(err, "sites")
	}
	for i := range sites {
		site := &sites[i]
		// A site the account left, or where its role may no longer connect
		// apps, is not listed; a lookup that fails is reported, so a
		// passing outage never looks like lost access.
		role, err := middleware.ResolveSiteRole(s.db.WithContext(ctx), principal.User.ID, principal.User.Role, site.ID)
		if errors.Is(err, middleware.ErrNoSiteAccess) {
			continue
		}
		if err != nil {
			return output, toolError(err, "site access")
		}
		allowed, err := middleware.CheckPermission(role, middleware.PermConnectAgents)
		if err != nil {
			return output, errors.New("the permission service is temporarily unavailable; try again shortly")
		}
		if !allowed {
			continue
		}
		grantable, err := agentaccess.GrantableScopes(role, site)
		if err != nil {
			return output, errors.New("the permission service is temporarily unavailable; try again shortly")
		}
		scopes := []string{}
		for _, scope := range principal.SiteScopes[site.ID] {
			if slices.Contains(grantable, scope) {
				scopes = append(scopes, scope)
			}
		}
		output.Sites = append(output.Sites, siteSummary{
			ID:         site.ID,
			Name:       site.Name,
			Role:       role,
			Scopes:     scopes,
			CanPublish: slices.Contains(scopes, agentauth.ScopeContentPublish),
		})
	}
	return output, nil
}

type siteInput struct {
	Site string `json:"site" jsonschema:"site id from list_sites"`
}

type taxonomyBinding struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Multiple bool   `json:"multiple"`
}

type contentTypeSummary struct {
	Key          string            `json:"key"`
	Name         string            `json:"name"`
	Description  string            `json:"description,omitempty"`
	TitleField   string            `json:"title_field"`
	SlugField    string            `json:"slug_field"`
	Fields       []any             `json:"fields" jsonschema:"field definitions: key, label, type, required, and type-specific options; rich_text fields, including those inside block lists, are exchanged as Markdown; each block_list item names its block in _blockType"`
	Taxonomies   []taxonomyBinding `json:"taxonomies"`
	Workflow     string            `json:"workflow,omitempty" jsonschema:"key of the workflow entries of this type follow"`
	Localized    bool              `json:"localized" jsonschema:"true when entries of this type have one entry per locale, linked as translations"`
	Single       bool              `json:"single" jsonschema:"true when the type holds one entry, such as a home page; update that entry instead of creating another"`
	Bylines      bool              `json:"bylines" jsonschema:"true when readers can see who an entry is by"`
	SharedFields []string          `json:"shared_fields,omitempty" jsonschema:"fields that hold the same value in every translation; a change to one translation is copied to the others"`
}

type localeSummary struct {
	Code      string `json:"code"`
	Name      string `json:"name"`
	Fallback  string `json:"fallback,omitempty" jsonschema:"locale read when content is missing in this one"`
	IsDefault bool   `json:"is_default"`
}

type taxonomySummary struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Mode        string `json:"mode" jsonschema:"hierarchical or flat"`
}

type workflowStage struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	IsInitial bool   `json:"is_initial"`
	IsFinal   bool   `json:"is_final"`
}

type workflowTransition struct {
	Key              string `json:"key"`
	Name             string `json:"name"`
	From             string `json:"from"`
	To               string `json:"to"`
	Publishes        bool   `json:"publishes" jsonschema:"true when running it publishes or schedules content"`
	RequiresSchedule bool   `json:"requires_schedule"`
	AvailableToYou   bool   `json:"available_to_you" jsonschema:"true when your role may run it and, for publishing steps, this connection may publish on the site"`
}

type workflowSummary struct {
	Key         string               `json:"key"`
	Name        string               `json:"name"`
	Stages      []workflowStage      `json:"stages"`
	Transitions []workflowTransition `json:"transitions"`
}

type siteSchemaOutput struct {
	Locales      []localeSummary      `json:"locales" jsonschema:"the site's languages; new entries default to the default locale"`
	ContentTypes []contentTypeSummary `json:"content_types"`
	Taxonomies   []taxonomySummary    `json:"taxonomies"`
	Workflows    []workflowSummary    `json:"workflows"`
}

func (s *Server) getSiteSchema(ctx context.Context, req *mcp.CallToolRequest, input siteInput) (siteSchemaOutput, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeSchemaRead, middleware.PermViewContentTypes)
	if err != nil {
		return siteSchemaOutput{}, err
	}
	content := s.contentService(ctx, c)
	contentTypes, err := content.ListContentTypes(c.site.ID)
	if err != nil {
		return siteSchemaOutput{}, toolError(err, "content types")
	}
	// Taxonomy and workflow definitions follow the same permissions as their
	// dashboard pages; a role without them gets those sections empty.
	var taxonomies []models.TaxonomyDefinition
	if middleware.HasPermission(c.role, middleware.PermViewTaxonomies) {
		if taxonomies, err = content.ListTaxonomies(c.site.ID); err != nil {
			return siteSchemaOutput{}, toolError(err, "taxonomies")
		}
	}
	var workflows []models.WorkflowDefinition
	if middleware.HasPermission(c.role, middleware.PermViewWorkflows) {
		if workflows, err = content.GetWorkflows(c.site.ID); err != nil {
			return siteSchemaOutput{}, toolError(err, "workflows")
		}
	}

	locales, err := services.NewLocaleService(s.db.WithContext(ctx)).List(c.site.ID)
	if err != nil {
		return siteSchemaOutput{}, toolError(err, "locales")
	}
	output := siteSchemaOutput{Locales: []localeSummary{}, ContentTypes: []contentTypeSummary{}, Taxonomies: []taxonomySummary{}, Workflows: []workflowSummary{}}
	for _, locale := range locales {
		summary := localeSummary{Code: locale.Code, Name: locale.Name, IsDefault: locale.IsDefault}
		if locale.FallbackCode != nil {
			summary.Fallback = *locale.FallbackCode
		}
		output.Locales = append(output.Locales, summary)
	}
	workflowKeys := map[string]string{}
	for i := range workflows {
		workflow := &workflows[i]
		workflowKeys[workflow.ID.String()] = workflow.Key
		output.Workflows = append(output.Workflows, c.summarizeWorkflow(workflow))
	}
	for _, contentType := range contentTypes {
		fields, _ := contentType.Schema["fields"].([]interface{})
		summary := contentTypeSummary{
			Key:         contentType.Key,
			Name:        contentType.Name,
			Description: contentType.Description,
			TitleField:  contentType.TitleField,
			SlugField:   contentType.SlugField,
			Fields:      append([]any{}, fields...),
			Taxonomies:  []taxonomyBinding{},
			Localized:   contentType.IsLocalized,
			Single:      contentType.IsSingle,
			Bylines:     contentType.BylinesEnabled,
		}
		if contentType.IsLocalized {
			if schema, err := contentType.DecodeSchema(); err == nil {
				for _, field := range schema.Fields {
					if field.Shared {
						summary.SharedFields = append(summary.SharedFields, field.Key)
					}
				}
			}
		}
		if contentType.WorkflowDefinitionID != nil {
			summary.Workflow = workflowKeys[contentType.WorkflowDefinitionID.String()]
		}
		for _, binding := range contentType.Taxonomies {
			summary.Taxonomies = append(summary.Taxonomies, taxonomyBinding{
				Key:      binding.TaxonomyDefinition.Key,
				Name:     binding.TaxonomyDefinition.Name,
				Required: binding.IsRequired,
				Multiple: binding.IsMultiple,
			})
		}
		output.ContentTypes = append(output.ContentTypes, summary)
	}
	for _, taxonomy := range taxonomies {
		output.Taxonomies = append(output.Taxonomies, taxonomySummary{
			Key: taxonomy.Key, Name: taxonomy.Name, Description: taxonomy.Description, Mode: taxonomy.Mode,
		})
	}
	return output, nil
}

func (c *call) summarizeWorkflow(workflow *models.WorkflowDefinition) workflowSummary {
	summary := workflowSummary{Key: workflow.Key, Name: workflow.Name, Stages: []workflowStage{}, Transitions: []workflowTransition{}}
	for _, stage := range workflow.Stages {
		summary.Stages = append(summary.Stages, workflowStage{Key: stage.Key, Name: stage.Name, IsInitial: stage.IsInitial, IsFinal: stage.IsFinal})
	}
	for _, transition := range workflow.Transitions {
		summary.Transitions = append(summary.Transitions, c.describeTransition(workflow, transition))
	}
	return summary
}

func (c *call) describeTransition(workflow *models.WorkflowDefinition, transition models.WorkflowTransition) workflowTransition {
	publishes := services.TransitionRequiresPublish(workflow, transition)
	available := slices.Contains([]string(transition.AllowedRoles), c.role) &&
		middleware.HasPermission(c.role, middleware.PermEditContent) &&
		c.has(agentauth.ScopeContentTransition) &&
		(!publishes || c.canPublish())
	return workflowTransition{
		Key:              transition.Key,
		Name:             transition.Name,
		From:             transition.FromStageKey,
		To:               transition.ToStageKey,
		Publishes:        publishes,
		RequiresSchedule: transition.RequiresSchedule,
		AvailableToYou:   available,
	}
}

type searchEntriesInput struct {
	Site   string `json:"site" jsonschema:"site id from list_sites"`
	Type   string `json:"type" jsonschema:"content type key from get_site_schema"`
	Stage  string `json:"stage,omitempty" jsonschema:"only entries in this workflow stage"`
	Search string `json:"search,omitempty" jsonschema:"match against title and slug"`
	Locale string `json:"locale,omitempty" jsonschema:"for a localized type: a locale code, or all for every locale; default is the site's default locale"`
	Limit  int    `json:"limit,omitempty" jsonschema:"page size, 1 to 100, default 20"`
	Offset int    `json:"offset,omitempty"`
}

type entrySummary struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Slug        string `json:"slug"`
	Locale      string `json:"locale"`
	Stage       string `json:"stage"`
	Author      string `json:"author,omitempty"`
	UpdatedAt   string `json:"updated_at"`
	PublishedAt string `json:"published_at,omitempty"`
	ScheduledAt string `json:"scheduled_at,omitempty"`
}

type searchEntriesOutput struct {
	Entries []entrySummary `json:"entries"`
	Total   int64          `json:"total"`
	Limit   int            `json:"limit"`
	Offset  int            `json:"offset"`
}

func (s *Server) searchEntries(ctx context.Context, req *mcp.CallToolRequest, input searchEntriesInput) (searchEntriesOutput, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeContentRead, middleware.PermViewContent)
	if err != nil {
		return searchEntriesOutput{}, err
	}
	limit, offset := pageBounds(input.Limit, input.Offset)
	entries, total, err := s.contentService(ctx, c).ListContentEntries(c.site.ID, input.Type, services.ContentEntryListFilters{
		Locale: strings.TrimSpace(input.Locale),
		Stage:  strings.TrimSpace(input.Stage),
		Search: strings.TrimSpace(input.Search),
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return searchEntriesOutput{}, toolError(err, "content type")
	}
	output := searchEntriesOutput{Entries: []entrySummary{}, Total: total, Limit: limit, Offset: offset}
	for _, entry := range entries {
		output.Entries = append(output.Entries, entrySummary{
			ID:          entry.ID.String(),
			Title:       entry.DisplayTitle,
			Slug:        entry.Slug,
			Locale:      entry.LocaleCode,
			Stage:       entry.CurrentStageKey,
			Author:      entry.AuthorName,
			UpdatedAt:   formatTime(&entry.UpdatedAt),
			PublishedAt: formatTime(entry.PublishedAt),
			ScheduledAt: formatTime(entry.ScheduledAt),
		})
	}
	return output, nil
}

type getEntryInput struct {
	Site    string `json:"site" jsonschema:"site id from list_sites"`
	Type    string `json:"type" jsonschema:"content type key"`
	EntryID string `json:"entry_id"`
	Version string `json:"version,omitempty" jsonschema:"draft (default), published, or scheduled"`
}

type termSummary struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Slug     string `json:"slug"`
	ParentID string `json:"parent_id,omitempty"`
}

type entryTranslationSummary struct {
	EntryID           string `json:"entry_id"`
	Locale            string `json:"locale"`
	Stage             string `json:"stage"`
	Slug              string `json:"slug"`
	Archived          bool   `json:"archived,omitempty" jsonschema:"true for an archived translation; its locale stays taken until it is restored or deleted"`
	SharedFieldsStale bool   `json:"shared_fields_stale,omitempty"`
}

type entryOutput struct {
	ID                   string                    `json:"id"`
	Type                 string                    `json:"type"`
	Locale               string                    `json:"locale"`
	Translations         []entryTranslationSummary `json:"translations,omitempty" jsonschema:"every locale of this entry, this one included"`
	SharedFieldsStale    bool                      `json:"shared_fields_stale,omitempty" jsonschema:"true when this live translation still shows older values of the shared fields; publish it again to update them"`
	Title                string                    `json:"title"`
	Slug                 string                    `json:"slug"`
	Stage                string                    `json:"stage"`
	Archived             bool                      `json:"archived"`
	Version              string                    `json:"version" jsonschema:"which version the fields come from"`
	VersionNumber        int                       `json:"version_number,omitempty"`
	DraftVersionID       string                    `json:"draft_version_id,omitempty" jsonschema:"pass as base_version_id when updating or running a transition"`
	PublishedVersionID   string                    `json:"published_version_id,omitempty"`
	ScheduledVersionID   string                    `json:"scheduled_version_id,omitempty"`
	Author               string                    `json:"author,omitempty" jsonschema:"who this version is by"`
	PublishedAt          string                    `json:"published_at,omitempty" jsonschema:"the date readers see: when it first went live, or a date set by hand"`
	LastPublishedAt      string                    `json:"last_published_at,omitempty" jsonschema:"when the live version went out"`
	ScheduledAt          string                    `json:"scheduled_at,omitempty"`
	Fields               map[string]any            `json:"fields"`
	Taxonomies           map[string][]termSummary  `json:"taxonomies"`
	AvailableTransitions []workflowTransition      `json:"available_transitions"`
	ContentHidden        bool                      `json:"content_hidden,omitempty" jsonschema:"true when title, slug, author, fields and taxonomies are left out because this connection may not read content on the site"`
	IgnoredSharedFields  []string                  `json:"ignored_shared_fields,omitempty" jsonschema:"fields you passed that are the same in every language; their values came from the entry's other translations instead"`
}

func (s *Server) getEntry(ctx context.Context, req *mcp.CallToolRequest, input getEntryInput) (entryOutput, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeContentRead, middleware.PermViewContent)
	if err != nil {
		return entryOutput{}, err
	}
	detail, err := s.contentService(ctx, c).GetContentEntry(c.site.ID, input.Type, input.EntryID)
	if err != nil {
		return entryOutput{}, toolError(err, "entry")
	}
	return s.presentEntry(ctx, c, detail, input.Version)
}

func (s *Server) presentEntry(ctx context.Context, c *call, detail *services.ContentEntryDetail, which string) (entryOutput, error) {
	if which == "" {
		which = "draft"
	}
	version, taxonomies := detail.DraftVersion, detail.DraftTaxonomies
	switch which {
	case "draft":
	case "published":
		version, taxonomies = detail.PublishedVersion, detail.PublishedTaxonomies
	case "scheduled":
		version, taxonomies = detail.ScheduledVersion, detail.ScheduledTaxonomies
	default:
		return entryOutput{}, errors.New("version must be draft, published, or scheduled")
	}
	entry := detail.Entry
	output := entryOutput{
		ID:                   entry.ID.String(),
		Type:                 detail.ContentType.Key,
		Locale:               entry.LocaleCode,
		SharedFieldsStale:    detail.SharedFieldsStale,
		Title:                entry.DisplayTitle,
		Slug:                 entry.Slug,
		Stage:                entry.CurrentStageKey,
		Archived:             entry.IsArchived,
		Version:              which,
		PublishedAt:          formatTime(entry.PublishedAt),
		LastPublishedAt:      formatTime(entry.LastPublishedAt),
		ScheduledAt:          formatTime(entry.ScheduledAt),
		Fields:               map[string]any{},
		Taxonomies:           map[string][]termSummary{},
		AvailableTransitions: []workflowTransition{},
	}
	// The other translations are content too, so a connection that may not
	// read content gets none of them.
	if detail.ContentType.IsLocalized && c.canReadContent() {
		for _, translation := range detail.Translations {
			output.Translations = append(output.Translations, entryTranslationSummary{
				EntryID: translation.EntryID.String(), Locale: translation.Locale, Stage: translation.StageKey,
				Slug: translation.Slug, Archived: translation.IsArchived, SharedFieldsStale: translation.SharedFieldsStale,
			})
		}
	}
	if entry.DraftVersionID != nil {
		output.DraftVersionID = entry.DraftVersionID.String()
	}
	if entry.PublishedVersionID != nil {
		output.PublishedVersionID = entry.PublishedVersionID.String()
	}
	if entry.ScheduledVersionID != nil {
		output.ScheduledVersionID = entry.ScheduledVersionID.String()
	}
	if version != nil {
		output.VersionNumber = version.VersionNumber
	}
	if c.canReadContent() {
		if version != nil {
			if version.Author != nil {
				output.Author = version.Author.Name
			}
			fields, err := documentForAgent(&detail.ContentType, version.Document)
			if err != nil {
				return entryOutput{}, err
			}
			output.Fields = fields
		}
		for key, terms := range taxonomies {
			output.Taxonomies[key] = summarizeTerms(terms)
		}
	} else {
		output.Title, output.Slug, output.ContentHidden = "", "", true
	}

	workflows, err := s.contentService(ctx, c).GetWorkflows(c.site.ID)
	if err != nil {
		return entryOutput{}, toolError(err, "workflow")
	}
	for i := range workflows {
		workflow := &workflows[i]
		if detail.ContentType.WorkflowDefinitionID == nil || workflow.ID != *detail.ContentType.WorkflowDefinitionID {
			continue
		}
		for _, transition := range workflow.Transitions {
			if transition.FromStageKey == entry.CurrentStageKey {
				output.AvailableTransitions = append(output.AvailableTransitions, c.describeTransition(workflow, transition))
			}
		}
	}
	return output, nil
}

func summarizeTerms(terms []models.TaxonomyTerm) []termSummary {
	result := make([]termSummary, 0, len(terms))
	for _, term := range terms {
		summary := termSummary{ID: term.ID.String(), Name: term.Name, Slug: term.Slug}
		if term.ParentID != nil {
			summary.ParentID = term.ParentID.String()
		}
		result = append(result, summary)
	}
	return result
}

type listVersionsInput struct {
	Site    string `json:"site" jsonschema:"site id from list_sites"`
	Type    string `json:"type" jsonschema:"content type key"`
	EntryID string `json:"entry_id"`
	Limit   int    `json:"limit,omitempty" jsonschema:"page size, 1 to 100, default 20"`
	Offset  int    `json:"offset,omitempty"`
}

type versionSummary struct {
	ID             string `json:"id"`
	VersionNumber  int    `json:"version_number"`
	TransitionKind string `json:"transition_kind"`
	Stage          string `json:"stage"`
	CreatedBy      string `json:"created_by,omitempty"`
	CreatedVia     string `json:"created_via,omitempty" jsonschema:"the AI app that wrote this version, if any"`
	CreatedAt      string `json:"created_at"`
}

type listVersionsOutput struct {
	Versions []versionSummary `json:"versions"`
	Total    int64            `json:"total"`
}

func (s *Server) listVersions(ctx context.Context, req *mcp.CallToolRequest, input listVersionsInput) (listVersionsOutput, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeContentRead, middleware.PermViewContent)
	if err != nil {
		return listVersionsOutput{}, err
	}
	limit, offset := pageBounds(input.Limit, input.Offset)
	versions, total, err := s.contentService(ctx, c).ListVersions(c.site.ID, input.Type, input.EntryID, limit, offset)
	if err != nil {
		return listVersionsOutput{}, toolError(err, "entry")
	}
	output := listVersionsOutput{Versions: []versionSummary{}, Total: total}
	for _, version := range versions {
		summary := versionSummary{
			ID:             version.ID.String(),
			VersionNumber:  version.VersionNumber,
			TransitionKind: version.TransitionKind,
			Stage:          version.StageKey,
			CreatedVia:     version.CreatedVia,
			CreatedAt:      formatTime(&version.CreatedAt),
		}
		if version.CreatedBy != nil {
			summary.CreatedBy = *version.CreatedBy
		}
		output.Versions = append(output.Versions, summary)
	}
	return output, nil
}

type compareVersionsInput struct {
	Site            string `json:"site" jsonschema:"site id from list_sites"`
	Type            string `json:"type" jsonschema:"content type key"`
	EntryID         string `json:"entry_id"`
	BaseVersionID   string `json:"base_version_id"`
	TargetVersionID string `json:"target_version_id"`
}

type versionDetail struct {
	ID            string         `json:"id"`
	VersionNumber int            `json:"version_number"`
	CreatedVia    string         `json:"created_via,omitempty"`
	CreatedAt     string         `json:"created_at"`
	Fields        map[string]any `json:"fields"`
}

type compareVersionsOutput struct {
	Base                versionDetail `json:"base"`
	Target              versionDetail `json:"target"`
	ChangedFields       []string      `json:"changed_fields"`
	ChangedTaxonomyKeys []string      `json:"changed_taxonomies"`
	ChangedSettings     []string      `json:"changed_settings" jsonschema:"what else changed: author, show_author, or published_at"`
}

func (s *Server) compareVersions(ctx context.Context, req *mcp.CallToolRequest, input compareVersionsInput) (compareVersionsOutput, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeContentRead, middleware.PermViewContent)
	if err != nil {
		return compareVersionsOutput{}, err
	}
	content := s.contentService(ctx, c)
	contentType, err := content.GetContentType(c.site.ID, input.Type)
	if err != nil {
		return compareVersionsOutput{}, toolError(err, "content type")
	}
	comparison, err := content.CompareVersions(c.site.ID, input.Type, input.EntryID, input.BaseVersionID, input.TargetVersionID)
	if err != nil {
		return compareVersionsOutput{}, toolError(err, "version")
	}
	describe := func(version models.ContentVersion) (versionDetail, error) {
		fields, err := documentForAgent(contentType, version.Document)
		return versionDetail{
			ID:            version.ID.String(),
			VersionNumber: version.VersionNumber,
			CreatedVia:    version.CreatedVia,
			CreatedAt:     formatTime(&version.CreatedAt),
			Fields:        fields,
		}, err
	}
	base, err := describe(comparison.BaseVersion)
	if err != nil {
		return compareVersionsOutput{}, err
	}
	target, err := describe(comparison.TargetVersion)
	if err != nil {
		return compareVersionsOutput{}, err
	}
	return compareVersionsOutput{
		Base:                base,
		Target:              target,
		ChangedFields:       append([]string{}, comparison.ChangedFieldKeys...),
		ChangedTaxonomyKeys: append([]string{}, comparison.ChangedTaxonomyKeys...),
		ChangedSettings:     append([]string{}, comparison.ChangedSettings...),
	}, nil
}

type createDraftInput struct {
	Site            string              `json:"site" jsonschema:"site id from list_sites"`
	Type            string              `json:"type" jsonschema:"content type key"`
	Fields          map[string]any      `json:"fields" jsonschema:"field values keyed by field key; rich text as Markdown"`
	Slug            string              `json:"slug,omitempty" jsonschema:"leave empty to derive it from the title"`
	TaxonomyTermIDs map[string][]string `json:"taxonomy_term_ids,omitempty" jsonschema:"term ids keyed by taxonomy key"`
	RichTextFormat  string              `json:"rich_text_format,omitempty" jsonschema:"markdown (default) or html"`
	Locale          string              `json:"locale,omitempty" jsonschema:"locale code from get_site_schema; default is the site's default locale"`
	IdempotencyKey  string              `json:"idempotency_key,omitempty" jsonschema:"any unique string; repeating it returns the first result instead of creating a duplicate"`
}

func (s *Server) createDraft(ctx context.Context, req *mcp.CallToolRequest, input createDraftInput) (entryOutput, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeContentWrite, middleware.PermCreateContent)
	if err != nil {
		return entryOutput{}, err
	}
	return idempotent(ctx, s, c, input.IdempotencyKey, input, func(ctx context.Context) (entryOutput, error) {
		if err := s.beginWrite(c); err != nil {
			return entryOutput{}, err
		}
		content := s.contentService(ctx, c)
		contentType, err := content.GetContentType(c.site.ID, input.Type)
		if err != nil {
			return entryOutput{}, toolError(err, "content type")
		}
		document, err := documentFromAgent(contentType, input.Fields, input.RichTextFormat, nil)
		if err != nil {
			return entryOutput{}, err
		}
		detail, err := content.CreateContentEntry(c.site.ID, input.Type, c.principal.User.ID, services.ContentEntryInput{
			Slug:            valueconv.OptionalString(input.Slug),
			Document:        document,
			TaxonomyTermIDs: input.TaxonomyTermIDs,
			Locale:          strings.TrimSpace(input.Locale),
		})
		if err != nil {
			return entryOutput{}, toolError(err, "content type")
		}
		middleware.InvalidateSiteResponseCache(c.site.ID)
		c.audit(models.AuditActionCreate, "content", detail.Entry.ID.String(), map[string]interface{}{
			"title": detail.Entry.DisplayTitle,
			"type":  input.Type,
		})
		output, err := s.presentEntry(ctx, c, detail, "draft")
		if err != nil {
			return entryOutput{}, afterWrite(fmt.Errorf("the draft was created as entry %s, but it could not be read back (%v); read it with get_entry instead of creating it again", detail.Entry.ID, err))
		}
		return output, nil
	})
}

type createTranslationInput struct {
	Site            string              `json:"site" jsonschema:"site id from list_sites"`
	Type            string              `json:"type" jsonschema:"content type key of a localized type"`
	EntryID         string              `json:"entry_id" jsonschema:"the entry to translate"`
	Locale          string              `json:"locale" jsonschema:"locale code of the new translation"`
	Fields          map[string]any      `json:"fields,omitempty" jsonschema:"translated field values; fields you leave out keep the source entry's value, and shared fields always come from the source"`
	Slug            string              `json:"slug,omitempty" jsonschema:"slug in the new locale; leave empty to keep the source slug"`
	TaxonomyTermIDs map[string][]string `json:"taxonomy_term_ids,omitempty" jsonschema:"replacement term ids for the taxonomies you pass; others are copied from the source"`
	RichTextFormat  string              `json:"rich_text_format,omitempty" jsonschema:"markdown (default) or html"`
	IdempotencyKey  string              `json:"idempotency_key,omitempty" jsonschema:"any unique string; repeating it returns the first result instead of creating a duplicate"`
}

// createTranslation adds a locale to an entry. The app translates the text
// itself and passes it as fields; the CMS never calls its own AI here.
func (s *Server) createTranslation(ctx context.Context, req *mcp.CallToolRequest, input createTranslationInput) (entryOutput, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeContentWrite, middleware.PermCreateContent)
	if err != nil {
		return entryOutput{}, err
	}
	if strings.TrimSpace(input.Locale) == "" {
		return entryOutput{}, errors.New("locale is required")
	}
	return idempotent(ctx, s, c, input.IdempotencyKey, input, func(ctx context.Context) (entryOutput, error) {
		if err := s.beginWrite(c); err != nil {
			return entryOutput{}, err
		}
		content := s.contentService(ctx, c)
		contentType, seed, err := content.LoadTranslationSeed(c.site.ID, input.Type, input.EntryID)
		if err != nil {
			return entryOutput{}, toolError(err, "entry")
		}
		// Shared fields hold one value for every translation, so values the
		// app passed for them are dropped and reported back, not applied.
		fields := input.Fields
		var ignored []string
		for _, key := range seed.SharedFields {
			if _, ok := fields[key]; !ok {
				continue
			}
			if len(ignored) == 0 {
				fields = maps.Clone(input.Fields)
			}
			delete(fields, key)
			ignored = append(ignored, key)
		}
		changes, err := documentFromAgent(contentType, fields, input.RichTextFormat, seed.Document)
		if err != nil {
			return entryOutput{}, err
		}
		for key, value := range changes {
			seed.Document[key] = value
		}
		for key, ids := range input.TaxonomyTermIDs {
			seed.TaxonomyTermIDs[key] = ids
		}
		slug := strings.TrimSpace(input.Slug)
		if slug == "" {
			slug = seed.Slug
		}
		detail, err := content.CreateContentEntry(c.site.ID, input.Type, c.principal.User.ID, services.ContentEntryInput{
			Slug:            &slug,
			Document:        seed.Document,
			TaxonomyTermIDs: seed.TaxonomyTermIDs,
			Locale:          strings.TrimSpace(input.Locale),
			TranslationOf:   seed.SourceID,
		})
		if err != nil {
			return entryOutput{}, toolError(err, "entry")
		}
		middleware.InvalidateSiteResponseCache(c.site.ID)
		c.audit(models.AuditActionCreate, "content", detail.Entry.ID.String(), map[string]interface{}{
			"title":          detail.Entry.DisplayTitle,
			"type":           input.Type,
			"locale":         detail.Entry.LocaleCode,
			"translation_of": seed.SourceID,
		})
		output, err := s.presentEntry(ctx, c, detail, "draft")
		if err != nil {
			return entryOutput{}, afterWrite(fmt.Errorf("the translation was created as entry %s, but it could not be read back (%v); read it with get_entry instead of creating it again", detail.Entry.ID, err))
		}
		output.IgnoredSharedFields = ignored
		return output, nil
	})
}

type updateDraftInput struct {
	Site            string              `json:"site" jsonschema:"site id from list_sites"`
	Type            string              `json:"type" jsonschema:"content type key"`
	EntryID         string              `json:"entry_id"`
	BaseVersionID   string              `json:"base_version_id" jsonschema:"draft_version_id from get_entry"`
	Fields          map[string]any      `json:"fields" jsonschema:"only the fields to change; rich text as Markdown. A block_list replaces the whole list, so send every item, each with the id you read"`
	Slug            string              `json:"slug,omitempty" jsonschema:"new slug, or empty to keep the current one"`
	TaxonomyTermIDs map[string][]string `json:"taxonomy_term_ids,omitempty" jsonschema:"replacement term ids for the taxonomies you pass; others stay unchanged"`
	RichTextFormat  string              `json:"rich_text_format,omitempty" jsonschema:"markdown (default) or html"`
}

func (s *Server) updateDraft(ctx context.Context, req *mcp.CallToolRequest, input updateDraftInput) (entryOutput, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeContentWrite, middleware.PermEditContent)
	if err != nil {
		return entryOutput{}, err
	}
	if input.BaseVersionID == "" {
		return entryOutput{}, toolError(services.ErrBaseVersionRequired, "entry")
	}
	if err := s.beginWrite(c); err != nil {
		return entryOutput{}, err
	}
	content := s.contentService(ctx, c)
	current, err := content.GetContentEntry(c.site.ID, input.Type, input.EntryID)
	if err != nil {
		return entryOutput{}, toolError(err, "entry")
	}
	if current.DraftVersion == nil {
		return entryOutput{}, errors.New("this entry has no draft; run the start_revision transition (or the workflow's equivalent) first")
	}
	changes, err := documentFromAgent(&current.ContentType, input.Fields, input.RichTextFormat, current.DraftVersion.Document)
	if err != nil {
		return entryOutput{}, err
	}
	document := models.JSONMap{}
	for key, value := range current.DraftVersion.Document {
		document[key] = value
	}
	for key, value := range changes {
		document[key] = value
	}
	detail, err := content.UpdateContentEntry(c.site.ID, input.Type, input.EntryID, c.principal.User.ID, services.ContentEntryInput{
		Slug:            valueconv.OptionalString(input.Slug),
		Document:        document,
		TaxonomyTermIDs: input.TaxonomyTermIDs,
		BaseVersionID:   input.BaseVersionID,
	})
	if err != nil {
		return entryOutput{}, toolError(err, "entry")
	}
	middleware.InvalidateSiteResponseCache(c.site.ID)
	changed := make([]string, 0, len(changes))
	for key := range changes {
		changed = append(changed, key)
	}
	slices.Sort(changed)
	c.audit(models.AuditActionUpdate, "content", detail.Entry.ID.String(), map[string]interface{}{
		"title":          detail.Entry.DisplayTitle,
		"type":           input.Type,
		"changed_fields": changed,
	})
	return s.presentEntry(ctx, c, detail, "draft")
}

type transitionEntryInput struct {
	Site          string `json:"site" jsonschema:"site id from list_sites"`
	Type          string `json:"type" jsonschema:"content type key"`
	EntryID       string `json:"entry_id"`
	Transition    string `json:"transition" jsonschema:"transition key from get_entry available_transitions"`
	BaseVersionID string `json:"base_version_id" jsonschema:"draft_version_id from get_entry, to make sure you act on the version you reviewed"`
	ScheduledAt   string `json:"scheduled_at,omitempty" jsonschema:"RFC 3339 time, for transitions that schedule"`
}

func (s *Server) transitionEntry(ctx context.Context, req *mcp.CallToolRequest, input transitionEntryInput) (entryOutput, error) {
	c, err := s.authorize(ctx, req, input.Site, agentauth.ScopeContentTransition, middleware.PermEditContent)
	if err != nil {
		return entryOutput{}, err
	}
	var scheduledAt *time.Time
	if input.ScheduledAt != "" {
		parsed, err := time.Parse(time.RFC3339, input.ScheduledAt)
		if err != nil {
			return entryOutput{}, fmt.Errorf("scheduled_at must be an RFC 3339 time such as 2026-01-31T09:00:00Z")
		}
		scheduledAt = &parsed
	}
	if err := s.beginWrite(c); err != nil {
		return entryOutput{}, err
	}
	detail, err := s.contentService(ctx, c).TransitionContentEntry(
		c.site.ID, input.Type, input.EntryID, input.Transition,
		c.principal.User.ID, c.role, c.canPublish(), input.BaseVersionID, scheduledAt,
	)
	if err != nil {
		return entryOutput{}, toolError(err, "entry")
	}
	middleware.InvalidateSiteResponseCache(c.site.ID)
	c.audit(models.AuditActionUpdate, "content", detail.Entry.ID.String(), map[string]interface{}{
		"title":      detail.Entry.DisplayTitle,
		"type":       input.Type,
		"transition": input.Transition,
		"stage":      detail.Entry.CurrentStageKey,
	})
	return s.presentEntry(ctx, c, detail, "draft")
}
