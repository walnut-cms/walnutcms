package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestAnalyticsSummarizesActivityAndAPIUsage(t *testing.T) {
	env, fixtures := setupSeed(t)
	ctx := context.Background()

	publicGet := func(path, apiKey string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
		env.Router.ServeHTTP(httptest.NewRecorder(), req)
	}
	publicGet("/api/v1/site-1/content/article", fixtures.APIKeySecret)
	publicGet("/api/v1/site-1/content/article", fixtures.APIKeySecret)
	publicGet("/api/v1/site-1/content/article", "")
	publicGet("/api/v1/unknown-site/content/article", fixtures.APIKeySecret)
	if err := services.FlushAPIUsageWithDB(ctx, env.DB); err != nil {
		t.Fatal(err)
	}
	// A second flush adds to the existing hourly rows instead of replacing them.
	publicGet("/api/v1/site-1/content/article", fixtures.APIKeySecret)
	services.RecordAPIUsage("deleted-site", models.APIUsageProtocolREST, "", "", http.StatusOK, false, 0, time.Now())
	if err := services.FlushAPIUsageWithDB(ctx, env.DB); err != nil {
		t.Fatalf("rows for missing sites must be discarded, not fail the flush: %v", err)
	}

	var rows []models.APIUsageHourly
	if err := env.DB.Order("status_class").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected one success row and one unauthorized row, got %#v", rows)
	}
	if ok := rows[0]; ok.SiteID != fixtures.Site.ID || ok.TypeKey != "article" || ok.APIKeyID != fixtures.APIKey.ID || ok.Requests != 3 {
		t.Fatalf("success row = %#v", ok)
	}
	if denied := rows[1]; denied.StatusClass != 4 || denied.TypeKey != "" || denied.APIKeyID != "" || denied.Requests != 1 {
		t.Fatalf("unauthorized row = %#v", denied)
	}

	if rr := env.Request(t, http.MethodGet, "/api/admin/site-1/analytics", nil, &fixtures.Viewer); rr.Code != http.StatusForbidden {
		t.Fatalf("viewer must not see analytics by default, got %d", rr.Code)
	}
	if rr := env.Request(t, http.MethodGet, "/api/admin/site-1/analytics?range=14", nil, &fixtures.Admin); rr.Code != http.StatusBadRequest {
		t.Fatalf("unsupported range must be rejected, got %d", rr.Code)
	}
	rr := env.Request(t, http.MethodGet, "/api/admin/site-1/analytics?range=7&tz=Asia/Kolkata", nil, &fixtures.Admin)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var decoded struct {
		Data services.SiteAnalytics `json:"data"`
	}
	testsupport.DecodeJSON(t, rr, &decoded)
	summary := decoded.Data
	if summary.RangeDays != 7 || summary.Timezone != "Asia/Kolkata" || len(summary.API.Daily) != 7 || len(summary.Content.PublishedDaily) != 7 {
		t.Fatalf("unexpected window: %#v", summary)
	}
	if summary.API.Requests != 4 || summary.API.ClientErrors != 1 {
		t.Fatalf("api totals = %#v", summary.API)
	}
	if len(summary.API.ContentTypes) != 1 || summary.API.ContentTypes[0].Label != fixtures.ArticleType.Name || summary.API.ContentTypes[0].Requests != 3 {
		t.Fatalf("content type breakdown = %#v", summary.API.ContentTypes)
	}
	if len(summary.API.APIKeys) != 2 || summary.API.APIKeys[0].Label != fixtures.APIKey.Name || summary.API.APIKeys[1].Label != "No API key" {
		t.Fatalf("api key breakdown = %#v", summary.API.APIKeys)
	}
	if summary.Assets.Total != 1 || summary.Content.Published < 1 {
		t.Fatalf("activity totals = assets %#v content %#v", summary.Assets, summary.Content)
	}

	if err := services.DeleteExpiredAPIUsageForTests(ctx, env.DB, time.Now().Add(91*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var remaining int64
	if err := env.DB.Model(&models.APIUsageHourly{}).Count(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("expected expired usage rows to be deleted, %d remain", remaining)
	}
}
