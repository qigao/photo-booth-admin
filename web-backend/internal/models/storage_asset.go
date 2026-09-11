package models

import (
	"time"

	"gorm.io/gorm"
)

const (
	StorageAssetOwnerUser         = "user"
	StorageAssetOwnerStation      = "station"
	StorageAssetOwnerMediaPackage = "media_package"

	StorageAssetTypePhoto            = "photo"
	StorageAssetTypePackageZip       = "package_zip"
	StorageAssetTypePackageThumbnail = "package_thumbnail"

	StorageAssetVisibilityPrivate = "private"

	StorageAssetStatusPending = "pending"
	StorageAssetStatusReady   = "ready"
)

type StorageAsset struct {
	ID                 string         `gorm:"primaryKey" json:"id"`
	TenantID           string         `gorm:"not null;index" json:"tenant_id"`
	OwnerType          string         `gorm:"not null;index:idx_storage_asset_owner" json:"owner_type"`
	OwnerID            string         `gorm:"not null;index:idx_storage_asset_owner" json:"owner_id"`
	AssetType          string         `gorm:"not null;index" json:"asset_type"`
	Bucket             string         `gorm:"not null;uniqueIndex:idx_storage_asset_object" json:"bucket"`
	StorageKey         string         `gorm:"not null;uniqueIndex:idx_storage_asset_object" json:"storage_key"`
	ContentType        string         `json:"content_type"`
	SizeBytes          int64          `gorm:"not null;default:0" json:"size_bytes"`
	SHA256             string         `gorm:"type:varchar(128)" json:"sha256"`
	Status             string         `gorm:"not null;default:'pending';index" json:"status"`
	Visibility         string         `gorm:"not null;default:'private';index" json:"visibility"`
	SourceResourceType string         `gorm:"index:idx_storage_asset_source" json:"source_resource_type"`
	SourceResourceID   string         `gorm:"index:idx_storage_asset_source" json:"source_resource_id"`
	CreatedByUserID    string         `gorm:"index" json:"created_by_user_id"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
	DeletedAt          gorm.DeletedAt `gorm:"index" json:"-"`
}

func (a *StorageAsset) BeforeCreate(tx *gorm.DB) error {
	if a.ID == "" {
		a.ID = NewID()
	}
	if a.Visibility == "" {
		a.Visibility = StorageAssetVisibilityPrivate
	}
	if a.Status == "" {
		a.Status = StorageAssetStatusPending
	}
	return nil
}
