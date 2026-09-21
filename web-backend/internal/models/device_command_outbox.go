package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const (
	DeviceCommandOutboxUncertain = "uncertain"

	DeviceCommandOutboxPending = "pending"
	DeviceCommandOutboxSent    = "sent"
	DeviceCommandOutboxApplied = "applied"
	DeviceCommandOutboxFailed  = "failed"
)

type DeviceCommandOutbox struct {
	ID                string         `gorm:"primaryKey" json:"id"`
	MessageID         string         `gorm:"not null;uniqueIndex:uq_device_command_outbox_message" json:"message_id"`
	OperationID       string         `gorm:"not null;index" json:"operation_id"`
	TenantID          string         `gorm:"not null;index" json:"tenant_id"`
	DeviceID          string         `gorm:"not null;index" json:"device_id"`
	Topic             string         `gorm:"type:text;not null" json:"topic"`
	Kind              string         `gorm:"not null;index" json:"kind"`
	PayloadJSON       datatypes.JSON `gorm:"type:json;not null" json:"payload"`
	CorrelationID     string         `gorm:"index" json:"correlation_id"`
	CausationID       string         `gorm:"index" json:"causation_id"`
	AggregateID       string         `gorm:"index:idx_device_command_aggregate,priority:1" json:"aggregate_id"`
	Generation        string         `gorm:"index:idx_device_command_aggregate,priority:2" json:"generation"`
	AggregateSequence uint64         `gorm:"index:idx_device_command_aggregate,priority:3" json:"aggregate_sequence"`
	Status            string         `gorm:"not null;index" json:"status"`
	Attempts          int            `gorm:"not null;default:0" json:"attempts"`
	LastError         string         `gorm:"type:text" json:"last_error,omitempty"`
	ResultMessageID   string         `gorm:"index" json:"result_message_id,omitempty"`
	ResultJSON        datatypes.JSON `gorm:"type:json" json:"result,omitempty"`
	SentAt            *time.Time     `json:"sent_at,omitempty"`
	AppliedAt         *time.Time     `json:"applied_at,omitempty"`
	ExpiresAt         time.Time      `gorm:"not null;index" json:"expires_at"`
	CreatedAt         time.Time      `gorm:"index" json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
}

func (m *DeviceCommandOutbox) BeforeCreate(tx *gorm.DB) error {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	if m.Status == "" {
		m.Status = DeviceCommandOutboxPending
	}
	return nil
}
