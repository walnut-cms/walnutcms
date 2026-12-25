package models

import (
	"time"

	"github.com/google/uuid"
)

const (
	AssetVariantKindCustom         = "custom"
	AssetVariantKindAdminThumbnail = "admin_thumbnail"
	AssetVariantStatusPending      = "pending"
	AssetVariantStatusReady        = "ready"
	AssetVariantStatusFailed       = "failed"
)

// AssetVariant is a rendition of an asset. Per asset, kind, and name there is
// at most one ready rendition and at most one render job (pending or failed),
// so re-rendering keeps serving the current rendition until its replacement
// is published.
type AssetVariant struct {
	ID         uuid.UUID `json:"id" gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	SiteID     string    `json:"site_id" gorm:"not null;index:idx_asset_variants_site"`
	AssetID    uuid.UUID `json:"asset_id" gorm:"type:uuid;not null;index:idx_asset_variants_asset;uniqueIndex:idx_asset_variants_ready_name,priority:1,where:deletion_pending = false AND status = 'ready';uniqueIndex:idx_asset_variants_job_name,priority:1,where:deletion_pending = false AND status <> 'ready'"`
	Name       string    `json:"name" gorm:"type:varchar(64);not null;uniqueIndex:idx_asset_variants_ready_name,priority:3,where:deletion_pending = false AND status = 'ready';uniqueIndex:idx_asset_variants_job_name,priority:3,where:deletion_pending = false AND status <> 'ready';check:chk_asset_variants_name,name ~ '^[a-z0-9]+(-[a-z0-9]+)*$'"`
	Kind       string    `json:"kind" gorm:"type:varchar(32);not null;uniqueIndex:idx_asset_variants_ready_name,priority:2,where:deletion_pending = false AND status = 'ready';uniqueIndex:idx_asset_variants_job_name,priority:2,where:deletion_pending = false AND status <> 'ready';check:chk_asset_variants_kind,kind IN ('custom','admin_thumbnail')"`
	Status     string    `json:"status" gorm:"type:varchar(16);not null;default:'pending';index:idx_asset_variants_retry,priority:1;check:chk_asset_variants_status,status IN ('pending','ready','failed')"`
	StorageKey string    `json:"storage_key" gorm:"not null;default:''"`
	// StorageProvider is where the rendition was written, as for Asset. It has
	// no meaning while StorageKey is empty.
	StorageProvider     string     `json:"-" gorm:"type:varchar(16);not null;default:'r2';check:chk_asset_variants_storage_provider,storage_provider IN ('r2', 's3', 'local')"`
	URL                 string     `json:"url" gorm:"not null;default:''"`
	MimeType            string     `json:"mime_type" gorm:"not null;default:''"`
	SizeBytes           int64      `json:"size_bytes" gorm:"not null;default:0;check:chk_asset_variants_size,size_bytes >= 0"`
	Width               int        `json:"width" gorm:"not null;default:0;check:chk_asset_variants_width,width >= 0"`
	Height              int        `json:"height" gorm:"not null;default:0;check:chk_asset_variants_height,height >= 0"`
	Transform           JSONMap    `json:"transform" gorm:"type:jsonb;not null;default:'{}'"`
	Attempts            int        `json:"-" gorm:"not null;default:0;check:chk_asset_variants_attempts,attempts >= 0"`
	LastError           string     `json:"-" gorm:"not null;default:''"`
	NextRetryAt         *time.Time `json:"-" gorm:"index:idx_asset_variants_retry,priority:2"`
	DeletionPending     bool       `json:"-" gorm:"not null;default:false;index:idx_asset_variant_deletion_queue,priority:1"`
	DeletionAttempts    int        `json:"-" gorm:"not null;default:0;check:chk_asset_variant_deletion_attempts,deletion_attempts >= 0"`
	DeletionLastError   string     `json:"-" gorm:"not null;default:''"`
	DeletionRequestedAt *time.Time `json:"-" gorm:"index:idx_asset_variant_deletion_queue,priority:2"`
	CreatedAt           time.Time  `json:"created_at" gorm:"not null"`
	UpdatedAt           time.Time  `json:"updated_at" gorm:"not null"`

	Site  Site  `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Asset Asset `json:"-" gorm:"foreignKey:AssetID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (AssetVariant) TableName() string { return "asset_variants" }
