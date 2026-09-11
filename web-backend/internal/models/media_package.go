package models

import (
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type MediaPackagePreviewItem struct {
	ID           string `json:"id,omitempty"`
	Title        string `json:"title,omitempty"`
	ThumbnailURL string `json:"thumbnail_url"`
	StorageKey   string `json:"storage_key,omitempty"`
	SourcePath   string `json:"source_path,omitempty"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	SortOrder    int    `json:"sort_order,omitempty"`
}

type MediaPackage struct {
	ID                  string         `gorm:"primaryKey" json:"id"`
	Name                string         `gorm:"not null" json:"name"`
	Description         *string        `gorm:"type:text" json:"description"`
	Version             string         `gorm:"not null;default:'1'" json:"version"`
	Status              string         `gorm:"not null;default:'ready';index" json:"status"`
	VisibilityScope     string         `gorm:"not null;default:'tenant';index" json:"visibility_scope"`
	ZipStorageKey       string         `gorm:"not null" json:"zip_storage_key"`
	ZipURL              string         `gorm:"not null" json:"zip_url"`
	ZipSize             int64          `gorm:"not null;default:0" json:"zip_size"`
	ThumbnailStorageKey string         `json:"thumbnail_storage_key"`
	ThumbnailURL        string         `json:"thumbnail_url"`
	SHA256              string         `gorm:"type:varchar(128)" json:"sha256"`
	PreviewCount        int            `gorm:"not null;default:0" json:"preview_count"`
	Manifest            datatypes.JSON `gorm:"type:json" json:"manifest"`
	PreviewItems        datatypes.JSON `gorm:"type:json" json:"preview_items"`
	CreatedByUserID     string         `gorm:"not null;index" json:"created_by_user_id"`
	CreatedByUser       User           `gorm:"foreignKey:CreatedByUserID" json:"created_by_user,omitempty"`
	TenantID            string         `gorm:"not null;index" json:"tenant_id"`
	Tenant              Tenant         `gorm:"foreignKey:TenantID" json:"-"`
	CreatedAt           time.Time      `json:"created_at"`
	UpdatedAt           time.Time      `json:"updated_at"`
	DeletedAt           gorm.DeletedAt `gorm:"index" json:"-"`
}

func (m *MediaPackage) BeforeCreate(tx *gorm.DB) error {
	if m.ID == "" {
		m.ID = NewID()
	}
	return nil
}

type MediaPackageDispatch struct {
	ID                string         `gorm:"primaryKey" json:"id"`
	MediaPackageID    string         `gorm:"not null;index" json:"media_package_id"`
	MediaPackage      MediaPackage   `gorm:"foreignKey:MediaPackageID" json:"media_package,omitempty"`
	StationID         string         `gorm:"not null;index" json:"station_id"`
	Station           Station        `gorm:"foreignKey:StationID" json:"station,omitempty"`
	TenantID          string         `gorm:"not null;index" json:"tenant_id"`
	RequestedByUserID string         `gorm:"not null;index" json:"requested_by_user_id"`
	RequestedByUser   User           `gorm:"foreignKey:RequestedByUserID" json:"requested_by_user,omitempty"`
	Status            string         `gorm:"not null;default:'queued';index" json:"status"`
	CommandPayload    datatypes.JSON `gorm:"type:json" json:"command_payload"`
	LastError         *string        `gorm:"type:text" json:"last_error,omitempty"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
}

func (m *MediaPackageDispatch) BeforeCreate(tx *gorm.DB) error {
	if m.ID == "" {
		m.ID = NewID()
	}
	return nil
}
