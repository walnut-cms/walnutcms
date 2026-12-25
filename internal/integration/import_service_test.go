package integration

import (
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func articleDocument(title string) models.JSONMap {
	return models.JSONMap{
		"title":   title,
		"content": models.JSONMap{"type": "doc", "content": []interface{}{models.JSONMap{"type": "paragraph"}}},
	}
}

func TestImportTermsIdempotentWithForwardParents(t *testing.T) {
	env, fixtures := setupSeed(t)
	importService := services.NewImportService(env.DB)

	// Child listed before its parent; parent referenced before it exists.
	inputs := []services.ImportTermInput{
		{ExternalID: "category:11", Name: "Gadgets", Slug: "gadgets", ParentExternalID: "category:10"},
		{ExternalID: "category:10", Name: "Tech", Slug: "tech"},
		// Same slug as the seeded "News" term: must adopt, not duplicate.
		{ExternalID: "category:12", Name: "News", Slug: "news"},
	}

	results, err := importService.UpsertTerms(fixtures.Site.ID, "wordpress", "categories", inputs)
	if err != nil {
		t.Fatalf("UpsertTerms: %v", err)
	}

	if results[0].Action != services.ImportActionCreated {
		t.Errorf("gadgets action = %s, want created (err=%s)", results[0].Action, results[0].Error)
	}
	if results[1].Action != services.ImportActionCreated {
		t.Errorf("tech action = %s, want created", results[1].Action)
	}
	if results[2].Action != services.ImportActionAdopted {
		t.Errorf("news action = %s, want adopted", results[2].Action)
	}
	if results[2].TermID != fixtures.CategoryTerm.ID.String() {
		t.Errorf("news adopted id = %s, want seeded term %s", results[2].TermID, fixtures.CategoryTerm.ID)
	}

	var child models.TaxonomyTerm
	if err := env.DB.First(&child, "id = ?", results[0].TermID).Error; err != nil {
		t.Fatalf("load child term: %v", err)
	}
	if child.ParentID == nil || child.ParentID.String() != results[1].TermID {
		t.Errorf("gadgets parent = %v, want %s", child.ParentID, results[1].TermID)
	}

	rerun, err := importService.UpsertTerms(fixtures.Site.ID, "wordpress", "categories", inputs)
	if err != nil {
		t.Fatalf("UpsertTerms rerun: %v", err)
	}
	for i, result := range rerun {
		if result.Action != services.ImportActionUnchanged {
			t.Errorf("rerun[%d] action = %s, want unchanged", i, result.Action)
		}
	}

	var count int64
	env.DB.Model(&models.TaxonomyTerm{}).Where("taxonomy_definition_id = ? AND slug IN ?", fixtures.CategoriesTax.ID, []string{"gadgets", "tech", "news"}).Count(&count)
	if count != 3 {
		t.Errorf("term count = %d, want 3 (no duplicates)", count)
	}

	renamed, err := importService.UpsertTerms(fixtures.Site.ID, "wordpress", "categories", []services.ImportTermInput{
		{ExternalID: "category:10", Name: "Technology", Slug: "tech"},
	})
	if err != nil {
		t.Fatalf("UpsertTerms rename: %v", err)
	}
	if renamed[0].Action != services.ImportActionUpdated {
		t.Errorf("rename action = %s, want updated", renamed[0].Action)
	}
}

func TestImportTermsCrossBatchParentReconcile(t *testing.T) {
	// Mirrors the sidecar's batching: when a child is sent in an earlier batch
	// than its parent, the result carries a TermID plus a "left unparented"
	// warning. Re-sending after the parent exists must wire the link.
	env, fixtures := setupSeed(t)
	importService := services.NewImportService(env.DB)

	first, err := importService.UpsertTerms(fixtures.Site.ID, "wordpress", "categories", []services.ImportTermInput{
		{ExternalID: "category:child", Name: "Child", Slug: "child", ParentExternalID: "category:parent"},
	})
	if err != nil {
		t.Fatalf("UpsertTerms batch 1: %v", err)
	}
	if first[0].TermID == "" {
		t.Fatalf("child should be created even when parent is missing: %+v", first[0])
	}
	if first[0].Error == "" {
		t.Errorf("expected an unparented warning, got none")
	}
	var child models.TaxonomyTerm
	env.DB.First(&child, "id = ?", first[0].TermID)
	if child.ParentID != nil {
		t.Errorf("child should be unparented after batch 1, got parent %v", child.ParentID)
	}

	if _, err := importService.UpsertTerms(fixtures.Site.ID, "wordpress", "categories", []services.ImportTermInput{
		{ExternalID: "category:parent", Name: "Parent", Slug: "parent"},
	}); err != nil {
		t.Fatalf("UpsertTerms batch 2: %v", err)
	}

	// Reconcile: re-send the child; the parent now has a ref and gets wired.
	reconcile, err := importService.UpsertTerms(fixtures.Site.ID, "wordpress", "categories", []services.ImportTermInput{
		{ExternalID: "category:child", Name: "Child", Slug: "child", ParentExternalID: "category:parent"},
	})
	if err != nil {
		t.Fatalf("UpsertTerms reconcile: %v", err)
	}
	if reconcile[0].Error != "" {
		t.Errorf("child still unparented after reconcile: %s", reconcile[0].Error)
	}

	env.DB.First(&child, "id = ?", first[0].TermID)
	parentInternal, _, _ := importService.LookupImportRef(fixtures.Site.ID, "wordpress", models.ImportRefKindTerm, "category:parent")
	if child.ParentID == nil || child.ParentID.String() != parentInternal {
		t.Errorf("child parent = %v, want %s", child.ParentID, parentInternal)
	}
}

func TestImportEntriesLifecycle(t *testing.T) {
	env, fixtures := setupSeed(t)
	importService := services.NewImportService(env.DB)

	_, err := importService.UpsertTerms(fixtures.Site.ID, "wordpress", "tags", []services.ImportTermInput{
		{ExternalID: "post_tag:5", Name: "Migrated", Slug: "migrated"},
	})
	if err != nil {
		t.Fatalf("UpsertTerms: %v", err)
	}

	historical := time.Date(2019, 5, 4, 10, 30, 0, 0, time.UTC)
	future := time.Now().Add(48 * time.Hour).Truncate(time.Second).UTC()

	inputs := []services.ImportEntryInput{
		{
			ExternalID:  "post:100",
			Slug:        "old-post",
			Title:       "Old Post",
			Document:    articleDocument("Old Post"),
			Status:      "published",
			PublishedAt: &historical,
			AuthorEmail: "  Author@Example.COM  ",
			TaxonomyTermExternalIDs: map[string][]string{
				"tags": {"post_tag:5", "post_tag:404"},
			},
		},
		{
			ExternalID: "post:101",
			Slug:       "wip-post",
			Title:      "WIP Post",
			Document:   articleDocument("WIP Post"),
			Status:     "draft",
		},
		{
			ExternalID:  "post:102",
			Slug:        "future-post",
			Title:       "Future Post",
			Document:    articleDocument("Future Post"),
			Status:      "scheduled",
			ScheduledAt: &future,
		},
		{
			// Slug collides with the seeded "hello-world" entry.
			ExternalID: "post:103",
			Slug:       "hello-world",
			Title:      "Hello World Imported",
			Document:   articleDocument("Hello World Imported"),
			Status:     "draft",
		},
		{
			ExternalID: "post:104",
			Title:      "Bad Status",
			Document:   articleDocument("Bad Status"),
			Status:     "pending",
		},
	}

	results, err := importService.UpsertEntries(fixtures.Site.ID, "article", "wordpress", fixtures.Admin.ID, inputs)
	if err != nil {
		t.Fatalf("UpsertEntries: %v", err)
	}

	// post:100 — published with historical date and resolved author.
	if results[0].Action != services.ImportActionCreated {
		t.Fatalf("post:100 action = %s (%s)", results[0].Action, results[0].Error)
	}
	if len(results[0].Warnings) != 1 {
		t.Errorf("post:100 warnings = %v, want one for missing tag", results[0].Warnings)
	}
	var published models.ContentEntry
	if err := env.DB.First(&published, "id = ?", results[0].EntryID).Error; err != nil {
		t.Fatalf("load published entry: %v", err)
	}
	if published.CurrentStageKey != "published" {
		t.Errorf("stage = %s, want published", published.CurrentStageKey)
	}
	if published.PublishedAt == nil || !published.PublishedAt.Equal(historical) {
		t.Errorf("published_at = %v, want historical %v", published.PublishedAt, historical)
	}
	if published.PublishedVersionID == nil {
		t.Errorf("published_version_id is nil")
	}
	if published.AuthorID == nil || *published.AuthorID != fixtures.Author.ID {
		t.Errorf("author_id = %v, want author %s", published.AuthorID, fixtures.Author.ID)
	}
	if published.CreatedBy == nil || *published.CreatedBy != fixtures.Admin.ID {
		t.Errorf("created_by = %v, want the importing admin %s", published.CreatedBy, fixtures.Admin.ID)
	}
	// The original date is what readers see. When it went live here is kept too.
	if published.LastPublishedAt == nil || !published.LastPublishedAt.After(historical) {
		t.Errorf("last_published_at = %v, want the time of the import", published.LastPublishedAt)
	}

	// post:101 — draft.
	var draft models.ContentEntry
	env.DB.First(&draft, "id = ?", results[1].EntryID)
	if draft.CurrentStageKey != "draft" || draft.PublishedVersionID != nil {
		t.Errorf("draft stage=%s published_version=%v", draft.CurrentStageKey, draft.PublishedVersionID)
	}

	// post:102 — scheduled, picked up by the existing scheduler query shape.
	var scheduled models.ContentEntry
	env.DB.First(&scheduled, "id = ?", results[2].EntryID)
	if scheduled.CurrentStageKey != "scheduled" || scheduled.ScheduledVersionID == nil {
		t.Errorf("scheduled stage=%s scheduled_version=%v", scheduled.CurrentStageKey, scheduled.ScheduledVersionID)
	}
	if scheduled.ScheduledAt == nil || !scheduled.ScheduledAt.Equal(future) {
		t.Errorf("scheduled_at = %v, want %v", scheduled.ScheduledAt, future)
	}

	// post:103 — slug conflict suffixed.
	if results[3].Slug != "hello-world-2" {
		t.Errorf("conflicting slug = %s, want hello-world-2", results[3].Slug)
	}

	// post:104 — invalid status fails without aborting the batch.
	if results[4].Action != services.ImportActionFailed {
		t.Errorf("post:104 action = %s, want failed", results[4].Action)
	}

	rerun, err := importService.UpsertEntries(fixtures.Site.ID, "article", "wordpress", fixtures.Admin.ID, inputs[:4])
	if err != nil {
		t.Fatalf("UpsertEntries rerun: %v", err)
	}
	for i, result := range rerun {
		if result.Action != services.ImportActionUnchanged {
			t.Errorf("rerun[%d] action = %s, want unchanged (%s)", i, result.Action, result.Error)
		}
	}

	changed := inputs[0]
	changed.Document = articleDocument("Old Post Revised")
	changed.Title = "Old Post Revised"
	updated, err := importService.UpsertEntries(fixtures.Site.ID, "article", "wordpress", fixtures.Admin.ID, []services.ImportEntryInput{changed})
	if err != nil {
		t.Fatalf("UpsertEntries update: %v", err)
	}
	if updated[0].Action != services.ImportActionUpdated {
		t.Fatalf("update action = %s (%s)", updated[0].Action, updated[0].Error)
	}
	if updated[0].EntryID != results[0].EntryID {
		t.Errorf("update created a new entry %s, want %s", updated[0].EntryID, results[0].EntryID)
	}
	var versionCount int64
	env.DB.Model(&models.ContentVersion{}).Where("content_entry_id = ?", results[0].EntryID).Count(&versionCount)
	if versionCount != 2 {
		t.Errorf("version count = %d, want 2", versionCount)
	}

	env.DB.First(&published, "id = ?", results[0].EntryID)
	if published.PublishedAt == nil || !published.PublishedAt.Equal(historical) {
		t.Errorf("published_at after update = %v, want %v", published.PublishedAt, historical)
	}

	var entryCount int64
	env.DB.Model(&models.ContentEntry{}).Where("site_id = ?", fixtures.Site.ID).Count(&entryCount)
	if entryCount != 6 {
		t.Errorf("entry count = %d, want 6", entryCount)
	}
}

func TestImportRefsSurviveAndList(t *testing.T) {
	env, fixtures := setupSeed(t)
	importService := services.NewImportService(env.DB)

	if err := importService.RecordImportRef(fixtures.Site.ID, "wordpress", models.ImportRefKindAsset, "media:1", fixtures.Asset.ID.String(), "abc"); err != nil {
		t.Fatalf("RecordImportRef: %v", err)
	}

	internalID, checksum, err := importService.LookupImportRef(fixtures.Site.ID, "wordpress", models.ImportRefKindAsset, "media:1")
	if err != nil || internalID != fixtures.Asset.ID.String() || checksum != "abc" {
		t.Errorf("LookupImportRef = (%s, %s, %v)", internalID, checksum, err)
	}

	page, err := importService.ListImportRefs(fixtures.Site.ID, "wordpress", models.ImportRefKindAsset, "", 10)
	if err != nil || len(page.Refs) != 1 {
		t.Errorf("ListImportRefs = %v, err %v", page, err)
	}
}

func TestImportEntriesAuthorFallbackAndReassign(t *testing.T) {
	env, fixtures := setupSeed(t)
	importService := services.NewImportService(env.DB)

	inputs := []services.ImportEntryInput{
		{
			// The mapped author does not exist: the default author is used.
			ExternalID:          "post:200",
			Title:               "Mapped To Missing",
			Document:            articleDocument("Mapped To Missing"),
			Status:              "draft",
			AuthorEmail:         "missing@example.com",
			FallbackAuthorEmail: "author@example.com",
		},
		{
			// No author mapping on the first run.
			ExternalID: "post:201",
			Title:      "Unmapped",
			Document:   articleDocument("Unmapped"),
			Status:     "draft",
		},
	}
	results, err := importService.UpsertEntries(fixtures.Site.ID, "article", "wordpress", fixtures.Admin.ID, inputs)
	if err != nil {
		t.Fatalf("UpsertEntries: %v", err)
	}
	authorOf := func(entryID string) string {
		t.Helper()
		var entry models.ContentEntry
		if err := env.DB.First(&entry, "id = ?", entryID).Error; err != nil {
			t.Fatalf("load entry: %v", err)
		}
		if entry.CreatedBy == nil || *entry.CreatedBy != fixtures.Admin.ID {
			t.Errorf("created_by = %v, want the importing admin %s", entry.CreatedBy, fixtures.Admin.ID)
		}
		if entry.AuthorID == nil {
			return ""
		}
		return *entry.AuthorID
	}
	if got := authorOf(results[0].EntryID); got != fixtures.Author.ID {
		t.Errorf("post:200 author = %s, want default author %s", got, fixtures.Author.ID)
	}
	if len(results[0].Warnings) != 1 {
		t.Errorf("post:200 warnings = %v, want one about the missing author", results[0].Warnings)
	}
	if got := authorOf(results[1].EntryID); got != fixtures.Admin.ID {
		t.Errorf("post:201 author = %s, want importing admin %s", got, fixtures.Admin.ID)
	}

	// A re-run with a corrected author map reassigns the entry it created.
	remapped := inputs[1]
	remapped.AuthorEmail = "author@example.com"
	rerun, err := importService.UpsertEntries(fixtures.Site.ID, "article", "wordpress", fixtures.Admin.ID, []services.ImportEntryInput{remapped})
	if err != nil {
		t.Fatalf("UpsertEntries rerun: %v", err)
	}
	if rerun[0].Action != services.ImportActionUpdated {
		t.Fatalf("rerun action = %s (%s)", rerun[0].Action, rerun[0].Error)
	}
	if got := authorOf(results[1].EntryID); got != fixtures.Author.ID {
		t.Errorf("post:201 author after remap = %s, want %s", got, fixtures.Author.ID)
	}

	// The byline is public, so an import credits only people the editor could
	// pick: not an admin of other sites, nor a disabled account.
	if err := env.DB.Delete(&models.UserSite{}, "site_id = ? AND user_id = ?", fixtures.Site.ID, fixtures.Admin.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Create(&models.UserSite{UserID: fixtures.DisabledUser.ID, SiteID: fixtures.Site.ID, Role: string(models.RoleAuthor)}).Error; err != nil {
		t.Fatal(err)
	}
	for _, email := range []string{fixtures.Admin.Email, fixtures.DisabledUser.Email} {
		input := inputs[0]
		input.ExternalID, input.AuthorEmail = "post:"+email, email
		results, err := importService.UpsertEntries(fixtures.Site.ID, "article", "wordpress", fixtures.Admin.ID, []services.ImportEntryInput{input})
		if err != nil {
			t.Fatalf("UpsertEntries: %v", err)
		}
		if got := authorOf(results[0].EntryID); got != fixtures.Author.ID || len(results[0].Warnings) != 1 {
			t.Errorf("author %s was credited as %s (warnings %v), want the default author", email, got, results[0].Warnings)
		}
	}
}
