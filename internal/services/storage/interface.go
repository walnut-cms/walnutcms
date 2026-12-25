package storage

import (
	"context"
	"io"

	lru "github.com/hashicorp/golang-lru/v2"

	"github.com/walnut-cms/walnutcms/internal/models"
)

type StorageProvider string

const (
	ProviderR2 StorageProvider = "r2"
	ProviderS3 StorageProvider = "s3"
	// ProviderLocal keeps objects on the server's filesystem. It is a site
	// storage choice only: backups and recovery archives need object storage.
	ProviderLocal StorageProvider = "local"
)

type UploadResult struct {
	PublicURL  string `json:"public_url"`
	StorageKey string `json:"storage_key"`
}

func NewClientForSite(site *models.Site) Client {
	if site.StorageProvider == string(ProviderLocal) {
		return NewLocalClient(site.ID)
	}
	bucket, accessKey, secretKey, endpoint, publicURL, region, isPrivate, cloudFrontURL := site.GetStorageConfig()
	return NewClient(StorageProvider(site.StorageProvider), &Config{
		Bucket:        bucket,
		AccessKey:     accessKey,
		SecretKey:     secretKey,
		Endpoint:      endpoint,
		PublicURL:     publicURL,
		Region:        region,
		IsPrivate:     isPrivate,
		CloudFrontURL: cloudFrontURL,
	})
}

// SiteForObject returns site as it was configured for an object written to
// provider. A site keeps separate settings for each provider, so files from
// before a switch stay reachable.
func SiteForObject(site *models.Site, provider string) *models.Site {
	if provider == "" || provider == site.StorageProvider {
		return site
	}
	previous := *site
	previous.StorageProvider = provider
	return &previous
}

type Client interface {
	Upload(ctx context.Context, key string, contentType string, body io.Reader, contentLength int64) (*UploadResult, error)
	Download(ctx context.Context, key string) (io.ReadCloser, error)
	DeleteObject(ctx context.Context, key string) error
	GetPublicURL(key string) string
	GetSignedURL(ctx context.Context, key string, expiresIn int64) (string, error)
}

type clientKey struct {
	provider StorageProvider
	config   Config
}

// clients keeps recently used object storage clients. Building one re-reads
// the AWS configuration and starts a connection pool, so reusing it also
// reuses its open TLS connections. Changed settings make a different key.
var clients, _ = lru.New[clientKey, Client](64)

// NewClient returns the object storage client for config. Clients are safe for
// concurrent use and are shared between callers with the same config.
func NewClient(provider StorageProvider, config *Config) Client {
	key := clientKey{provider: provider, config: *config}
	if client, ok := clients.Get(key); ok {
		return client
	}
	var client Client
	switch provider {
	case ProviderS3:
		client = NewS3Client(config)
	case ProviderR2:
		fallthrough
	default:
		client = NewR2ClientWithConfig(config)
	}
	clients.Add(key, client)
	return client
}

type Config struct {
	Bucket          string
	AccessKey       string
	SecretKey       string
	Endpoint        string
	PublicURL       string
	Region          string
	IsPrivate       bool
	CloudFrontURL   string
	CloudFrontKeyID string
}
