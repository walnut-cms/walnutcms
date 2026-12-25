package testsupport

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
)

// PrepareDirectEntries gives entries a test inserts without the content
// service what the service would: the default locale and a translation
// group of their own. Call it before creating the entries.
func PrepareDirectEntries(tb testing.TB, db *gorm.DB, entries ...*models.ContentEntry) {
	tb.Helper()
	groups := make([]models.ContentTranslationGroup, 0, len(entries))
	now := time.Now()
	for _, entry := range entries {
		if entry.LocaleCode == "" {
			entry.LocaleCode = models.DefaultLocaleCode
		}
		if entry.TranslationGroupID != uuid.Nil {
			continue
		}
		entry.TranslationGroupID = uuid.New()
		groups = append(groups, models.ContentTranslationGroup{
			ID: entry.TranslationGroupID, SiteID: entry.SiteID, ContentTypeID: entry.ContentTypeID,
			SharedDocument: models.JSONMap{}, CreatedAt: now,
		})
	}
	if len(groups) == 0 {
		return
	}
	if err := db.CreateInBatches(&groups, 500).Error; err != nil {
		tb.Fatal(err)
	}
}
