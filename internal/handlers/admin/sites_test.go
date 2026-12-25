package admin

import (
	"testing"

	"github.com/walnut-cms/walnutcms/internal/config"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func TestPublicAPIBaseURLUsesOnlyConfiguredAppURL(t *testing.T) {
	services.ResetConfigForTests()
	t.Cleanup(services.ResetConfigForTests)
	services.InitConfig(&config.Config{AppURL: "https://cms.example.com/root/"})

	got := buildPublicAPIBaseURL(&models.Site{ID: "site-1", Domain: "tenant-attacker.example"})
	if got != "https://cms.example.com/root/api/v1/site-1" {
		t.Fatalf("generated API URL trusted request/site headers: %q", got)
	}
}

func TestConfiguredAppOriginIsEmptyWithoutConfig(t *testing.T) {
	services.ResetConfigForTests()
	t.Cleanup(services.ResetConfigForTests)
	if got := configuredAppOrigin(); got != "" {
		t.Fatalf("expected no unvalidated origin fallback, got %q", got)
	}
}

func TestNormalizeSiteStorageURLsDefaultsBareR2HostToHTTPS(t *testing.T) {
	t.Parallel()
	site := &models.Site{
		StorageProvider: string(models.StorageProviderR2),
		R2PublicURL:     " static.example.com/ ",
	}

	if err := normalizeSiteStorageURLs(site); err != nil {
		t.Fatal(err)
	}
	if site.R2PublicURL != "https://static.example.com" {
		t.Fatalf("unexpected normalized R2 public URL: %q", site.R2PublicURL)
	}
}

func TestNormalizeSiteStorageURLsRejectsInvalidCloudFrontURL(t *testing.T) {
	t.Parallel()
	site := &models.Site{
		StorageProvider: string(models.StorageProviderS3),
		CloudFrontURL:   "ftp://cdn.example.com",
	}

	if err := normalizeSiteStorageURLs(site); err == nil {
		t.Fatal("expected invalid CloudFront URL to be rejected")
	}
}
