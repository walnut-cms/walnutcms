package services

import (
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

// SiteDeletionBlockers enumerates tenant data that prevents site deletion.
// Bootstrap-only config (system workflows, taxonomies, content types) is not a blocker.
type SiteDeletionBlockers struct {
	WorkflowDefinitions  int64 `json:"workflow_definitions"`
	TaxonomyDefinitions  int64 `json:"taxonomy_definitions"`
	TaxonomyTerms        int64 `json:"taxonomy_terms"`
	ContentTypes         int64 `json:"content_types"`
	ContentEntries       int64 `json:"content_entries"`
	Assets               int64 `json:"assets"`
	AssetFolders         int64 `json:"asset_folders"`
	Forms                int64 `json:"forms"`
	FormResponses        int64 `json:"form_responses"`
	Webhooks             int64 `json:"webhooks"`
	APIKeys              int64 `json:"api_keys"`
	Memberships          int64 `json:"memberships"`
	SiteScopedPlugins    int64 `json:"site_scoped_plugins"`
	PluginJobs           int64 `json:"plugin_jobs"`
	ImportRefs           int64 `json:"import_refs"`
	SiteAPICachePolicies int64 `json:"site_api_cache_policies"`
}

// SiteDeletionBlocker is one positive blocker count in the stable public
// response order. Zero-count categories are intentionally omitted.
type SiteDeletionBlocker struct {
	Kind  string `json:"kind"`
	Count int64  `json:"count"`
}

func (b SiteDeletionBlockers) HasBlockers() bool {
	return b.WorkflowDefinitions > 0 ||
		b.TaxonomyDefinitions > 0 ||
		b.TaxonomyTerms > 0 ||
		b.ContentTypes > 0 ||
		b.ContentEntries > 0 ||
		b.Assets > 0 ||
		b.AssetFolders > 0 ||
		b.Forms > 0 ||
		b.FormResponses > 0 ||
		b.Webhooks > 0 ||
		b.APIKeys > 0 ||
		b.Memberships > 0 ||
		b.SiteScopedPlugins > 0 ||
		b.PluginJobs > 0 ||
		b.ImportRefs > 0 ||
		b.SiteAPICachePolicies > 0
}

func (b SiteDeletionBlockers) PositiveList() []SiteDeletionBlocker {
	ordered := []SiteDeletionBlocker{
		{Kind: "workflow_definitions", Count: b.WorkflowDefinitions},
		{Kind: "taxonomy_definitions", Count: b.TaxonomyDefinitions},
		{Kind: "taxonomy_terms", Count: b.TaxonomyTerms},
		{Kind: "content_types", Count: b.ContentTypes},
		{Kind: "content_entries", Count: b.ContentEntries},
		{Kind: "assets", Count: b.Assets},
		{Kind: "asset_folders", Count: b.AssetFolders},
		{Kind: "forms", Count: b.Forms},
		{Kind: "form_responses", Count: b.FormResponses},
		{Kind: "webhook_endpoints", Count: b.Webhooks},
		{Kind: "site_api_keys", Count: b.APIKeys},
		{Kind: "site_memberships", Count: b.Memberships},
		{Kind: "site_scoped_plugins", Count: b.SiteScopedPlugins},
		{Kind: "plugin_jobs", Count: b.PluginJobs},
		{Kind: "import_references", Count: b.ImportRefs},
		{Kind: "site_api_cache_policies", Count: b.SiteAPICachePolicies},
	}
	positive := make([]SiteDeletionBlocker, 0, len(ordered))
	for _, blocker := range ordered {
		if blocker.Count > 0 {
			positive = append(positive, blocker)
		}
	}
	return positive
}

// SiteDeletionAudit contains request context needed to persist the successful
// deletion event in the same transaction, before the referenced site is gone.
type SiteDeletionAudit struct {
	UserID    string
	IPAddress string
	UserAgent string
}

type ErrSiteNotEmpty struct {
	Blockers SiteDeletionBlockers
}

func (e *ErrSiteNotEmpty) Error() string {
	return "site is not empty"
}

func SiteNotEmptyBlockers(err error) (SiteDeletionBlockers, bool) {
	var target *ErrSiteNotEmpty
	if errors.As(err, &target) {
		return target.Blockers, true
	}
	return SiteDeletionBlockers{}, false
}

// DeleteSiteGuarded deletes a site only when it is empty or bootstrap-only.
// Assets and other user data block deletion; deactivation is the archive path.
func DeleteSiteGuarded(siteID string, audit SiteDeletionAudit) error {
	db := database.GetDB()
	if err := database.RequireCompleteSchemaKnowledge(db); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var site models.Site
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&site, "id = ?", siteID).Error; err != nil {
			return err
		}

		blockers, err := countSiteDeletionBlockers(tx, siteID)
		if err != nil {
			return err
		}
		if blockers.HasBlockers() {
			return &ErrSiteNotEmpty{Blockers: blockers}
		}

		// Bootstrap-only rows are removed explicitly. Tenant foreign keys are the
		// final safeguard.
		if err := purgeBootstrapAndOwnedRows(tx, siteID); err != nil {
			return err
		}

		// Re-check under the same lock to avoid racing writes that introduce
		// blockers (especially assets) between the first count and delete.
		blockers, err = countSiteDeletionBlockers(tx, siteID)
		if err != nil {
			return err
		}
		if blockers.HasBlockers() {
			return &ErrSiteNotEmpty{Blockers: blockers}
		}

		deletionAudit := models.AuditLog{
			Action:     models.AuditActionDelete,
			EntityType: "site",
			EntityID:   siteID,
			IPAddress:  audit.IPAddress,
			UserAgent:  audit.UserAgent,
			NewValues: models.JSONValue{Data: map[string]interface{}{
				"succeeded": true,
				"status":    204,
			}},
		}
		if audit.UserID != "" {
			deletionAudit.UserID = &audit.UserID
		}
		if err := tx.Create(&deletionAudit).Error; err != nil {
			return fmt.Errorf("record site deletion audit: %w", err)
		}

		if err := tx.Delete(&site).Error; err != nil {
			return fmt.Errorf("delete site: %w", err)
		}
		return nil
	})
}

