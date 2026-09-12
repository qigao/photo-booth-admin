package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ServiceTicketLink is an immutable association. The ticket remains the
// canonical repair workflow; this row only records the service target and the
// revision/custody context at the time of linking.
type ServiceTicketLink struct {
	ID          string    `gorm:"primaryKey" json:"id"`
	TenantID    string    `gorm:"not null;index" json:"tenant_id"`
	LocationID  string    `gorm:"not null;index" json:"location_id"`
	TargetKind  string    `gorm:"not null;index" json:"target_kind"`
	TargetID    string    `gorm:"not null;index" json:"target_id"`
	DeviceID    *string   `gorm:"index" json:"device_id,omitempty"`
	CustodyID   string    `gorm:"not null;index" json:"custody_id"`
	Source      string    `gorm:"not null;index" json:"source"`
	TicketID    string    `gorm:"not null;index" json:"ticket_id"`
	Revision    int       `gorm:"not null" json:"revision"`
	Reason      string    `gorm:"type:text;not null" json:"reason"`
	CreatedByID string    `gorm:"not null" json:"created_by_id"`
	CreatedAt   time.Time `json:"created_at"`
}

func (l *ServiceTicketLink) BeforeCreate(tx *gorm.DB) error {
	if l.ID == "" {
		l.ID = uuid.New().String()
	}
	return nil
}
