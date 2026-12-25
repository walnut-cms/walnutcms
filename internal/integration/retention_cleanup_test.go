package integration

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/google/uuid"
)

func TestAuditRetentionForeverBoundaryAndMultipleBatches(t *testing.T) {
	env, fixtures := setupSeed(t)
	now := time.Date(2026, time.August, 11, 12, 0, 0, 0, time.UTC)
	cutoff := now.AddDate(0, 0, -30)
	rows := make([]models.AuditLog, 0, 1003)
	for i := 0; i < 1001; i++ {
		rows = append(rows, models.AuditLog{
			UserID:     &fixtures.Admin.ID,
			SiteID:     &fixtures.Site.ID,
			Action:     models.AuditActionUpdate,
			EntityType: "retention_test",
			EntityID:   fmt.Sprintf("old-%04d", i),
			CreatedAt:  cutoff.Add(-time.Duration(i+1) * time.Second),
		})
	}
	rows = append(rows,
		models.AuditLog{UserID: &fixtures.Admin.ID, SiteID: &fixtures.Site.ID, Action: models.AuditActionUpdate, EntityType: "retention_test", EntityID: "boundary", CreatedAt: cutoff},
		models.AuditLog{UserID: &fixtures.Admin.ID, SiteID: &fixtures.Site.ID, Action: models.AuditActionUpdate, EntityType: "retention_test", EntityID: "new", CreatedAt: cutoff.Add(time.Second)},
	)
	if err := env.DB.CreateInBatches(&rows, 200).Error; err != nil {
		t.Fatalf("create audit rows: %v", err)
	}

	if err := services.DeleteExpiredAuditLogsForTests(context.Background(), env.DB, 0, now); err != nil {
		t.Fatalf("retention forever: %v", err)
	}
	var count int64
	env.DB.Model(&models.AuditLog{}).Where("entity_type = ?", "retention_test").Count(&count)
	if count != 1003 {
		t.Fatalf("retention=0 removed audit rows: got %d", count)
	}

	if err := services.DeleteExpiredAuditLogsForTests(context.Background(), env.DB, 30, now); err != nil {
		t.Fatalf("cleanup audit rows: %v", err)
	}
	env.DB.Model(&models.AuditLog{}).Where("entity_type = ?", "retention_test").Count(&count)
	if count != 2 {
		t.Fatalf("expected exact-cutoff and newer rows to remain, got %d", count)
	}
}

func TestFormSpamRetentionBoundaryLegitimateAndMultipleBatches(t *testing.T) {
	env, fixtures := setupSeed(t)
	now := time.Date(2026, time.August, 11, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-7 * 24 * time.Hour)
	form := models.Form{SiteID: fixtures.Site.ID, Name: "Retention form", Slug: "retention-form", IsActive: true, Schema: models.JSONMap{}}
	if err := env.DB.Create(&form).Error; err != nil {
		t.Fatalf("create form: %v", err)
	}
	rows := make([]models.FormResponse, 0, 1004)
	for i := 0; i < 1001; i++ {
		rows = append(rows, models.FormResponse{
			ID:          uuid.New(),
			FormID:      form.ID,
			SiteID:      fixtures.Site.ID,
			Payload:     models.JSONMap{"test": true},
			IsSpam:      true,
			SubmittedAt: cutoff.Add(-time.Duration(i+1) * time.Second),
		})
	}
	rows = append(rows,
		models.FormResponse{ID: uuid.New(), FormID: form.ID, SiteID: fixtures.Site.ID, Payload: models.JSONMap{}, IsSpam: true, SubmittedAt: cutoff},
		models.FormResponse{ID: uuid.New(), FormID: form.ID, SiteID: fixtures.Site.ID, Payload: models.JSONMap{}, IsSpam: true, SubmittedAt: cutoff.Add(time.Second)},
		models.FormResponse{ID: uuid.New(), FormID: form.ID, SiteID: fixtures.Site.ID, Payload: models.JSONMap{}, IsSpam: false, SubmittedAt: cutoff.Add(-365 * 24 * time.Hour)},
	)
	if err := env.DB.CreateInBatches(&rows, 200).Error; err != nil {
		t.Fatalf("create form responses: %v", err)
	}

	if err := services.DeleteExpiredFormSpamForTests(context.Background(), env.DB, now); err != nil {
		t.Fatalf("cleanup form spam: %v", err)
	}
	var remaining []models.FormResponse
	if err := env.DB.Where("form_id = ?", form.ID).Order("submitted_at").Find(&remaining).Error; err != nil {
		t.Fatalf("load remaining responses: %v", err)
	}
	if len(remaining) != 3 {
		t.Fatalf("expected boundary, young spam, and legitimate response to remain, got %d", len(remaining))
	}
	if remaining[0].IsSpam {
		t.Fatal("legitimate response was deleted")
	}
}
