package models

import "time"

// CameraUploadSession reserves an order bucket before checkout exists.
type CameraUploadSession struct {
	OrderID   string `gorm:"primaryKey"`
	TenantID  string `gorm:"not null;index"`
	StationID string `gorm:"not null"`
	ClientID  string `gorm:"not null"`
	CreatedAt time.Time
}

// CameraPhoto is the immutable object manifest. Readiness belongs to Image:
// ThumbnailStorageKey and StorageKey are populated only after S3 verification.
type CameraPhoto struct {
	ID           string `gorm:"primaryKey"`
	OrderID      string `gorm:"not null;index"`
	PhotoID      string `gorm:"not null"`
	OriginalKey  string `gorm:"not null"`
	ThumbnailKey string `gorm:"not null"`
	Deleted      bool   `gorm:"not null;default:false"`
	CreatedAt    time.Time
}
