package models

import (
	"time"

	"gorm.io/datatypes"
)

const (
	PrintFulfillmentPending    = "pending"
	PrintFulfillmentDispatched = "dispatched"
	PrintFulfillmentCompleted  = "completed"
	PrintFulfillmentFailed     = "failed"
	PrintFulfillmentUncertain  = "uncertain"
)

type PrintFulfillment struct {
	ID                string         `gorm:"primaryKey" json:"id"`
	TenantID          string         `gorm:"not null;index" json:"tenant_id"`
	OrderID           string         `gorm:"not null;index:idx_print_fulfillment_order_sequence,priority:1" json:"order_id"`
	SourceDeviceID    string         `gorm:"not null;index" json:"source_device_id"`
	TargetDeviceID    string         `gorm:"not null;index" json:"target_device_id"`
	TargetOwnerType   string         `gorm:"not null" json:"target_owner_type"`
	SourceEventID     string         `gorm:"not null;uniqueIndex" json:"source_event_id"`
	CommandMessageID  string         `gorm:"not null;uniqueIndex" json:"command_message_id"`
	OperationID       string         `gorm:"not null" json:"operation_id"`
	Generation        string         `gorm:"not null;index:idx_print_fulfillment_order_sequence,priority:2" json:"generation"`
	AggregateSequence uint64         `gorm:"not null;index:idx_print_fulfillment_order_sequence,priority:3,unique" json:"aggregate_sequence"`
	Status            string         `gorm:"not null;index" json:"status"`
	RequestedCopies   int            `gorm:"not null;default:0" json:"requested_copies"`
	PrintedCopies     *int           `json:"printed_copies,omitempty"`
	WastedCopies      *int           `json:"wasted_copies,omitempty"`
	Manifest          datatypes.JSON `gorm:"type:json;not null" json:"manifest"`
	ResultMessageID   string         `gorm:"index" json:"result_message_id,omitempty"`
	LastError         string         `gorm:"type:text" json:"last_error,omitempty"`
	DispatchedAt      *time.Time     `json:"dispatched_at,omitempty"`
	CompletedAt       *time.Time     `json:"completed_at,omitempty"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
}
