package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const (
	DeviceRecordStatusAccepted = "accepted"
)

type DeviceRecord struct {
	ID          string         `gorm:"primaryKey" json:"id"`
	TenantID    string         `gorm:"not null;index:idx_device_records_device_time,priority:1" json:"tenant_id"`
	DeviceID    string         `gorm:"not null;index:idx_device_records_device_time,priority:2" json:"device_id"`
	Topic       string         `gorm:"type:text;not null;index" json:"topic"`
	EventID     string         `gorm:"not null;uniqueIndex:uq_device_record_event_id" json:"event_id"`
	Schema      string         `gorm:"index" json:"schema"`
	Kind        string         `gorm:"index" json:"kind"`
	Source      string         `gorm:"index" json:"source"`
	Category    string         `gorm:"index" json:"category"`
	EventType   string         `gorm:"index" json:"event_type"`
	AckRequired bool           `gorm:"not null;default:false" json:"ack_required"`
	AckTopic    string         `gorm:"type:text" json:"ack_topic"`
	Status      string         `gorm:"not null;index" json:"status"`
	Payload     datatypes.JSON `gorm:"type:json" json:"payload"`
	CreatedAt   time.Time      `gorm:"index:idx_device_records_device_time,priority:3" json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

func (r *DeviceRecord) BeforeCreate(tx *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.New().String()
	}
	if r.Status == "" {
		r.Status = DeviceRecordStatusAccepted
	}
	return nil
}
