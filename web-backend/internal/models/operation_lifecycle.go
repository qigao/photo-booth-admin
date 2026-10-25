package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// OperationCondition stores the evaluator's durable observation window. The
// identity is tenant/location/device/source/kind so a recovered device starts
// a fresh delay window instead of reopening an old alert immediately.
type OperationCondition struct {
	ID         string     `gorm:"primaryKey" json:"id"`
	TenantID   string     `gorm:"not null;uniqueIndex:uq_operation_condition,priority:1;index" json:"tenant_id"`
	LocationID string     `gorm:"not null;uniqueIndex:uq_operation_condition,priority:2;index" json:"location_id"`
	DeviceID   string     `gorm:"not null;uniqueIndex:uq_operation_condition,priority:3;index" json:"device_id"`
	Source     string     `gorm:"not null;uniqueIndex:uq_operation_condition,priority:4" json:"source"`
	Kind       string     `gorm:"not null;uniqueIndex:uq_operation_condition,priority:5" json:"kind"`
	BadSince   *time.Time `json:"bad_since,omitempty"`
	GoodSince  *time.Time `json:"good_since,omitempty"`
	LastAt     time.Time  `gorm:"not null" json:"last_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func (c *OperationCondition) BeforeCreate(tx *gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.New().String()
	}
	return nil
}

type OperationNotification struct {
	ID         string    `gorm:"primaryKey" json:"id"`
	TenantID   string    `gorm:"not null;index" json:"tenant_id"`
	LocationID string    `gorm:"not null;index" json:"location_id"`
	AlertID    string    `gorm:"not null;index" json:"alert_id"`
	Kind       string    `gorm:"not null" json:"kind"`
	DedupeKey  string    `gorm:"not null;uniqueIndex:uq_operation_notification,priority:1" json:"-"`
	CreatedAt  time.Time `json:"created_at"`
}

func (n *OperationNotification) BeforeCreate(tx *gorm.DB) error {
	if n.ID == "" {
		n.ID = uuid.New().String()
	}
	return nil
}

type OperationNotificationRead struct {
	NotificationID string    `gorm:"primaryKey" json:"notification_id"`
	UserID         string    `gorm:"primaryKey" json:"user_id"`
	ReadAt         time.Time `json:"read_at"`
}

type OperationTicketEvent struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	TenantID  string    `gorm:"not null;index" json:"tenant_id"`
	TicketID  string    `gorm:"not null;index" json:"ticket_id"`
	ActorID   string    `gorm:"not null" json:"actor_id"`
	Action    string    `gorm:"not null" json:"action"`
	Reason    string    `gorm:"type:text" json:"reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (e *OperationTicketEvent) BeforeCreate(tx *gorm.DB) error {
	if e.ID == "" {
		e.ID = uuid.New().String()
	}
	return nil
}

type OperationAttachment struct {
	ID         string    `gorm:"primaryKey" json:"id"`
	TenantID   string    `gorm:"not null;index" json:"tenant_id"`
	TicketID   string    `gorm:"not null;index" json:"ticket_id"`
	Name       string    `gorm:"not null" json:"name"`
	MIME       string    `gorm:"not null" json:"mime"`
	Size       int       `gorm:"not null" json:"size"`
	Digest     string    `gorm:"not null;index" json:"-"`
	Body       []byte    `gorm:"not null" json:"-"`
	StorageKey string    `gorm:"index" json:"-"`
	Status     string    `gorm:"index" json:"-"`
	CreatedAt  time.Time `json:"created_at"`
}

func (a *OperationAttachment) BeforeCreate(tx *gorm.DB) error {
	if a.ID == "" {
		a.ID = uuid.New().String()
	}
	return nil
}
