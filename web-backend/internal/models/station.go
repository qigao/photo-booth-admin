package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type Station struct {
	ID        string            `gorm:"primaryKey" json:"id"`
	Name      string            `gorm:"not null" json:"name"`
	Serial    string            `gorm:"index" json:"serial"`
	TenantID  string            `gorm:"not null;index" json:"tenant_id"`
	Type      string            `gorm:"default:'booth'" json:"type"`
	Location  string            `json:"location"`
	Latitude  *float64          `json:"latitude"`
	Longitude *float64          `json:"longitude"`
	Status    string            `gorm:"default:'active'" json:"status"`
	Group     string            `gorm:"index" json:"group"` // Logical grouping for bulk actions
	Config    datatypes.JSON    `gorm:"type:json" json:"config"`
	LastSeen  *time.Time        `json:"last_seen"`
	MQTT      *MQTTPrincipal    `gorm:"-" json:"mqtt,omitempty"`
	Storage   *StoragePrincipal `gorm:"-" json:"-"`
	FieldQR   string            `gorm:"-" json:"field_qr,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
	DeletedAt gorm.DeletedAt    `gorm:"index" json:"-"`

	Tenant Tenant `gorm:"foreignKey:TenantID;-:migration" json:"-"`
}

func (s *Station) BeforeCreate(tx *gorm.DB) error {
	if s.ID == "" {
		s.ID = uuid.New().String()
	}
	return nil
}
