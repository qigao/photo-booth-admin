package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type OperationAlert struct {
	ID             string     `gorm:"primaryKey" json:"id"`
	TenantID       string     `gorm:"not null;index" json:"tenant_id"`
	LocationID     string     `gorm:"index" json:"location_id"`
	LocationName   string     `json:"location_name"`
	DeviceID       string     `gorm:"not null;index" json:"device_id"`
	DeviceName     string     `json:"device_name"`
	Kind           string     `gorm:"not null;index" json:"kind"`
	Source         string     `gorm:"not null" json:"source"`
	Status         string     `gorm:"not null;index" json:"status"`
	Reason         string     `gorm:"type:text" json:"reason,omitempty"`
	AcknowledgedBy *string    `json:"acknowledged_by,omitempty"`
	SilenceUntil   *time.Time `json:"silence_until,omitempty"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func (a *OperationAlert) BeforeCreate(tx *gorm.DB) error {
	if a.ID == "" {
		a.ID = uuid.New().String()
	}
	return nil
}

type OperationTicket struct {
	ID           string    `gorm:"primaryKey" json:"id"`
	TenantID     string    `gorm:"not null;index" json:"tenant_id"`
	LocationID   string    `gorm:"index" json:"location_id"`
	LocationName string    `json:"location_name"`
	DeviceID     string    `gorm:"not null;index" json:"device_id"`
	DeviceName   string    `json:"device_name"`
	Source       string    `gorm:"not null" json:"source"`
	Title        string    `gorm:"not null" json:"title"`
	Description  string    `gorm:"type:text;not null" json:"description"`
	AlertID      *string   `gorm:"index" json:"alert_id,omitempty"`
	Status       string    `gorm:"not null;index" json:"status"`
	AssigneeID   *string   `gorm:"index" json:"assignee_id,omitempty"`
	CreatedByID  string    `gorm:"not null" json:"created_by_id"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (t *OperationTicket) BeforeCreate(tx *gorm.DB) error {
	if t.ID == "" {
		t.ID = uuid.New().String()
	}
	return nil
}