func countSiteDeletionBlockers(tx *gorm.DB, siteID string) (SiteDeletionBlockers, error) {
	var blockers SiteDeletionBlockers
	counts := []struct {
		dest  *int64
		model interface{}
		query string
		args  []interface{}
	}{
		{&blockers.WorkflowDefinitions, &models.WorkflowDefinition{}, "site_id = ? AND is_system = FALSE", []interface{}{siteID}},
		{&blockers.TaxonomyDefinitions, &models.TaxonomyDefinition{}, "site_id = ? AND is_system = FALSE", []interface{}{siteID}},
		{&blockers.TaxonomyTerms, &models.TaxonomyTerm{}, "site_id = ?", []interface{}{siteID}},
		{&blockers.ContentTypes, &models.ContentType{}, "site_id = ? AND is_system = FALSE", []interface{}{siteID}},
		{&blockers.ContentEntries, &models.ContentEntry{}, "site_id = ?", []interface{}{siteID}},
		{&blockers.Assets, &models.Asset{}, "site_id = ?", []interface{}{siteID}},
		{&blockers.AssetFolders, &models.AssetFolder{}, "site_id = ?", []interface{}{siteID}},
		{&blockers.Forms, &models.Form{}, "site_id = ?", []interface{}{siteID}},
		{&blockers.FormResponses, &models.FormResponse{}, "site_id = ?", []interface{}{siteID}},
		{&blockers.Webhooks, &models.WebhookEndpoint{}, "site_id = ?", []interface{}{siteID}},
		{&blockers.APIKeys, &models.SiteAPIKey{}, "site_id = ?", []interface{}{siteID}},
		{&blockers.Memberships, &models.UserSite{}, "site_id = ?", []interface{}{siteID}},
		{&blockers.SiteScopedPlugins, &models.Plugin{}, "site_id = ?", []interface{}{siteID}},
		{&blockers.PluginJobs, &models.PluginJob{}, "site_id = ?", []interface{}{siteID}},
		{&blockers.ImportRefs, &models.ImportRef{}, "site_id = ?", []interface{}{siteID}},
		{&blockers.SiteAPICachePolicies, &models.APICachePolicy{}, "site_id = ?", []interface{}{siteID}},
	}

	for _, item := range counts {
		if err := tx.Model(item.model).Where(item.query, item.args...).Count(item.dest).Error; err != nil {
			return SiteDeletionBlockers{}, err
		}
	}
	return blockers, nil
}

func purgeBootstrapAndOwnedRows(tx *gorm.DB, siteID string) error {
	// Bootstrap content graph only. User-data tables are blockers and must
	// remain empty; assets are never deleted here (no silent S3/R2 cleanup).
	if err := tx.Exec(`
		DELETE FROM content_version_terms
		WHERE content_version_id IN (
			SELECT id FROM content_versions WHERE site_id = ?
		)`, siteID).Error; err != nil {
		return err
	}
	if err := tx.Where("site_id = ?", siteID).Delete(&models.ContentVersion{}).Error; err != nil {
		return err
	}
	if err := tx.Exec(`
		DELETE FROM content_type_taxonomies
		WHERE content_type_id IN (
			SELECT id FROM content_types WHERE site_id = ?
		)`, siteID).Error; err != nil {
		return err
	}
	if err := tx.Where("site_id = ?", siteID).Delete(&models.ContentType{}).Error; err != nil {
		return err
	}
	if err := tx.Where("site_id = ?", siteID).Delete(&models.TaxonomyTerm{}).Error; err != nil {
		return err
	}
	if err := tx.Where("site_id = ?", siteID).Delete(&models.TaxonomyDefinition{}).Error; err != nil {
		return err
	}
	if err := tx.Exec(`
		DELETE FROM workflow_transitions
		WHERE workflow_definition_id IN (
			SELECT id FROM workflow_definitions WHERE site_id = ?
		)`, siteID).Error; err != nil {
		return err
	}
	if err := tx.Exec(`
		DELETE FROM workflow_stages
		WHERE workflow_definition_id IN (
			SELECT id FROM workflow_definitions WHERE site_id = ?
		)`, siteID).Error; err != nil {
		return err
	}
	if err := tx.Where("site_id = ?", siteID).Delete(&models.WorkflowDefinition{}).Error; err != nil {
		return err
	}

	// Orphan operational rows that are not listed blockers but belong to the site.
	if err := tx.Where("site_id = ?", siteID).Delete(&models.WebhookOutboxEvent{}).Error; err != nil {
		return err
	}

	// Plugin settings name their site without a foreign key.
	if err := tx.Where("scope_type = ? AND scope_id = ?", string(models.PluginScopeSite), siteID).
		Delete(&models.PluginConfig{}).Error; err != nil {
		return err
	}

	// Audit logs retain history; clear the site association.
	if err := tx.Model(&models.AuditLog{}).
		Where("site_id = ?", siteID).
		Update("site_id", nil).Error; err != nil {
		return err
	}

	return nil
}
