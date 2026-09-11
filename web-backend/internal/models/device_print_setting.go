package models

import "time"

// DevicePrintSetting is the mutable policy for future orders on one device.
// An order must copy these values when it is created; changing this record must
// never rewrite an existing order's print entitlement.
type DevicePrintSetting struct {
	DeviceID       string    `gorm:"primaryKey" json:"deviceId"`
	TenantID       string    `gorm:"not null;index" json:"tenantId"`
	Mode           string    `gorm:"type:varchar(16);not null;default:'immediate'" json:"mode"`
	Copies         int       `gorm:"not null;default:2" json:"copies"`
	EnabledPrinter bool      `gorm:"not null;default:false" json:"enabledPrinter"`
	Revision       int       `gorm:"not null;default:0" json:"revision"`
	OperatorID     string    `gorm:"index" json:"operatorId"`
	UpdatedAt      time.Time `json:"updatedAt"`
}
