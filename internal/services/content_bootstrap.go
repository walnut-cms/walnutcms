package services

import (
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
)

func BootstrapAllSites(db *gorm.DB) error {
	service := NewContentService(db)

	var sites []models.Site
	if err := db.Order("id ASC").Find(&sites).Error; err != nil {
		return err
	}

	for _, site := range sites {
		if err := service.BootstrapSiteDefaults(site.ID); err != nil {
			return err
		}
	}

	return nil
}

func (s *ContentService) BootstrapSiteDefaults(siteID string) error {
	// Sites created before locales existed, and test fixtures, get the
	// default locale here. Site creation sets the chosen one first.
	if err := EnsureDefaultLocale(s.db, siteID, "", ""); err != nil {
		return err
	}
	workflows := []WorkflowDefinitionInput{
		{
			Key:         "editorial_default",
			Name:        "Editorial workflow",
			Description: "Default editorial workflow",
			IsSystem:    true,
			Stages: []WorkflowStageInput{
				{Key: "draft", Name: "Draft", Position: 0, Color: "#6b7280", IsInitial: true},
				{Key: "in_review", Name: "In review", Position: 1, Color: "#d97706"},
				{Key: "scheduled", Name: "Scheduled", Position: 2, Color: "#0891b2"},
				{Key: "published", Name: "Published", Position: 3, Color: "#15803d", IsFinal: true},
			},
			Transitions: []WorkflowTransitionInput{
				{Key: "submit_for_review", Name: "Submit for review", FromStageKey: "draft", ToStageKey: "in_review", AllowedRoles: []string{"author", "editor", "admin", "super_admin"}},
				{Key: "request_changes", Name: "Request changes", FromStageKey: "in_review", ToStageKey: "draft", AllowedRoles: []string{"editor", "admin", "super_admin"}},
				{Key: "schedule_from_draft", Name: "Schedule", FromStageKey: "draft", ToStageKey: "scheduled", AllowedRoles: []string{"editor", "admin", "super_admin"}, RequiresSchedule: true},
				{Key: "schedule_from_review", Name: "Schedule", FromStageKey: "in_review", ToStageKey: "scheduled", AllowedRoles: []string{"editor", "admin", "super_admin"}, RequiresSchedule: true},
				{Key: "publish_from_draft", Name: "Publish", FromStageKey: "draft", ToStageKey: "published", AllowedRoles: []string{"editor", "admin", "super_admin"}},
				{Key: "publish_from_review", Name: "Publish", FromStageKey: "in_review", ToStageKey: "published", AllowedRoles: []string{"editor", "admin", "super_admin"}},
				{Key: transitionUnschedule, Name: "Unschedule and edit", FromStageKey: "scheduled", ToStageKey: "draft", AllowedRoles: []string{"editor", "admin", "super_admin"}},
				{Key: transitionStartRevision, Name: "Start revision", FromStageKey: "published", ToStageKey: "draft", AllowedRoles: []string{"author", "editor", "admin", "super_admin"}},
			},
		},
	}

	// The default workflow and taxonomies belong to the site once seeded:
	// administrators can edit them, so bootstrap only creates missing ones and
	// never rewrites an existing definition on startup.
	for _, workflow := range workflows {
		exists, err := s.siteDefinitionExists(&models.WorkflowDefinition{}, siteID, workflow.Key)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := s.upsertWorkflows(siteID, []WorkflowDefinitionInput{workflow}, true); err != nil {
			return err
		}
	}

	taxonomies := []TaxonomyInput{
		{
			Key:         "categories",
			Name:        "Categories",
			Description: "System article categories",
			Mode:        string(models.TaxonomyModeHierarchical),
			IsSystem:    true,
		},
		{
			Key:         "tags",
			Name:        "Tags",
			Description: "System article tags",
			Mode:        string(models.TaxonomyModeFlat),
			IsSystem:    true,
		},
	}
	for _, taxonomy := range taxonomies {
		exists, err := s.siteDefinitionExists(&models.TaxonomyDefinition{}, siteID, taxonomy.Key)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := s.createOrUpdateTaxonomy(siteID, taxonomy, true); err != nil {
			return err
		}
	}

	schema := models.ContentSchema{
		Fields: []models.ContentField{
			{Key: "title", Label: "Title", Type: "text", Required: true},
			{Key: "excerpt", Label: "Excerpt", Type: "textarea"},
			{Key: "content", Label: "Content", Type: "rich_text", Required: true},
			{Key: "featured_image", Label: "Featured image", Type: "media"},
			{Key: "meta_description", Label: "Meta description", Type: "text"},
		},
	}

	schemaMap, err := schemaToMap(schema)
	if err != nil {
		return err
	}

	// Articles name their author by default. Reconciling the type later leaves
	// a site's own choice alone.
	exists, err := s.siteDefinitionExists(&models.ContentType{}, siteID, "article")
	if err != nil {
		return err
	}
	var bylines *bool
	if !exists {
		bylines = new(true)
	}

	// The article type is a locked system definition, so it is reconciled with
	// this release on every startup; administrators cannot edit it.
	_, err = s.CreateOrUpdateContentType(siteID, ContentTypeInput{
		Key:            "article",
		Name:           "Article",
		Description:    "Default long-form published content type",
		Schema:         schemaMap,
		TitleField:     "title",
		SlugField:      "title",
		IsPublic:       true,
		WorkflowKey:    "editorial_default",
		BylinesEnabled: bylines,
		Taxonomies: []ContentTypeTaxonomyInput{
			{TaxonomyKey: "categories", IsRequired: false, IsMultiple: true, Position: 0},
			{TaxonomyKey: "tags", IsRequired: false, IsMultiple: true, Position: 1},
		},
	}, true)

	return err
}

// siteDefinitionExists reports whether a site already has the keyed definition
// (workflow, taxonomy) that bootstrap would otherwise seed.
func (s *ContentService) siteDefinitionExists(model interface{}, siteID string, key string) (bool, error) {
	var count int64
	if err := s.db.Model(model).Where("site_id = ? AND key = ?", siteID, key).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}
