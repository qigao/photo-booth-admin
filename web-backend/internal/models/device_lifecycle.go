package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type DeviceLifecycle struct {
	ID                 string    `gorm:"primaryKey" json:"id"`
	StationID          string    `gorm:"not null;uniqueIndex;index" json:"station_id"`
	TenantID           string    `gorm:"not null;index" json:"tenant_id"`
	State              string    `gorm:"not null" json:"state"`
	OwnershipStartedAt time.Time `gorm:"not null" json:"ownership_started_at"`
	Revision           int       `gorm:"not null" json:"revision"`
	ActorID            string    `gorm:"not null" json:"actor_id"`
	Reason             string    `gorm:"type:text;not null" json:"reason"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

func (l *DeviceLifecycle) BeforeCreate(tx *gorm.DB) error {
	if l.ID == "" {
		l.ID = uuid.New().String()
	}
	return nil
}

type DeviceLifecycleEvent struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	StationID string    `gorm:"not null;index" json:"station_id"`
	TenantID  string    `gorm:"not null;index" json:"tenant_id"`
	Action    string    `gorm:"not null;index" json:"action"`
	ActorID   string    `gorm:"not null" json:"actor_id"`
	Reason    string    `gorm:"type:text;not null" json:"reason"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}

func (e *DeviceLifecycleEvent) BeforeCreate(tx *gorm.DB) error {
	if e.ID == "" {
		e.ID = uuid.New().String()
	}
	return nil
}

type DeviceOwnershipHistory struct {
	ID        string     `gorm:"primaryKey" json:"id"`
	StationID string     `gorm:"not null;index" json:"station_id"`
	TenantID  string     `gorm:"not null;index" json:"tenant_id"`
	Location  string     `json:"location"`
	StartedAt time.Time  `gorm:"not null" json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
	ActorID   string     `gorm:"not null" json:"actor_id"`
	Reason    string     `gorm:"type:text;not null" json:"reason"`
	CreatedAt time.Time  `json:"created_at"`
}

func (h *DeviceOwnershipHistory) BeforeCreate(tx *gorm.DB) error {
	if h.ID == "" {
		h.ID = uuid.New().String()
	}
	return nil
}
