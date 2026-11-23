package models

import "time"

type ServiceHealthCheck struct {
	Service   string     `gorm:"primaryKey" json:"service"`
	Status    string     `gorm:"not null" json:"status"`
	Code      string     `gorm:"not null" json:"code"`
	CheckedAt time.Time  `gorm:"not null" json:"checked_at"`
	LastOKAt  *time.Time `json:"last_ok_at,omitempty"`
}
