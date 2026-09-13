package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	PrintCompensationQueued    = "queued"
	PrintCompensationSucceeded = "succeeded"
	PrintCompensationFailed    = "failed"
	PrintCompensationCancelled = "cancelled"
)

// PrintCompensation records the one separately authorised print attempt that
// may follow an exceptional early refund. It is deliberately separate from
// the refund and fulfillment records so a refund cannot silently re-enable
// ordinary printing.
type PrintCompensation struct {
	ID              string    `gorm:"primaryKey" json:"id"`
	TenantID        string    `gorm:"not null;index:idx_print_compensation_refund,unique" json:"tenant_id"`
	OrderID         string    `gorm:"not null;index:idx_print_compensation_order;index:idx_print_compensation_request,unique" json:"order_id"`
	RefundRequestID string    `gorm:"not null;index:idx_print_compensation_refund,unique" json:"refund_request_id"`
	AttemptID       string    `gorm:"not null;uniqueIndex" json:"attempt_id"`
	RequestKey      string    `gorm:"not null;index:idx_print_compensation_request,unique" json:"request_key"`
	RequestedBy     string    `gorm:"not null" json:"requested_by"`
	Reason          string    `gorm:"type:text;not null" json:"reason"`
	Copies          int       `gorm:"not null" json:"copies"`
	Status          string    `gorm:"not null;index" json:"status"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (c *PrintCompensation) BeforeCreate(tx *gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.New().String()
	}
	return nil
}
