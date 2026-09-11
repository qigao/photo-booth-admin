package models

import (
	"time"

	"gorm.io/gorm"
)

const (
	ShareLinkResourceImage  = "image"
	ShareLinkPermissionRead = "read"
)

type ShareLink struct {
	ID              string         `gorm:"primaryKey" json:"id"`
	TenantID        string         `gorm:"not null;index" json:"tenant_id"`
	AssetID         *string        `gorm:"index" json:"asset_id,omitempty"`
	ResourceType    string         `gorm:"not null;index" json:"resource_type"`
	ResourceID      string         `gorm:"not null;index" json:"resource_id"`
	CreatedByUserID string         `gorm:"not null;index" json:"created_by_user_id"`
	Permission      string         `gorm:"not null;default:'read'" json:"permission"`
	TokenHash       string         `gorm:"not null;uniqueIndex" json:"-"`
	ExpiresAt       *time.Time     `json:"expires_at,omitempty"`
	MaxAccessCount  *int           `json:"max_access_count,omitempty"`
	AccessCount     int            `gorm:"not null;default:0" json:"access_count"`
	RevokedAt       *time.Time     `json:"revoked_at,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `gorm:"index" json:"-"`
}

func (s *ShareLink) BeforeCreate(tx *gorm.DB) error {
	if s.ID == "" {
		s.ID = NewID()
	}
	if s.Permission == "" {
		s.Permission = ShareLinkPermissionRead
	}
	return nil
}
