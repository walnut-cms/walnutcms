package models

import (
	"time"

	"github.com/google/uuid"
)

type Asset struct {
	ID         uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	SiteID     string    `gorm:"not null;index:idx_assets_site,priority:1" json:"site_id"`
	Filename   string    `gorm:"not null" json:"filename"`
	StorageKey string    `gorm:"not null" json:"storage_key"`
	// StorageProvider is where this file was written. The site may have
	// switched to another provider since.
	StorageProvider string     `gorm:"type:varchar(16);not null;default:'r2';check:chk_assets_storage_provider,storage_provider IN ('r2', 's3', 'local')" json:"-"`
	URL             string     `gorm:"not null" json:"url"`
	MimeType        string     `gorm:"not null" json:"mime_type"`
	SizeBytes       int64      `gorm:"not null" json:"size_bytes"`
	Width           *int       `json:"width"`
	Height          *int       `json:"height"`
	IsAnimated      bool       `json:"is_animated" gorm:"not null;default:false"`
	AltText         string     `json:"alt_text" gorm:"not null;default:''"`
	Caption         string     `json:"caption" gorm:"not null;default:''"`
	UploadedBy      string     `gorm:"not null;default:''" json:"uploaded_by"`
	UploaderID      *string    `json:"uploader_id,omitempty" gorm:"type:uuid;index:idx_assets_uploader"`
	FolderID        *uuid.UUID `json:"folder_id" gorm:"type:uuid;index:idx_assets_folder"`
	CreatedAt       time.Time  `json:"created_at" gorm:"not null;index:idx_assets_site,priority:2,sort:desc"`

	DeletionPending     bool       `json:"-" gorm:"not null;default:false;index:idx_assets_deletion_queue,priority:1"`
	DeletionAttempts    int        `json:"-" gorm:"not null;default:0;check:chk_assets_deletion_attempts,deletion_attempts >= 0"`
	DeletionLastError   string     `json:"-" gorm:"not null;default:''"`
	DeletionRequestedAt *time.Time `json:"-" gorm:"index:idx_assets_deletion_queue,priority:2"`

	Site     Site           `gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
	Uploader *User          `gorm:"foreignKey:UploaderID;constraint:OnDelete:SET NULL" json:"uploader,omitempty"`
	Folder   *AssetFolder   `gorm:"foreignKey:FolderID" json:"-"`
	Variants []AssetVariant `gorm:"foreignKey:AssetID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

func (Asset) TableName() string {
	return "assets"
}
