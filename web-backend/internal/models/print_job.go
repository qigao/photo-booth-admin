package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type PrintJob struct {
	ID               string         `gorm:"primaryKey" json:"id"`
	TenantID         string         `gorm:"not null;index" json:"tenant_id"`
	Tenant           Tenant         `gorm:"foreignKey:TenantID;-:migration" json:"tenant,omitempty"`
	OrderID          string         `gorm:"not null;index" json:"order_id"`
	Order            PrintOrder     `gorm:"foreignKey:OrderID" json:"order,omitempty"`
	PrintOrderItemID string         `gorm:"not null;index" json:"print_order_item_id"`
	PrintOrderItem   PrintOrderItem `gorm:"foreignKey:PrintOrderItemID" json:"print_order_item,omitempty"`
	StoreID          string         `gorm:"not null;index" json:"store_id"`
	Store            User           `gorm:"foreignKey:StoreID" json:"store,omitempty"`
	PrinterDeviceID  *string        `gorm:"index" json:"printer_device_id,omitempty"`
	PrinterDevice    *PrinterDevice `gorm:"foreignKey:PrinterDeviceID" json:"printer_device,omitempty"`
	ImageID          string         `gorm:"not null;index" json:"image_id"`
	Image            Image          `gorm:"foreignKey:ImageID" json:"image,omitempty"`
	SourceURL        string         `gorm:"type:text" json:"source_url"`
	Copies           int            `gorm:"default:1" json:"copies"`
	Size             string         `gorm:"default:'4x6'" json:"size"`
	Status           string         `gorm:"default:'queued';index" json:"status"`
	ClaimedByUserID  *string        `gorm:"index" json:"claimed_by_user_id,omitempty"`
	ClaimedByUser    *User          `gorm:"foreignKey:ClaimedByUserID" json:"claimed_by_user,omitempty"`
	LastError        *string        `gorm:"type:text" json:"last_error,omitempty"`
	ClaimedAt        *time.Time     `json:"claimed_at,omitempty"`
	StartedAt        *time.Time     `json:"started_at,omitempty"`
	CompletedAt      *time.Time     `json:"completed_at,omitempty"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
	DeletedAt        gorm.DeletedAt `gorm:"index" json:"-"`
}

func (j *PrintJob) BeforeCreate(tx *gorm.DB) error {
	if j.ID == "" {
		j.ID = uuid.New().String()
	}
	return nil
}
