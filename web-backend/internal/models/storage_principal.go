package models

import (
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const (
	StoragePrincipalOwnerStation = "station"
	StoragePrincipalOwnerPrinter = "printer_device"
	StoragePrincipalOwnerUser    = "user"

	StoragePrincipalSyncPending  = "pending"
	StoragePrincipalSyncSynced   = "synced"
	StoragePrincipalSyncError    = "error"
	StoragePrincipalSyncDisabled = "disabled"
)

type StoragePrincipal struct {
	ID                  string `gorm:"primaryKey" json:"id"`
	TenantID            string `gorm:"not null;index" json:"tenant_id"`
	OwnerType           string `gorm:"not null;uniqueIndex:idx_storage_principal_owner" json:"owner_type"`
	OwnerID             string `gorm:"not null;uniqueIndex:idx_storage_principal_owner;index" json:"owner_id"`
	AccessKey           string `gorm:"not null;uniqueIndex" json:"access_key"`
	SecretKeyCiphertext string `gorm:"type:text;not null" json:"-"`
	PolicyName          string `gorm:"type:text;not null" json:"policy_name"`
	// Previous* fields preserve legacy identity values for backwards-compatible migrations.
	PreviousAccessKey  string         `gorm:"type:text" json:"-"`
	PreviousPolicyName string         `gorm:"type:text" json:"-"`
	AllowedPrefixes    datatypes.JSON `gorm:"type:json" json:"allowed_prefixes"`
	AllowedActions     datatypes.JSON `gorm:"type:json" json:"allowed_actions"`
	Enabled            bool           `gorm:"default:true" json:"enabled"`
	SyncStatus         string         `gorm:"type:varchar(20);default:'pending'" json:"sync_status"`
	LastSyncError      *string        `gorm:"type:text" json:"last_sync_error,omitempty"`
	LastSyncedAt       *time.Time     `json:"last_synced_at,omitempty"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
	DeletedAt          gorm.DeletedAt `gorm:"index" json:"-"`
}

func (p *StoragePrincipal) BeforeCreate(tx *gorm.DB) error {
	if p.ID == "" {
		p.ID = NewID()
	}
	if p.SyncStatus == "" {
		p.SyncStatus = StoragePrincipalSyncPending
	}
	return nil
}
