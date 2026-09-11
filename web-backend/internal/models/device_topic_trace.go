package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const (
	DeviceTopicTraceDirectionInbound  = "inbound"
	DeviceTopicTraceDirectionOutbound = "outbound"
)

type DeviceTopicTrace struct {
	ID            string         `gorm:"primaryKey" json:"id"`
	TenantID      string         `gorm:"not null;index:idx_device_topic_traces_device_time,priority:1;index:idx_device_topic_traces_kind_time,priority:1;index:idx_device_topic_traces_device_kind_time,priority:1" json:"tenant_id"`
	DeviceID      string         `gorm:"not null;index:idx_device_topic_traces_device_time,priority:2;index:idx_device_topic_traces_device_kind_time,priority:2" json:"device_id"`
	Topic         string         `gorm:"type:text;not null;index" json:"topic"`
	Kind          string         `gorm:"not null;index:idx_device_topic_traces_kind_time,priority:2;index:idx_device_topic_traces_device_kind_time,priority:3" json:"kind"`
	Direction     string         `gorm:"not null;index" json:"direction"`
	Schema        string         `json:"schema"`
	MessageKind   string         `gorm:"index" json:"message_kind"`
	Source        string         `gorm:"index" json:"source"`
	CorrelationID string         `gorm:"index" json:"correlation_id"`
	OperationID   string         `gorm:"index" json:"operation_id"`
	PackageID     string         `gorm:"index" json:"package_id"`
	OrderID       string         `gorm:"index" json:"order_id"`
	JobID         string         `gorm:"index" json:"job_id"`
	Payload       datatypes.JSON `gorm:"type:json" json:"payload"`
	PayloadHash   string         `gorm:"size:64;index" json:"payload_hash"`
	PayloadSize   int            `json:"payload_size"`
	CreatedAt     time.Time      `gorm:"index:idx_device_topic_traces_device_time,priority:3;index:idx_device_topic_traces_kind_time,priority:3;index:idx_device_topic_traces_device_kind_time,priority:4" json:"created_at"`
}

func (t *DeviceTopicTrace) BeforeCreate(tx *gorm.DB) error {
	if t.ID == "" {
		t.ID = uuid.New().String()
	}
	return nil
}
