package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type PrinterDevice struct {
	ID             string            `gorm:"primaryKey" json:"id"`
	TenantID       string            `gorm:"not null;index" json:"tenant_id"`
	StoreID        string            `gorm:"not null;index" json:"store_id"`
	Store          User              `gorm:"foreignKey:StoreID" json:"store,omitempty"`
	Name           string            `gorm:"not null" json:"name"`
	Identifier     string            `gorm:"uniqueIndex;not null" json:"identifier"`
	ConnectionType string            `gorm:"default:'web'" json:"connection_type"`
	Endpoint       string            `json:"endpoint"`
	DriverName     string            `json:"driver_name"`
	Status         string            `gorm:"default:'active';index" json:"status"`
	IsDefault      bool              `gorm:"default:false;index" json:"is_default"`
	Config         datatypes.JSON    `gorm:"type:json" json:"config"`
	LastSeen       *time.Time        `json:"last_seen"`
	MQTT           *MQTTPrincipal    `gorm:"-" json:"mqtt,omitempty"`
	Storage        *StoragePrincipal `gorm:"-" json:"-"`
	FieldQR        string            `gorm:"-" json:"field_qr,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
	DeletedAt      gorm.DeletedAt    `gorm:"index" json:"-"`
}

func (d *PrinterDevice) BeforeCreate(tx *gorm.DB) error {
	if d.ID == "" {
		d.ID = uuid.New().String()
	}
	return nil
}
