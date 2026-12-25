package models

import (
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/crypto"
)

// reservedSiteIDs are the route names that sit beside a site ID in the API,
// such as /api/admin/users next to /api/admin/{site}. A site with one of
// these IDs would be unreachable. A router test keeps the list complete.
var reservedSiteIDs = map[string]struct{}{
	"agents": {}, "api-behavior": {}, "api-cache-policies": {}, "backups": {}, "plugins": {},
	"roles": {}, "settings": {}, "sites": {}, "sites-management": {}, "system": {}, "users": {},
	"egress": {}, "heartbeat": {}, "jobs": {}, "run": {},
}

// IsReservedSiteID reports whether id is a route name that cannot be a site ID.
func IsReservedSiteID(id string) bool {
	_, reserved := reservedSiteIDs[strings.ToLower(id)]
	return reserved
}

type StorageProvider string
type APIAccessMode string

const (
	StorageProviderR2 StorageProvider = "r2"
	StorageProviderS3 StorageProvider = "s3"
	// StorageProviderLocal keeps assets on the server's filesystem, under
	// LOCAL_STORAGE_DIR.
	StorageProviderLocal StorageProvider = "local"

	APIAccessPublic      APIAccessMode = "public"
	APIAccessKeyRequired APIAccessMode = "api_key_required"
)

type Site struct {
	ID              string  `gorm:"primaryKey" json:"id"`
	Name            string  `gorm:"not null" json:"name"`
	Domain          string  `gorm:"not null;default:''" json:"domain"`
	Description     string  `gorm:"not null;default:''" json:"description,omitempty"`
	LogoURL         string  `gorm:"not null;default:''" json:"logo_url,omitempty"`
	APIModeOverride *string `gorm:"column:api_mode_override;check:chk_sites_api_mode_override,api_mode_override IS NULL OR api_mode_override IN ('rest', 'graphql', 'both', 'disabled')" json:"api_mode_override,omitempty"`
	APIAccessMode   string  `gorm:"column:api_access_mode;not null;default:'public';check:chk_sites_api_access_mode,api_access_mode IN ('public', 'api_key_required')" json:"api_access_mode"`

	StorageProvider string `gorm:"not null;default:'r2';check:chk_sites_storage_provider,storage_provider IN ('r2', 's3', 'local')" json:"storage_provider"`

	R2Bucket    string `gorm:"column:r2_bucket;not null;default:''" json:"r2_bucket"`
	R2AccessKey string `gorm:"column:r2_access_key;not null;default:''" json:"-"`
	R2SecretKey string `gorm:"column:r2_secret_key;not null;default:''" json:"-"`
	R2Endpoint  string `gorm:"column:r2_endpoint;not null;default:''" json:"r2_endpoint"`
	R2PublicURL string `gorm:"column:r2_public_url;not null;default:''" json:"r2_public_url"`

	S3Bucket        string `gorm:"column:s3_bucket;not null;default:''" json:"s3_bucket"`
	S3AccessKey     string `gorm:"column:s3_access_key;not null;default:''" json:"-"`
	S3SecretKey     string `gorm:"column:s3_secret_key;not null;default:''" json:"-"`
	S3Region        string `gorm:"column:s3_region;not null;default:'us-east-1'" json:"s3_region"`
	S3Endpoint      string `gorm:"column:s3_endpoint;not null;default:''" json:"s3_endpoint"`
	S3IsPrivate     bool   `gorm:"column:s3_is_private;not null;default:false" json:"s3_is_private"`
	CloudFrontURL   string `gorm:"column:cloudfront_url;not null;default:''" json:"cloudfront_url"`
	CloudFrontKeyID string `gorm:"column:cloudfront_key_id;not null;default:''" json:"-"`

	// AgentAccessEnabled lets connected AI apps reach this site through the
	// MCP server once agent access is on for the instance.
	AgentAccessEnabled bool `gorm:"not null;default:true" json:"agent_access_enabled"`
	// AgentPublishEnabled lets an app publish on this site, and only for
	// users whose role may publish and who granted the publish scope.
	AgentPublishEnabled bool `gorm:"not null;default:false" json:"agent_publish_enabled"`

	// PreviewURL is the frontend route that starts a preview session, such as
	// https://example.com/api/preview. The CMS only sends browsers there.
	PreviewURL string `gorm:"not null;default:''" json:"preview_url"`

	IsActive  bool      `gorm:"not null" json:"is_active"`
	CreatedAt time.Time `json:"created_at" gorm:"not null"`

	Users []UserSite `json:"users,omitempty" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (Site) TableName() string {
	return "sites"
}

// secretFields returns pointers to the credential fields that are encrypted at
// rest, so the GORM hooks can transform them in place without duplication.
//
// Encrypted-at-rest lifecycle (GORM hooks):
//  1. BeforeSave encrypts every non-empty secret with crypto.EncryptString.
//     EncryptString is idempotent via the "enc::" prefix, so loading a site and
//     saving it again never double-encrypts.
//  2. AfterSave decrypts back to plaintext in memory so callers keep usable
//     credentials after Create/Save.
//  3. AfterFind decrypts on load. Values without the "enc::" prefix are
//     plaintext and pass through until BackfillSiteCredentialEncryptionWithDB
//     rewrites them.
//
// crypto.Init must run at process startup before any Site row is read or written.
// Production refuses to start without APP_ENCRYPTION_KEY.
func (s *Site) secretFields() []*string {
	return []*string{&s.R2AccessKey, &s.R2SecretKey, &s.S3AccessKey, &s.S3SecretKey}
}

// BeforeSave encrypts storage credentials before they are persisted. Encryption
// is idempotent (enc:: prefix), so re-saving an already-loaded record does not
// double-encrypt.
func (s *Site) BeforeSave(*gorm.DB) error {
	for _, field := range s.secretFields() {
		encrypted, err := crypto.EncryptString(*field)
		if err != nil {
			return err
		}
		*field = encrypted
	}
	return nil
}

// AfterSave restores the in-memory plaintext credentials after a save so the
// caller continues to work with usable values.
func (s *Site) AfterSave(*gorm.DB) error {
	return s.decryptSecrets()
}

// AfterFind decrypts storage credentials when a record is loaded. Plaintext
// values pass through untouched.
func (s *Site) AfterFind(*gorm.DB) error {
	return s.decryptSecrets()
}

func (s *Site) decryptSecrets() error {
	for _, field := range s.secretFields() {
		decrypted, err := crypto.DecryptString(*field)
		if err != nil {
			return err
		}
		*field = decrypted
	}
	return nil
}

func (s *Site) GetStorageConfig() (bucket, accessKey, secretKey, endpoint, publicURL, region string, isPrivate bool, cloudFrontURL string) {
	if s.StorageProvider == string(StorageProviderS3) {
		return s.S3Bucket, s.S3AccessKey, s.S3SecretKey, s.S3Endpoint, "", s.S3Region, s.S3IsPrivate, s.CloudFrontURL
	}
	return s.R2Bucket, s.R2AccessKey, s.R2SecretKey, s.R2Endpoint, s.R2PublicURL, "auto", false, ""
}
