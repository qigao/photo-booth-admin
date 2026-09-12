package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type ServiceWarranty struct {
	ID           string    `gorm:"primaryKey" json:"id"`
	TenantID     string    `gorm:"not null;index" json:"tenant_id"`
	LocationID   string    `gorm:"index" json:"location_id"`
	DeviceID     string    `gorm:"not null;index" json:"device_id"`
	CustodyID    string    `gorm:"index" json:"custody_id"`
	Source       string    `gorm:"not null;index" json:"source"`
	StartDate    string    `gorm:"not null" json:"start_date"`
	EndDate      string    `gorm:"not null" json:"end_date"`
	ContactName  string    `json:"contact_name"`
	ContactEmail string    `json:"contact_email"`
	ContactPhone string    `json:"contact_phone"`
	Notes        string    `gorm:"type:text" json:"notes"`
	Revision     int       `gorm:"not null" json:"revision"`
	ActorID      string    `gorm:"not null" json:"actor_id"`
	Reason       string    `gorm:"type:text;not null" json:"reason"`
	CreatedAt    time.Time `json:"created_at"`
}

func (w *ServiceWarranty) BeforeCreate(tx *gorm.DB) error {
	if w.ID == "" {
		w.ID = uuid.New().String()
	}
	return nil
}

type ServiceRequest struct {
	ID          string    `gorm:"primaryKey" json:"id"`
	TenantID    string    `gorm:"not null;index" json:"tenant_id"`
	LocationID  string    `gorm:"index" json:"location_id"`
	DeviceID    *string   `gorm:"index" json:"device_id,omitempty"`
	CustodyID   string    `gorm:"index" json:"custody_id"`
	Model       string    `gorm:"not null" json:"model"`
	Source      string    `gorm:"not null;index" json:"source"`
	Paper       int       `gorm:"not null" json:"paper"`
	Ribbon      int       `gorm:"not null" json:"ribbon"`
	Reason      string    `gorm:"type:text;not null" json:"reason"`
	Status      string    `gorm:"not null;index" json:"status"`
	Revision    int       `gorm:"not null" json:"revision"`
	CreatedByID string    `gorm:"not null" json:"created_by_id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (r *ServiceRequest) BeforeCreate(tx *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.New().String()
	}
	return nil
}

type ServiceRequestEvent struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	TenantID  string    `gorm:"not null;index" json:"tenant_id"`
	RequestID string    `gorm:"not null;index" json:"request_id"`
	Action    string    `gorm:"not null" json:"action"`
	Status    string    `gorm:"not null" json:"status"`
	ActorID   string    `gorm:"not null" json:"actor_id"`
	Reason    string    `gorm:"type:text;not null" json:"reason"`
	Reference string    `json:"reference,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (e *ServiceRequestEvent) BeforeCreate(tx *gorm.DB) error {
	if e.ID == "" {
		e.ID = uuid.New().String()
	}
	return nil
}
