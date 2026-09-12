package models

import "time"

const (
	OperationDefaultAlertDelaySeconds = 30
	OperationDefaultRecoverySeconds   = 10
	OperationDefaultEscalationSeconds = 900
	OperationDefaultReminderSeconds   = 300
)

type OperationSetting struct {
	TenantID          string     `gorm:"primaryKey;uniqueIndex:uq_operation_setting_scope,priority:1" json:"tenant_id"`
	LocationID        string     `gorm:"primaryKey;uniqueIndex:uq_operation_setting_scope,priority:2;index" json:"location_id"`
	DelaySeconds      int        `gorm:"not null" json:"delay_seconds"`
	RecoverySeconds   int        `gorm:"not null" json:"recovery_seconds"`
	EscalationSeconds int        `gorm:"not null" json:"escalation_seconds"`
	ReminderSeconds   int        `gorm:"not null" json:"reminder_seconds"`
	SilenceUntil      *time.Time `json:"silence_until,omitempty"`
	UpdatedBy         string     `gorm:"index" json:"updated_by"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}
