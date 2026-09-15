package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// AlertRule stores tenant-owned GRL rules. Rules are evaluated only against a
// bounded, read-only MQTT fact and can emit an alert kind/reason.
type AlertRule struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	TenantID  string    `gorm:"not null;index" json:"tenant_id"`
	Name      string    `gorm:"not null" json:"name"`
	Content   string    `gorm:"type:text;not null" json:"content"`
	Enabled   bool      `gorm:"not null;default:true;index" json:"enabled"`
	Version   int       `gorm:"not null;default:1" json:"version"`
	UpdatedBy string    `json:"updated_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (r *AlertRule) BeforeCreate(tx *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	if r.Version < 1 {
		r.Version = 1
	}
	return nil
}
