package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	FieldWechatBindingPending  = "pending"
	FieldWechatBindingApproved = "approved"
	FieldWechatBindingRejected = "rejected"
)

// FieldWechatBindingRequest records a WeChat identity awaiting operator approval.
// The OpenID is only stored after server-side wx.login verification.
type FieldWechatBindingRequest struct {
	ID           string     `gorm:"primaryKey" json:"id"`
	Issuer       string     `gorm:"not null;index" json:"issuer"`
	Subject      string     `gorm:"not null;index" json:"subject"`
	DisplayName  string     `gorm:"size:80" json:"display_name,omitempty"`
	Status       string     `gorm:"not null;index" json:"status"`
	UserID       *string    `gorm:"index" json:"user_id,omitempty"`
	TenantID     string     `gorm:"index" json:"tenant_id"`
	ReviewedBy   string     `json:"reviewed_by,omitempty"`
	ReviewReason string     `gorm:"type:text" json:"review_reason,omitempty"`
	ReviewedAt   *time.Time `json:"reviewed_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func (r *FieldWechatBindingRequest) BeforeCreate(tx *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	if r.Status == "" {
		r.Status = FieldWechatBindingPending
	}
	return nil
}
