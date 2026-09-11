package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	MQTTPrincipalOwnerUser    = "user"
	MQTTPrincipalOwnerStation = "station"
	MQTTPrincipalOwnerPrinter = "printer_device"
	MQTTPrincipalOwnerService = "service"

	MQTTPrincipalSyncPending  = "pending"
	MQTTPrincipalSyncSynced   = "synced"
	MQTTPrincipalSyncError    = "error"
	MQTTPrincipalSyncDisabled = "disabled"
)

type MQTTPrincipal struct {
	ID                    string         `gorm:"primaryKey" json:"id"`
	TenantID              string         `gorm:"not null;index" json:"tenant_id"`
	OwnerType             string         `gorm:"not null;uniqueIndex:idx_mqtt_principal_owner" json:"owner_type"`
	OwnerID               string         `gorm:"not null;uniqueIndex:idx_mqtt_principal_owner;index" json:"owner_id"`
	Username              string         `gorm:"not null;uniqueIndex" json:"username"`
	Password              string         `gorm:"type:text;not null;default:''" json:"password"`
	PolicyVersion         int            `gorm:"not null;default:0" json:"-"`
	PolicyKind            string         `gorm:"-" json:"-"`
	RegionID              string         `gorm:"-" json:"-"`
	GroupID               string         `gorm:"-" json:"-"`
	DeviceName            string         `gorm:"-" json:"-"`
	SubscribeTopicFilters []string       `gorm:"-" json:"-"`
	PublishTopicFilters   []string       `gorm:"-" json:"-"`
	Enabled               bool           `gorm:"default:true" json:"enabled"`
	SyncStatus            string         `gorm:"type:varchar(20);default:'pending'" json:"sync_status"`
	LastSyncError         *string        `gorm:"type:text" json:"last_sync_error,omitempty"`
	LastSyncedAt          *time.Time     `json:"last_synced_at,omitempty"`
	CreatedAt             time.Time      `json:"created_at"`
	UpdatedAt             time.Time      `json:"updated_at"`
	DeletedAt             gorm.DeletedAt `gorm:"index" json:"-"`
}

func (p *MQTTPrincipal) BeforeCreate(tx *gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.New().String()
	}
	return nil
}
