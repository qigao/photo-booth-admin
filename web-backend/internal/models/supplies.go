package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type SupplyProfile struct {
	ID                  string    `gorm:"primaryKey" json:"id"`
	TenantID            string    `gorm:"not null;uniqueIndex:uq_supply_profile,priority:1;index" json:"tenant_id"`
	Model               string    `gorm:"not null;uniqueIndex:uq_supply_profile,priority:2" json:"model"`
	Source              string    `gorm:"not null;uniqueIndex:uq_supply_profile,priority:3;index" json:"source"`
	PaperCapacity       int       `gorm:"not null" json:"paper_capacity"`
	RibbonCapacity      int       `gorm:"not null" json:"ribbon_capacity"`
	PaperPerCopy        int       `gorm:"not null" json:"paper_per_copy"`
	RibbonPerCopy       int       `gorm:"not null" json:"ribbon_per_copy"`
	LowThresholdPercent int       `gorm:"not null" json:"low_threshold_percent"`
	Revision            int       `gorm:"not null" json:"revision"`
	ActorID             string    `gorm:"not null" json:"actor_id"`
	Reason              string    `gorm:"type:text;not null" json:"reason"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

func (p *SupplyProfile) BeforeCreate(tx *gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.New().String()
	}
	return nil
}

type SupplyInventory struct {
	ID         string    `gorm:"primaryKey" json:"id"`
	TenantID   string    `gorm:"not null;uniqueIndex:uq_supply_inventory,priority:1;index" json:"tenant_id"`
	LocationID string    `gorm:"not null;uniqueIndex:uq_supply_inventory,priority:2;index" json:"location_id"`
	Model      string    `gorm:"not null;uniqueIndex:uq_supply_inventory,priority:3" json:"model"`
	Source     string    `gorm:"not null;uniqueIndex:uq_supply_inventory,priority:4;index" json:"source"`
	Paper      int       `gorm:"not null" json:"paper"`
	Ribbon     int       `gorm:"not null" json:"ribbon"`
	Revision   int       `gorm:"not null" json:"revision"`
	ActorID    string    `gorm:"not null" json:"actor_id"`
	Reason     string    `gorm:"type:text;not null" json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (i *SupplyInventory) BeforeCreate(tx *gorm.DB) error {
	if i.ID == "" {
		i.ID = uuid.New().String()
	}
	return nil
}

type SupplyLoad struct {
	ID         string    `gorm:"primaryKey" json:"id"`
	TenantID   string    `gorm:"not null;index" json:"tenant_id"`
	LocationID string    `gorm:"not null;index" json:"location_id"`
	DeviceID   string    `gorm:"not null;index" json:"device_id"`
	Model      string    `gorm:"not null" json:"model"`
	Source     string    `gorm:"not null;index" json:"source"`
	Paper      int       `gorm:"not null" json:"paper"`
	Ribbon     int       `gorm:"not null" json:"ribbon"`
	Revision   int       `gorm:"not null" json:"revision"`
	Provenance string    `gorm:"not null" json:"provenance"`
	Confidence string    `gorm:"not null" json:"confidence"`
	ObservedAt time.Time `gorm:"not null;index" json:"observed_at"`
	ActorID    string    `gorm:"not null" json:"actor_id"`
	Reason     string    `gorm:"type:text;not null" json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}

func (l *SupplyLoad) BeforeCreate(tx *gorm.DB) error {
	if l.ID == "" {
		l.ID = uuid.New().String()
	}
	return nil
}

type SupplyHistory struct {
	ID         string         `gorm:"primaryKey" json:"id"`
	TenantID   string         `gorm:"not null;index" json:"tenant_id"`
	LocationID string         `gorm:"index" json:"location_id"`
	DeviceID   string         `gorm:"index" json:"device_id,omitempty"`
	Model      string         `gorm:"not null" json:"model"`
	Source     string         `gorm:"not null;index" json:"source"`
	Action     string         `gorm:"not null;index" json:"action"`
	ActorID    string         `gorm:"not null" json:"actor_id"`
	Reason     string         `gorm:"type:text;not null" json:"reason"`
	Before     datatypes.JSON `gorm:"type:json" json:"before"`
	After      datatypes.JSON `gorm:"type:json" json:"after"`
	CreatedAt  time.Time      `gorm:"index" json:"created_at"`
}

func (h *SupplyHistory) BeforeCreate(tx *gorm.DB) error {
	if h.ID == "" {
		h.ID = uuid.New().String()
	}
	return nil
}
