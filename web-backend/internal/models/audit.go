package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type AuditLog struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	UserID    string    `json:"user_id"`
	UserEmail string    `json:"user_email"`
	TenantID  string    `json:"tenant_id"`
	Action    string    `json:"action"` // 'login', 'logout', 'failed_login', 'role_change', 'delete_org'
	IPAddress string    `json:"ip_address"`
	UserAgent string    `json:"user_agent"`
	Resource  string    `json:"resource"`                  // The target object
	Status    string    `json:"status"`                    // 'success', 'denied', 'error'
	Metadata  string    `gorm:"type:text" json:"metadata"` // JSON string for extra detail
	CreatedAt time.Time `json:"created_at"`
}

func (a *AuditLog) BeforeCreate(tx *gorm.DB) error {
	if a.ID == "" {
		a.ID = uuid.New().String()
	}
	return nil
}
