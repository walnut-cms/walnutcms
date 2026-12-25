package integration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestAssetStatsAndTypeFilter(t *testing.T) {
	env, fixtures := setupSeed(t)

	// Seed has one image asset at the root; add a PDF inside a folder so both
	// the type breakdown and per-folder counts have something to distinguish.
	folder := models.AssetFolder{SiteID: fixtures.Site.ID, Name: "Reports"}
	if err := env.DB.Create(&folder).Error; err != nil {
		t.Fatalf("failed to create folder: %v", err)
	}
	pdf := models.Asset{
		ID:         uuid.New(),
		SiteID:     fixtures.Site.ID,
		Filename:   "report.pdf",
		StorageKey: "uploads/report.pdf",
		URL:        "https://cdn.example.com/report.pdf",
		MimeType:   "application/pdf",
		SizeBytes:  2048,
		UploadedBy: fixtures.Admin.Email,
		FolderID:   &folder.ID,
	}
	if err := env.DB.Create(&pdf).Error; err != nil {
		t.Fatalf("failed to create pdf asset: %v", err)
	}

	stats := env.Request(t, http.MethodGet, "/api/admin/site-1/assets/stats", nil, &fixtures.Editor)
	if stats.Code != http.StatusOK {
		t.Fatalf("expected 200 from stats, got %d: %s", stats.Code, stats.Body.String())
	}
	var decoded struct {
		Data struct {
			Total      int64 `json:"total"`
			TotalBytes int64 `json:"total_bytes"`
			Types      struct {
				Image    int64 `json:"image"`
				Document int64 `json:"document"`
			} `json:"types"`
			Folders []struct {
				FolderID *string `json:"folder_id"`
				Count    int64   `json:"count"`
			} `json:"folders"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, stats, &decoded)

	if decoded.Data.Total != 2 || decoded.Data.TotalBytes != 1024+2048 {
		t.Fatalf("unexpected totals: %+v", decoded.Data)
	}
	if decoded.Data.Types.Image != 1 || decoded.Data.Types.Document != 1 {
		t.Fatalf("unexpected type breakdown: %+v", decoded.Data.Types)
	}
	rootCount, folderCount := int64(-1), int64(-1)
	for _, f := range decoded.Data.Folders {
		if f.FolderID == nil {
			rootCount = f.Count
		} else if *f.FolderID == folder.ID.String() {
			folderCount = f.Count
		}
	}
	if rootCount != 1 || folderCount != 1 {
		t.Fatalf("unexpected folder counts (root=%d folder=%d): %+v", rootCount, folderCount, decoded.Data.Folders)
	}

	images := env.Request(t, http.MethodGet, "/api/admin/site-1/assets?type=image", nil, &fixtures.Editor)
	if images.Code != http.StatusOK ||
		!strings.Contains(images.Body.String(), fixtures.Asset.ID.String()) ||
		strings.Contains(images.Body.String(), pdf.ID.String()) {
		t.Fatalf("unexpected image listing: %d %s", images.Code, images.Body.String())
	}
	docs := env.Request(t, http.MethodGet, "/api/admin/site-1/assets?type=document", nil, &fixtures.Editor)
	if docs.Code != http.StatusOK ||
		!strings.Contains(docs.Body.String(), pdf.ID.String()) ||
		strings.Contains(docs.Body.String(), fixtures.Asset.ID.String()) {
		t.Fatalf("unexpected document listing: %d %s", docs.Code, docs.Body.String())
	}

	asset := env.Request(t, http.MethodGet, "/api/admin/site-1/assets/"+pdf.ID.String(), nil, &fixtures.Editor)
	if asset.Code != http.StatusOK || !strings.Contains(asset.Body.String(), pdf.ID.String()) {
		t.Fatalf("unexpected direct asset response: %d %s", asset.Code, asset.Body.String())
	}
}
